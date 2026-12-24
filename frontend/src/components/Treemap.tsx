import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { hierarchy, treemap, treemapSquarify, type HierarchyRectangularNode } from "d3-hierarchy";
import { type Change, type Mode, type TMNode, sizeOf } from "../lib/api";
import { GrowthLegend, TooltipChange } from "./CompareTreemap";
import { formatDelta, growthColor } from "../lib/snapshots";
import { FOLDER_TYPE_EDGE, folderFill, folderTypeFill, hueAt } from "../lib/colors";
import { fitCount, tooltipPosition } from "../lib/placement";
import { FolderOpen } from "lucide-react";
import { type Units, formatAgo, formatBytes, formatPercent } from "../lib/format";
import {
  AGE_BUCKETS,
  COLORINGS,
  type Coloring,
  OTHER_TYPE,
  TYPE_GROUPS,
  UNKNOWN_AGE,
  ageBounds,
  ageBucket,
  ageColor,
  inkOn,
  typeColor,
  typeOf,
  useTypeGroups,
} from "../lib/treemapColors";
import { EmptyState } from "./EmptyState";
import { useDarkMode, useDevicePixelRatio, useSize, useThrottled } from "../lib/hooks";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { Segmented } from "./Segmented";
import { isMenuKey } from "../lib/keyboardMenu";
import { isMac, trashName } from "../lib/platform";

type Rect = HierarchyRectangularNode<TMNode>;

const HEADER = 16; // height of a directory's label band
const FAMILY = `-apple-system, BlinkMacSystemFont, "SF Pro Text", "Inter", "Segoe UI Variable Text", system-ui, sans-serif`;
const FONT = `11px ${FAMILY}`;
const FONT_BOLD = `500 11px ${FAMILY}`;
const TOOLTIP_WIDTH = 260;
/** A tooltip's height before it is measured: about a name, a path, the size and one more line. */
const TOOLTIP_HEIGHT = 110;
/** At most one relayout per this many ms while the pane is being resized. */
const RESIZE_THROTTLE = 100;
/** How long opening a folder or going up zooms, in ms. */
const ZOOM_MS = 150;

/**
 * Per-theme canvas colors besides the tiles' own (lib/colors.ts folderFill,
 * whose labels take inkOn's inks).
 */
const LIGHT = {
  gap: "#ffffff",
  hatch: "rgba(0,0,0,0.08)",
  hatchStrong: "rgba(0,0,0,0.25)",
  folderEdge: FOLDER_TYPE_EDGE.light,
};
const DARK: typeof LIGHT = {
  gap: "#0c0c0e",
  hatch: "rgba(255,255,255,0.06)",
  hatchStrong: "rgba(255,255,255,0.28)",
  folderEdge: FOLDER_TYPE_EDGE.dark,
};

/** Fills a tile with subtly rounded corners when large enough to avoid aliasing. */
function fillTile(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, radius = 1.5) {
  if (w > 14 && h > 14 && typeof ctx.roundRect === "function") {
    ctx.beginPath();
    ctx.roundRect(x, y, w, h, Math.min(radius, w / 4, h / 4));
    ctx.fill();
  } else {
    ctx.fillRect(x, y, w, h);
  }
}

/** Diagonal stripes for the "small items" tiles. */
function hatchPattern(ctx: CanvasRenderingContext2D, color: string): CanvasPattern | null {
  const tile = document.createElement("canvas");
  tile.width = 6;
  tile.height = 6;
  const t = tile.getContext("2d");
  if (!t) {
    return null;
  }
  t.strokeStyle = color;
  t.lineWidth = 1;
  t.beginPath();
  t.moveTo(-1, 7);
  t.lineTo(7, -1);
  t.moveTo(5, 7);
  t.lineTo(7, 5);
  t.moveTo(-1, 1);
  t.lineTo(1, -1);
  t.stroke();
  return ctx.createPattern(tile, "repeat");
}

/**
 * Two labels on one line: the first in `font` and the text ink, the second
 * after it in the regular font and the muted ink, if both fit (else the first).
 */
function drawPair(
  ctx: CanvasRenderingContext2D,
  first: string,
  second: string,
  x: number,
  y: number,
  maxWidth: number,
  ink: { text: string; muted: string },
  font = FONT_BOLD,
) {
  ctx.font = FONT;
  const secondWidth = ctx.measureText(second).width;
  ctx.font = font;
  const firstWidth = ctx.measureText(first).width;
  if (firstWidth + 6 + secondWidth <= maxWidth) {
    ctx.fillStyle = ink.text;
    ctx.fillText(first, x, y);
    ctx.font = FONT;
    ctx.fillStyle = ink.muted;
    ctx.fillText(second, x + firstWidth + 6, y);
    return;
  }
  drawLabel(ctx, first, x, y, maxWidth, ink.text);
}

/** The tooltip's place for the cursor at (x, y), measured once it is shown. */
function placeTooltip(el: HTMLElement | null, x: number, y: number, width: number, height: number) {
  return tooltipPosition(x, y, TOOLTIP_WIDTH, el?.offsetHeight ?? TOOLTIP_HEIGHT, width, height);
}

interface Props {
  data: TMNode | undefined;
  selectedId: number;
  /** The whole selection (selectedId is its cursor): outlined too, and kept by a right-click on it. */
  selection?: ReadonlySet<number>;
  /** Item hovered in the tree: spotlighted on the map. */
  hoveredId?: number | null;
  onHover?: (id: number | null) => void;
  onSelect: (id: number) => void;
  onOpen: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected tile. */
  onTrash?: (id: number) => void;
  /** While comparing: color tiles by how much they grew or shrank instead of by folder. */
  changes?: Map<number, Change> | null;
  mode?: Mode;
  /** The units of the size labels: a change renders the (memoized) map again and redraws it. */
  units: Units;
  /** What the colors show when not comparing; "age" needs data from Disk.TreemapAges. */
  coloring?: Coloring;
  /** Shows the coloring chooser in the legend. */
  onColoring?: (c: Coloring) => void;
  /** While comparing: "Change" in the chooser colors the tiles by change (changes) instead. */
  byChange?: { on: boolean; onChange: (on: boolean) => void };
}

export const Treemap = memo(function Treemap({
  data,
  selectedId,
  selection,
  hoveredId,
  onHover,
  onSelect,
  onOpen,
  onContextMenu,
  onTrash,
  changes,
  mode = "size",
  units,
  coloring = "folder",
  onColoring,
  byChange,
}: Props) {
  const [boxRef, liveSize] = useSize<HTMLDivElement>();
  // Dragging the splitter changes the size every frame; a full relayout and
  // redraw each time would make the drag stutter.
  const { width, height } = useThrottled(liveSize, RESIZE_THROTTLE);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const layerRef = useRef<HTMLDivElement>(null);
  const overlayRef = useRef<HTMLCanvasElement>(null);
  const tooltipRef = useRef<HTMLDivElement>(null);
  const dark = useDarkMode();
  const dpr = useDevicePixelRatio();
  // Comparing colors by growth; otherwise by the chosen coloring.
  const paint: Coloring | "growth" = changes ? "growth" : coloring;
  const groups = useTypeGroups(paint === "type");
  // The hovered node belongs to one layout: a refresh makes it stale.
  const [hovered, setHovered] = useState<{ root: Rect; node: Rect; x: number; y: number } | null>(null);

  const root = useMemo(() => {
    if (!data || width < 10 || height < 10 || data.v <= 0) {
      return null;
    }
    const collapsed = collapseChains(data, true);
    const h = hierarchy<TMNode>(collapsed, (d) => (d.c ?? []).filter((c): c is TMNode => c !== null))
      .sum((d) => (d.c?.length ? 0 : Math.max(d.v, 0)))
      .sort((a, b) => (b.value ?? 0) - (a.value ?? 0));
    return treemap<TMNode>()
      .tile(treemapSquarify.ratio(1.2))
      .size([width, height])
      .paddingInner(1)
      .paddingTop((n) => {
        if (n.depth <= 0) {
          return 0;
        }
        const minW = n.depth > 2 ? 84 : 64;
        const minH = n.depth > 2 ? HEADER + 28 : HEADER + 14;
        return n.x1 - n.x0 > minW && n.y1 - n.y0 > minH ? HEADER : 1;
      })
      .paddingRight((n) => (n.depth > 0 ? 1 : 0))
      .paddingBottom((n) => (n.depth > 0 ? 1 : 0))
      .paddingLeft((n) => (n.depth > 0 ? 1 : 0))
      .round(true)(h);
  }, [data, width, height]);

  const hover = hovered?.root === root ? hovered : null;
  // The cursor over the map (null when outside), for hit-testing again
  // after a live refresh redraws the map under a still mouse.
  const pointer = useRef<{ x: number; y: number } | null>(null);
  useEffect(() => {
    const at = pointer.current;
    if (!root || !at) {
      return;
    }
    const id = requestAnimationFrame(() => {
      const found = findAt(root, at.x, at.y);
      const node = found && found.depth > 0 ? found : null;
      setHovered(node ? { root, node, x: at.x, y: at.y } : null);
      setCursor(overlayRef.current, node);
      // The tree's cross-highlight follows the tile now under the mouse.
      onHover?.(node && !node.data.other ? node.data.id : null);
    });
    return () => {
      cancelAnimationFrame(id);
    };
  }, [root, onHover]);

  // Node by id, for the selection outline and cross-pane spotlight (12k nodes:
  // no linear search on every render). Collapsed chains register every ancestor id.
  const byId = useMemo(() => {
    const map = new Map<number, Rect>();
    root?.each((n) => {
      if (!n.data.other) {
        map.set(n.data.id, n);
        const collapsed = (n.data as CollapsedNode).collapsedIds;
        if (collapsed) {
          for (const cid of collapsed) {
            map.set(cid, n);
          }
        }
      }
    });
    return map;
  }, [root]);
  const selected = root && selectedId !== root.data.id ? byId.get(selectedId) : undefined;

  // Main drawing: every rectangle, colored by top-level branch and depth.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) {
      return;
    }
    const ctx = setupCanvas(canvas, width, height, dpr);
    if (!ctx) {
      return;
    }
    const theme = dark ? DARK : LIGHT;
    // The background shows through the 1px gaps as crisp tile borders.
    ctx.fillStyle = theme.gap;
    ctx.fillRect(0, 0, width, height);
    if (!root) {
      return;
    }

    ctx.textBaseline = "middle";
    // Each branch gets its own hue, starting at the first level that really
    // splits: while one subfolder holds nearly everything, color inside it.
    // What lies outside that subfolder is drawn gray.
    let base: Rect = root;
    for (;;) {
      const total = base.value ?? 0;
      const big = base.children?.find((c) => c.children && !c.data.other && (c.value ?? 0) >= 0.9 * total);
      if (!big) {
        break;
      }
      base = big;
    }
    const branchHue = new Map<Rect, number>();
    if (paint === "folder") {
      base.children?.forEach((c, i) => branchHue.set(c, hueAt(i)));
    }
    const hatch = hatchPattern(ctx, theme.hatch);
    const bounds = ageBounds(Date.now());
    // Each fill has its label inks (dark on light tiles, light on dark ones).
    const inks = new Map<string, ReturnType<typeof inkOn>>();
    const inkFor = (fill: string) => {
      let ink = inks.get(fill);
      if (!ink) {
        ink = inkOn(fill);
        inks.set(fill, ink);
      }
      return ink;
    };

    for (const node of root.descendants()) {
      if (node.depth === 0) {
        continue;
      }
      const w = node.x1 - node.x0;
      const h = node.y1 - node.y0;
      if (w < 1 || h < 1) {
        continue;
      }
      let top: Rect = node;
      while (top.parent && top.parent !== base) {
        top = top.parent;
      }
      const hue = branchHue.get(top) ?? null;
      const d = node.data;
      const depth = Math.min(node.depth, 6);

      if (d.other) {
        // Many items too small to draw: a hatched, muted tile in the branch's hue.
        const fill = folderFill(hue, "other", depth, dark);
        ctx.fillStyle = fill;
        fillTile(ctx, node.x0, node.y0, w, h, 1.5);
        if (hatch && w > 3 && h > 3) {
          ctx.fillStyle = hatch;
          fillTile(ctx, node.x0, node.y0, w, h, 1.5);
        }
        if (w > 70 && h > 18) {
          ctx.font = FONT;
          drawLabel(ctx, displayName(d.name), node.x0 + 5, node.y0 + Math.min(h / 2, 11), w - 10, inkFor(fill).muted);
        }
        continue;
      }
      if (node.children) {
        // A directory frame; its children are drawn on top.
        const fill = folderFill(hue, "frame", depth, dark);
        ctx.fillStyle = fill;
        fillTile(ctx, node.x0, node.y0, w, h, 2);
        const minW = node.depth > 2 ? 84 : 64;
        const minH = node.depth > 2 ? HEADER + 28 : HEADER + 14;
        if (h > minH && w > minW) {
          drawPair(
            ctx,
            displayName(d.name),
            formatBytes(d.v),
            node.x0 + 5,
            node.y0 + HEADER / 2 + 0.5,
            w - 10,
            inkFor(fill),
            node.depth > 2 ? FONT : FONT_BOLD,
          );
        }
        continue;
      }
      // A leaf: a file, or a directory not expanded further. Flat fills
      // where the color is the data (the legend's colors, exactly);
      // otherwise a soft top-to-bottom shade gives the tiles some body
      // without the noise of a full cushion; tiny tiles skip it.
      const change = changes?.get(d.id);
      const typeFolder = paint === "type" && d.dir;
      const flat =
        paint === "growth"
          ? growthColor(change, d.v, mode, dark)
          : paint === "age"
            ? ageColor(ageBucket(d.t, bounds), dark)
            : paint === "type"
              ? d.dir
                ? folderTypeFill(dark)
                : typeColor(typeOf(d.name, groups), dark)
              : null;
      const kind = d.dir ? "dir" : "file";
      const fill = flat ?? folderFill(hue, kind, depth, dark);
      const ink = inkFor(fill);
      if (flat || w <= 6 || h <= 6) {
        ctx.fillStyle = fill;
      } else {
        const grad = ctx.createLinearGradient(0, node.y0, 0, node.y1);
        grad.addColorStop(0, folderFill(hue, kind, depth, dark, 1));
        grad.addColorStop(1, folderFill(hue, kind, depth, dark, -1));
        ctx.fillStyle = grad;
      }
      fillTile(ctx, node.x0, node.y0, w, h, 1.5);
      if (typeFolder && w > 4 && h > 4) {
        // Unexpanded folders, apart from "other files": a dashed inner edge.
        ctx.save();
        ctx.strokeStyle = theme.folderEdge;
        ctx.lineWidth = 1;
        ctx.setLineDash([3, 2]);
        ctx.strokeRect(node.x0 + 1.5, node.y0 + 1.5, w - 3, h - 3);
        ctx.restore();
      }
      if (w > 72 && h > 36) {
        ctx.font = FONT_BOLD;
        drawLabel(ctx, displayName(d.name), node.x0 + 5, node.y0 + 11, w - 10, ink.text);
        const delta = change ? sizeOf(change, mode) : 0;
        if (change && (delta !== 0 || change.new)) {
          // Comparing: the signed change first, the size after it if it fits.
          drawPair(ctx, formatDelta(delta), formatBytes(d.v), node.x0 + 5, node.y0 + 25, w - 10, ink, FONT);
        } else {
          ctx.font = FONT;
          drawLabel(ctx, formatBytes(d.v), node.x0 + 5, node.y0 + 25, w - 10, ink.muted);
        }
      } else if (w > 64 && h > 18) {
        ctx.font = FONT;
        drawLabel(ctx, displayName(d.name), node.x0 + 4, node.y0 + h / 2 + 0.5, w - 8, ink.text);
      }
    }
  }, [root, width, height, dark, dpr, changes, mode, units, paint, groups]);

  // Opening a folder or going up: zoom the new map from the folder's tile
  // to the whole canvas (or from the whole canvas into the tile the old
  // folder now is). The drawn bitmap is scaled by the compositor, so the
  // ~12k tiles are not laid out or drawn again per frame. It runs in the
  // same flush as the drawing above, so the new map never shows unzoomed.
  const shown = useRef<{ root: Rect; byId: Map<number, Rect> } | null>(null);
  useEffect(() => {
    const prev = shown.current;
    shown.current = root ? { root, byId } : null;
    const layer = layerRef.current;
    if (!root || !prev || !layer || prev.root.data.id === root.data.id) {
      return;
    }
    if (prev.root.x1 !== root.x1 || prev.root.y1 !== root.y1) {
      return; // resized meanwhile: the old rectangles mean nothing now
    }
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      return;
    }
    const into = prev.byId.get(root.data.id); // opened: the new folder was a tile
    const outOf = into ? undefined : byId.get(prev.root.data.id); // went up: the old one is a tile
    const tile = into ?? outOf;
    if (!tile) {
      return;
    }
    const tw = tile.x1 - tile.x0;
    const th = tile.y1 - tile.y0;
    if (tw < 2 || th < 2) {
      return;
    }
    const sx = tw / width;
    const sy = th / height;
    const from = into
      ? `translate(${tile.x0}px, ${tile.y0}px) scale(${sx}, ${sy})`
      : `scale(${1 / sx}, ${1 / sy}) translate(${-tile.x0}px, ${-tile.y0}px)`;
    const anim = layer.animate([{ transform: from }, { transform: "none" }], {
      duration: ZOOM_MS,
      easing: "cubic-bezier(0.2, 0, 0, 1)",
    });
    // The outlines belong to the final layout: show them once it is reached.
    const overlay = overlayRef.current;
    if (overlay) {
      overlay.style.opacity = "0";
      const show = () => {
        overlay.style.opacity = "";
      };
      anim.onfinish = show;
      anim.oncancel = show;
    }
    // Unmounted (or another zoom) mid-way: stop it, which shows the outlines.
    return () => {
      anim.cancel();
    };
  }, [root, byId, width, height]);

  // Overlay: hover and selection outlines, redrawn without touching the map.
  const hoverNode = hover?.node;
  useEffect(() => {
    const canvas = overlayRef.current;
    if (!canvas) {
      return;
    }
    const ctx = setupCanvas(canvas, width, height, dpr);
    if (!ctx || !root) {
      return;
    }
    // Cross-pane spotlight: dim the rest of the map only when hovering a row in TreeView
    // (local treemap hover stays crisp without full-canvas flashing).
    const crossHover = !hoverNode && hoveredId ? byId.get(hoveredId) : undefined;
    if (crossHover && crossHover.depth > 0) {
      ctx.fillStyle = dark ? "rgba(0, 0, 0, 0.34)" : "rgba(255, 255, 255, 0.36)";
      ctx.fillRect(0, 0, width, height);
      ctx.clearRect(crossHover.x0, crossHover.y0, crossHover.x1 - crossHover.x0, crossHover.y1 - crossHover.y0);
    }
    const spotlight = hoverNode ?? crossHover;
    // The rest of a multi-selection: a thinner outline than the cursor's.
    if (selection && selection.size > 1) {
      for (const id of selection) {
        const n = id !== selectedId ? byId.get(id) : undefined;
        if (n && n !== root) {
          outline(ctx, n, dark ? "#0a84ff" : "#007aff", 1.5);
        }
      }
    }
    if (selected) {
      outline(ctx, selected, dark ? "#ffffff" : "#000000", 3);
      outline(ctx, selected, dark ? "#0a84ff" : "#007aff", 2);
    }
    if (spotlight && spotlight.depth > 0) {
      outline(ctx, spotlight, dark ? "rgba(255,255,255,0.9)" : "rgba(0,0,0,0.75)", 1.5);
    }
  }, [root, byId, hoverNode, hoveredId, selected, selectedId, selection, width, height, dark, dpr]);

  const hit = (e: React.MouseEvent): Rect | null => {
    if (!root) {
      return null;
    }
    const r = e.currentTarget.getBoundingClientRect();
    return findAt(root, e.clientX - r.left, e.clientY - r.top);
  };

  return (
    <div className="flex h-full w-full flex-col">
      <div ref={boxRef} className="relative min-h-0 flex-1 overflow-hidden">
        <div ref={layerRef} className="absolute inset-0 origin-top-left">
          <canvas ref={canvasRef} className="absolute inset-0" />
        </div>
        <canvas
          ref={overlayRef}
          data-treemap=""
          tabIndex={0}
          // Interactive (keys act on the selected tile), so not an image.
          role="application"
          aria-roledescription="treemap"
          aria-label={
            selected
              ? `Treemap. Selected: ${displayName(selected.data.name)}, ${formatBytes(selected.data.v)}. Enter opens a folder, Shift+F10 the item menu, ${isMac ? "Command+Backspace" : "Delete"} moves it to the ${trashName}.`
              : "Treemap of the folder shown. Select an item in the tree to act on it here."
          }
          className="absolute inset-0 focus-ring"
          onMouseMove={(e) => {
            const found = hit(e);
            const node = found && found.depth > 0 ? found : null;
            const r = e.currentTarget.getBoundingClientRect();
            const x = e.clientX - r.left;
            const y = e.clientY - r.top;
            pointer.current = { x, y };
            if (node === (hover?.node ?? null)) {
              // Same node: only move the tooltip, without a React render.
              const el = tooltipRef.current;
              if (el) {
                const pos = placeTooltip(el, x, y, width, height);
                el.style.left = `${pos.left}px`;
                el.style.top = `${pos.top}px`;
              }
              return;
            }
            setCursor(e.currentTarget, node);
            setHovered(node && root ? { root, node, x, y } : null);
            onHover?.(node && !node.data.other ? node.data.id : null);
          }}
          onMouseLeave={() => {
            pointer.current = null;
            setHovered(null);
            onHover?.(null);
          }}
          onClick={(e) => {
            const node = hit(e);
            // A "small items" tile has its folder's id: selecting the folder
            // would be misleading.
            if (node && node.depth > 0 && !node.data.other) {
              onSelect(node.data.id);
            }
          }}
          onDoubleClick={(e) => {
            const node = hit(e);
            if (!node || node.depth === 0) {
              return;
            }
            // Drill into the directory under the cursor (or the file's directory).
            let dir: Rect | null = node;
            while (dir && (!dir.data.dir || dir.data.other)) {
              dir = dir.parent;
            }
            if (dir && dir.depth > 0) {
              onOpen(dir.data.id);
            }
          }}
          onContextMenu={(e) => {
            e.preventDefault();
            const node = hit(e);
            // "small items" tiles stand for many nodes, so they have no actions;
            // the gaps between top-level tiles belong to the focused folder,
            // which a stray click must not offer to delete.
            if (!node || node.data.other || node.depth === 0) {
              return;
            }
            // On a tile of a multi-selection, the menu acts on all of it.
            if (!(selection && selection.size > 1 && selection.has(node.data.id))) {
              onSelect(node.data.id);
            }
            onContextMenu(e, node.data.id);
          }}
          onKeyDown={(e) => {
            // The keyboard acts on the selected tile: its menu, or opening it.
            if (!selected || selected.data.other) {
              return;
            }
            const box = e.currentTarget.getBoundingClientRect();
            if (isMenuKey(e)) {
              e.preventDefault();
              onContextMenu(
                {
                  clientX: box.left + (selected.x0 + selected.x1) / 2,
                  clientY: box.top + (selected.y0 + selected.y1) / 2,
                  preventDefault: () => undefined,
                } as React.MouseEvent,
                selected.data.id,
              );
            } else if (e.key === "Enter" && selected.data.dir) {
              e.preventDefault();
              onOpen(selected.data.id);
            } else if (onTrash && (e.key === "Delete" || (e.key === "Backspace" && e.metaKey))) {
              // As in the tree (Backspace alone is too easy to hit); the
              // trash itself asks first and refuses what it must.
              e.preventDefault();
              onTrash(selected.data.id);
            }
          }}
        />
        {!root && data && data.v <= 0 && (
          <div className="absolute inset-0">
            <EmptyState icon={FolderOpen} title="This folder is empty" />
          </div>
        )}
        {hover && root && (
          <Tooltip
            ref={tooltipRef}
            node={hover.node}
            change={changes && !hover.node.data.other ? changes.get(hover.node.data.id) : undefined}
            mode={mode}
            paint={paint}
            groups={groups}
            total={root.value ?? 0}
            x={hover.x}
            y={hover.y}
            width={width}
            height={height}
          />
        )}
      </div>
      {changes ? (
        <GrowthLegend
          dark={dark}
          chooser={onColoring && <ColorChooser coloring={coloring} onColoring={onColoring} byChange={byChange} />}
        />
      ) : (
        <Legend
          dark={dark}
          coloring={coloring}
          root={root}
          groups={groups}
          onColoring={onColoring}
          byChange={byChange}
        />
      )}
    </div>
  );
});

/** What the colors and the striped tiles mean, and the coloring chooser. */
function Legend({
  dark,
  coloring,
  root,
  groups,
  onColoring,
  byChange,
}: {
  dark: boolean;
  byChange?: Props["byChange"];
  coloring: Coloring;
  root: Rect | null;
  groups: Map<string, number> | null;
  onColoring?: (c: Coloring) => void;
}) {
  const theme = dark ? DARK : LIGHT;
  // By type, sort groups descending by bytes in this view so dominant colors show first.
  const typeBytes = useMemo(() => {
    const totals = new Map<number, number>();
    let folderBytes = 0;
    if (coloring === "type" && root) {
      for (const n of root.leaves()) {
        const bytes = n.value ?? 0;
        if (n.data.other) {
          continue;
        }
        if (n.data.dir) {
          folderBytes += bytes;
        } else {
          const g = typeOf(n.data.name, groups);
          totals.set(g, (totals.get(g) ?? 0) + bytes);
        }
      }
    }
    return { totals, folderBytes };
  }, [coloring, root, groups]);
  const swatch = (color: string, edge?: string) => (
    <span
      aria-hidden
      className={`size-3 shrink-0 rounded-[3px] ${edge ? "border border-dashed" : ""}`}
      style={{ background: color, borderColor: edge }}
    />
  );
  const items: LegendItem[] = [];
  const item = (key: string, label: string, color: string, edge?: string) => {
    items.push({
      key,
      label,
      node: (
        <span className="flex items-center gap-1.5">
          {swatch(color, edge)}
          {label}
        </span>
      ),
    });
  };
  if (coloring === "folder") {
    items.push({
      key: "folder",
      label: "One color per subfolder",
      node: (
        <span className="flex items-center gap-1.5">
          <span aria-hidden className="flex overflow-hidden rounded-[3px]">
            {[0, 1, 2].map((i) => (
              <span key={i} className="size-3" style={{ background: folderFill(hueAt(i), "file", 1, dark) }} />
            ))}
          </span>
          One color per subfolder
        </span>
      ),
    });
  } else if (coloring === "type") {
    const ranked: { key: string; label: string; color: string; edge?: string; bytes: number }[] = [];
    TYPE_GROUPS.forEach((g, i) => {
      const b = typeBytes.totals.get(i) ?? 0;
      if (b > 0) {
        ranked.push({ key: g.id, label: g.label, color: typeColor(i, dark), bytes: b });
      }
    });
    const otherBytes = typeBytes.totals.get(OTHER_TYPE) ?? 0;
    if (otherBytes > 0) {
      ranked.push({ key: "other", label: "Other files", color: typeColor(OTHER_TYPE, dark), bytes: otherBytes });
    }
    if (typeBytes.folderBytes > 0) {
      ranked.push({
        key: "folders",
        label: "Folders",
        color: folderTypeFill(dark),
        edge: theme.folderEdge,
        bytes: typeBytes.folderBytes,
      });
    }
    ranked.sort((a, b) => b.bytes - a.bytes);
    for (const r of ranked) {
      item(r.key, r.label, r.color, r.edge);
    }
  } else {
    AGE_BUCKETS.forEach((b, i) => {
      item(b.key, b.short, ageColor(i, dark));
    });
    item("unknown", "Unknown", ageColor(UNKNOWN_AGE, dark));
  }
  items.push({
    key: "small",
    label: "Small items, grouped",
    node: (
      <span className="flex items-center gap-1.5">
        <span
          aria-hidden
          className="size-3 rounded-[3px] border border-line-strong"
          style={{
            background: `repeating-linear-gradient(135deg, ${theme.hatchStrong} 0 1px, transparent 1px 3px), ${folderFill(null, "other", 1, dark)}`,
          }}
        />
        Small items, grouped
      </span>
    ),
  });
  return (
    <div className="flex h-7 shrink-0 items-center gap-4 border-t border-line bg-canvas pr-1.5 pl-3 text-[12px] whitespace-nowrap text-fg-muted">
      {coloring === "age" && (
        <span className="shrink-0" title="Folders show their newest file. Last-access times are not recorded.">
          Modified
        </span>
      )}
      <FitRow items={items} />
      {coloring === "folder" && <span className="hidden shrink-0 xl:inline">Double-click a folder to open it</span>}
      {onColoring && <ColorChooser coloring={coloring} onColoring={onColoring} byChange={byChange} />}
    </div>
  );
}

/** "Color by": folder, type or age, and while comparing, change. */
function ColorChooser({
  coloring,
  onColoring,
  byChange,
}: {
  coloring: Coloring;
  onColoring: (c: Coloring) => void;
  byChange?: Props["byChange"];
}) {
  const options: (readonly [Coloring | "change", string])[] = COLORINGS.map((c) => [c.id, c.label] as const);
  if (byChange) {
    options.unshift(["change", "Change"]);
  }
  return (
    <div className="flex shrink-0 items-center gap-1.5">
      <span className="hidden lg:inline" aria-hidden="true">
        Color by
      </span>
      <Segmented
        label="Color by"
        size="xs"
        value={byChange?.on ? "change" : coloring}
        options={options}
        onChange={(v) => {
          if (v === "change") {
            byChange?.onChange(true);
          } else {
            byChange?.onChange(false);
            onColoring(v);
          }
        }}
      />
    </div>
  );
}

interface LegendItem {
  key: string;
  /** For the "+N more" tooltip. */
  label: string;
  node: React.ReactNode;
}

const LEGEND_GAP = 16;

/**
 * The legend's entries in one line: those that do not fit are replaced by
 * "+N more", whose tooltip names them (the line used to cut them off).
 * Hidden entries stay laid out, invisibly, so they can be measured again.
 */
function FitRow({ items }: { items: LegendItem[] }) {
  const ref = useRef<HTMLDivElement>(null);
  const [shown, setShown] = useState(items.length);
  const signature = items.map((i) => i.key).join("|");
  useEffect(() => {
    const box = ref.current;
    if (!box) {
      return;
    }
    const observer = new ResizeObserver(() => {
      const widths = Array.from(box.querySelectorAll<HTMLElement>(":scope > [data-fit]"), (el) => el.offsetWidth);
      const more = box.querySelector<HTMLElement>(":scope > [data-more]")?.offsetWidth ?? 56;
      setShown(fitCount(widths, LEGEND_GAP, box.clientWidth, more));
    });
    observer.observe(box);
    return () => {
      observer.disconnect();
    };
  }, [signature]);
  const rest = items.slice(shown);
  const hidden = "invisible absolute";
  return (
    <div ref={ref} className="relative flex min-w-0 flex-1 items-center overflow-hidden" style={{ gap: LEGEND_GAP }}>
      {items.map((it, i) => (
        <span key={it.key} data-fit className={`shrink-0 ${i < shown ? "" : hidden}`} aria-hidden={i >= shown}>
          {it.node}
        </span>
      ))}
      <span
        data-more
        tabIndex={rest.length > 0 ? 0 : -1}
        className={`shrink-0 cursor-default rounded px-1 focus-ring hover:text-fg ${rest.length > 0 ? "" : hidden}`}
        title={rest.map((r) => r.label).join("\n")}
        aria-hidden={rest.length === 0}
        aria-label={`${rest.length} more: ${rest.map((r) => r.label).join(", ")}`}
      >
        +{Math.max(rest.length, 1)} more
      </span>
    </div>
  );
}

function Tooltip({
  ref,
  node,
  change,
  mode,
  paint,
  groups,
  total,
  x,
  y,
  width,
  height,
}: {
  ref: React.RefObject<HTMLDivElement | null>;
  node: Rect;
  change: Change | undefined;
  mode: Mode;
  paint: Coloring | "growth";
  groups: Map<string, number> | null;
  total: number;
  /** The cursor, and the size of the map the tooltip must stay inside. */
  x: number;
  y: number;
  width: number;
  height: number;
}) {
  const path = node.ancestors().reverse().slice(1, -1);
  // Placed by an estimated height first, then by its measured one before it is painted.
  useLayoutEffect(() => {
    const el = ref.current;
    if (el) {
      const pos = placeTooltip(el, x, y, width, height);
      el.style.left = `${pos.left}px`;
      el.style.top = `${pos.top}px`;
    }
  }, [ref, node, change, x, y, width, height]);
  const share = total > 0 ? Math.min(100, ((node.value ?? 0) / total) * 100) : 0;
  return (
    <div
      ref={ref}
      className="pointer-events-none absolute z-10 rounded-xl border border-line/80 bg-raised/85 px-3 py-2.5 shadow-[0_12px_36px_rgb(0_0_0/0.24)] backdrop-blur-xl"
      style={{ ...placeTooltip(null, x, y, width, height), width: TOOLTIP_WIDTH }}
    >
      <div className="truncate font-semibold">
        <Name text={node.data.name} />
      </div>
      {path.length > 0 && (
        <div className="truncate text-[12px] text-fg-muted">
          {path.map((n, i) => (
            <span key={n.data.id}>
              {i > 0 && " › "}
              <Name text={n.data.name} />
            </span>
          ))}
        </div>
      )}
      <div className="tabular mt-2 flex items-baseline justify-between border-t border-line/70 pt-1.5">
        <span className="font-semibold">{formatBytes(node.data.v)}</span>
        <span className="text-[12px] text-fg-muted">{formatPercent(node.value ?? 0, total)} of this view</span>
      </div>
      <div className="mt-1.5 h-1 overflow-hidden rounded-full bg-track">
        <div className="h-full rounded-full bg-accent" style={{ width: `${Math.max(share, 1.5)}%` }} />
      </div>
      {change && <TooltipChange change={change} mode={mode} />}
      {paint === "type" && !node.data.dir && !node.data.other && (
        <div className="mt-0.5 text-[12px] text-fg-muted">
          {TYPE_GROUPS[typeOf(node.data.name, groups)]?.label ?? "Other file type"}
        </div>
      )}
      {paint === "age" && !node.data.other && !node.children && (
        <div className="mt-0.5 text-[12px] text-fg-muted">
          {node.data.dir ? "Newest file modified " : "Modified "}
          {node.data.t ? formatAgo(node.data.t) : "at an unknown time"}
        </div>
      )}
      {node.data.dir && !node.data.other && (
        <div className="mt-0.5 text-[12px] text-fg-subtle">Double-click to open</div>
      )}
    </div>
  );
}

type CollapsedNode = TMNode & { collapsedIds?: number[] };

/** Collapses single-child folder chains (e.g. `.claude/worktrees`) while preserving all ancestor IDs. */
function collapseChains(node: TMNode, isRoot = false): CollapsedNode {
  const children = (node.c ?? []).filter((c): c is TMNode => c !== null);
  if (children.length === 0) {
    return node;
  }
  const mapped = children.map((c) => collapseChains(c, false));
  if (!isRoot && mapped.length === 1) {
    const only = mapped[0];
    if (only && only.dir && !only.other && (only.c?.length ?? 0) > 0) {
      return {
        ...only,
        name: `${node.name}/${only.name}`,
        collapsedIds: [node.id, ...(only.collapsedIds ?? [])],
      };
    }
  }
  return { ...node, c: mapped };
}

/** A pointer cursor over tiles a click selects (not the "small items" ones). */
function setCursor(el: HTMLElement | null, node: Rect | null) {
  if (el) {
    el.style.cursor = node && !node.data.other ? "pointer" : "";
  }
}

function setupCanvas(canvas: HTMLCanvasElement, width: number, height: number, dpr: number) {
  const w = Math.round(width * dpr);
  const h = Math.round(height * dpr);
  if (canvas.width !== w || canvas.height !== h) {
    canvas.width = w;
    canvas.height = h;
    canvas.style.width = `${width}px`;
    canvas.style.height = `${height}px`;
  }
  const ctx = canvas.getContext("2d");
  if (!ctx) {
    return null;
  }
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, width, height);
  return ctx;
}

function outline(ctx: CanvasRenderingContext2D, n: Rect, color: string, lineWidth: number) {
  ctx.strokeStyle = color;
  ctx.lineWidth = lineWidth;
  const inset = lineWidth / 2;
  ctx.strokeRect(
    n.x0 + inset,
    n.y0 + inset,
    Math.max(0, n.x1 - n.x0 - lineWidth),
    Math.max(0, n.y1 - n.y0 - lineWidth),
  );
}

function drawLabel(ctx: CanvasRenderingContext2D, text: string, x: number, y: number, maxWidth: number, color: string) {
  if (maxWidth < 12) {
    return;
  }
  ctx.fillStyle = color;
  if (ctx.measureText(text).width <= maxWidth) {
    ctx.fillText(text, x, y);
    return;
  }
  // Binary search the longest prefix that fits with an ellipsis.
  let lo = 0;
  let hi = text.length;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (ctx.measureText(text.slice(0, mid) + "…").width <= maxWidth) {
      lo = mid;
    } else {
      hi = mid - 1;
    }
  }
  if (lo > 0) {
    ctx.fillText(text.slice(0, lo) + "…", x, y);
  }
}

function findAt(root: Rect, x: number, y: number): Rect | null {
  if (x < root.x0 || x >= root.x1 || y < root.y0 || y >= root.y1) {
    return null;
  }
  let node = root;
  for (;;) {
    const child = node.children?.find((c) => x >= c.x0 && x < c.x1 && y >= c.y0 && y < c.y1);
    if (!child) {
      return node;
    }
    node = child;
  }
}
