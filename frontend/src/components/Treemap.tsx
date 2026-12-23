import { memo, useEffect, useMemo, useRef, useState } from "react";
import { hierarchy, treemap, treemapSquarify, type HierarchyRectangularNode } from "d3-hierarchy";
import type { Change, Mode, TMNode } from "../lib/api";
import { GrowthLegend, TooltipChange } from "./CompareTreemap";
import { growthColor } from "../lib/snapshots";
import { hueAt } from "../lib/colors";
import { FolderOpen } from "lucide-react";
import { formatAgo, formatBytes, formatPercent, getUnits } from "../lib/format";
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

type Rect = HierarchyRectangularNode<TMNode>;

const HEADER = 16; // height of a directory's label band
const FAMILY = `"Segoe UI Variable Text", "Segoe UI", -apple-system, system-ui, sans-serif`;
const FONT = `11px ${FAMILY}`;
const FONT_BOLD = `600 11px ${FAMILY}`;
const TOOLTIP_WIDTH = 260;
/** At most one relayout per this many ms while the pane is being resized. */
const RESIZE_THROTTLE = 100;
/** How long opening a folder or going up zooms, in ms. */
const ZOOM_MS = 150;

/** A color in a branch's hue; nodes outside every branch (hue null) are gray. */
function hsl(hue: number | null, sat: number, light: number) {
  return hue === null ? `hsl(220 4% ${light}%)` : `hsl(${hue} ${sat}% ${light}%)`;
}

/**
 * Tile colors per theme. Labels sit on tiles of a fixed lightness, so one
 * text color per theme keeps them legible (at least 4.5:1).
 */
const LIGHT = {
  gap: "#ffffff",
  frameSat: 30,
  frameLight: (depth: number) => 91 - depth * 3,
  fileSat: 48,
  dirSat: 34,
  leafLight: (depth: number) => 70 - depth,
  shade: 4,
  otherSat: 14,
  otherLight: 86,
  hatch: "rgba(0,0,0,0.08)",
  hatchStrong: "rgba(0,0,0,0.25)",
  text: "rgba(0,0,0,0.86)",
  textMuted: "rgba(0,0,0,0.62)",
};
const DARK: typeof LIGHT = {
  gap: "#1a1a1a",
  frameSat: 16,
  frameLight: (depth: number) => 19 + depth * 2.5,
  fileSat: 38,
  dirSat: 24,
  leafLight: (depth: number) => 38 + depth,
  shade: 3.5,
  otherSat: 8,
  otherLight: 24,
  hatch: "rgba(255,255,255,0.07)",
  hatchStrong: "rgba(255,255,255,0.3)",
  text: "rgba(255,255,255,0.94)",
  textMuted: "rgba(255,255,255,0.68)",
};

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

/** A folder header: the name in bold, its size after it in a lighter color. */
function drawPair(
  ctx: CanvasRenderingContext2D,
  name: string,
  size: string,
  x: number,
  y: number,
  maxWidth: number,
  theme: typeof LIGHT,
) {
  ctx.font = FONT;
  const sizeWidth = ctx.measureText(size).width;
  ctx.font = FONT_BOLD;
  const nameWidth = ctx.measureText(name).width;
  if (nameWidth + 6 + sizeWidth <= maxWidth) {
    ctx.fillStyle = theme.text;
    ctx.fillText(name, x, y);
    ctx.font = FONT;
    ctx.fillStyle = theme.textMuted;
    ctx.fillText(size, x + nameWidth + 6, y);
    return;
  }
  drawLabel(ctx, name, x, y, maxWidth, theme.text);
}

function tooltipPosition(x: number, y: number, width: number, height: number) {
  const left = x + 16 + TOOLTIP_WIDTH > width ? x - 16 - TOOLTIP_WIDTH : x + 16;
  const top = Math.min(y + 16, height - 80);
  return { left: Math.max(4, left), top: Math.max(4, top) };
}

interface Props {
  data: TMNode | undefined;
  selectedId: number;
  /** The whole selection (selectedId is its cursor): outlined too, and kept by a right-click on it. */
  selection?: ReadonlySet<number>;
  onSelect: (id: number) => void;
  onOpen: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** While comparing: color tiles by how much they grew or shrank instead of by folder. */
  changes?: Map<number, Change> | null;
  mode?: Mode;
  /** What the colors show when not comparing; "age" needs data from Disk.TreemapAges. */
  coloring?: Coloring;
  /** Shows the coloring chooser in the legend. */
  onColoring?: (c: Coloring) => void;
}

export const Treemap = memo(function Treemap({
  data,
  selectedId,
  selection,
  onSelect,
  onOpen,
  onContextMenu,
  changes,
  mode = "size",
  coloring = "folder",
  onColoring,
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
  // The labels are drawn in these units: draw again when the setting changes.
  const units = getUnits();
  // Comparing colors by growth; otherwise by the chosen coloring.
  const paint: Coloring | "growth" = changes ? "growth" : coloring;
  const groups = useTypeGroups(paint === "type");
  // The hovered node belongs to one layout: a refresh makes it stale.
  const [hovered, setHovered] = useState<{ root: Rect; node: Rect; x: number; y: number } | null>(null);

  const root = useMemo(() => {
    if (!data || width < 10 || height < 10 || data.v <= 0) {
      return null;
    }
    const h = hierarchy<TMNode>(data, (d) => (d.c ?? []).filter((c): c is TMNode => c !== null))
      .sum((d) => (d.c?.length ? 0 : Math.max(d.v, 0)))
      .sort((a, b) => (b.value ?? 0) - (a.value ?? 0));
    return treemap<TMNode>()
      .tile(treemapSquarify.ratio(1.2))
      .size([width, height])
      .paddingInner(1)
      .paddingTop((n) => (n.depth > 0 && n.x1 - n.x0 > 48 && n.y1 - n.y0 > HEADER + 12 ? HEADER : n.depth > 0 ? 1 : 0))
      .paddingRight((n) => (n.depth > 0 ? 1 : 0))
      .paddingBottom((n) => (n.depth > 0 ? 1 : 0))
      .paddingLeft((n) => (n.depth > 0 ? 1 : 0))
      .round(true)(h);
  }, [data, width, height]);

  const hover = hovered?.root === root ? hovered : null;

  // Node by id, for the selection outline (12k nodes: no linear search on
  // every render). "Small items" tiles share their folder's id.
  const byId = useMemo(() => {
    const map = new Map<number, Rect>();
    root?.each((n) => {
      if (!n.data.other) {
        map.set(n.data.id, n);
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
    // Tiles colored by type or age have their own label inks.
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
        ctx.fillStyle = hsl(hue, theme.otherSat, theme.otherLight);
        ctx.fillRect(node.x0, node.y0, w, h);
        if (hatch && w > 3 && h > 3) {
          ctx.fillStyle = hatch;
          ctx.fillRect(node.x0, node.y0, w, h);
        }
        if (w > 70 && h > 18) {
          ctx.font = FONT;
          drawLabel(ctx, displayName(d.name), node.x0 + 5, node.y0 + Math.min(h / 2, 11), w - 10, theme.textMuted);
        }
        continue;
      }
      if (node.children) {
        // A directory frame; its children are drawn on top.
        ctx.fillStyle = hsl(hue, theme.frameSat, theme.frameLight(depth));
        ctx.fillRect(node.x0, node.y0, w, h);
        if (h > HEADER + 12 && w > 48) {
          drawPair(ctx, displayName(d.name), formatBytes(d.v), node.x0 + 5, node.y0 + HEADER / 2 + 0.5, w - 10, theme);
        }
        continue;
      }
      // A leaf: a file, or a directory not expanded further. A soft
      // top-to-bottom shade gives the tiles some body without the noise of
      // a full cushion; tiny tiles skip it.
      const sat = d.dir ? theme.dirSat : theme.fileSat;
      const light = theme.leafLight(depth);
      let text = theme.text;
      let muted = theme.textMuted;
      // Flat fills where the color is the data: the legend's colors, exactly.
      const flat =
        paint === "age"
          ? ageColor(ageBucket(d.t, bounds), dark)
          : paint === "type" && !d.dir
            ? typeColor(typeOf(d.name, groups), dark)
            : null;
      if (changes) {
        ctx.fillStyle = growthColor(changes.get(d.id), d.v, mode, dark);
      } else if (flat) {
        ctx.fillStyle = flat;
        ({ text, muted } = inkFor(flat));
      } else if (w > 6 && h > 6) {
        const grad = ctx.createLinearGradient(0, node.y0, 0, node.y1);
        grad.addColorStop(0, hsl(hue, sat, light + theme.shade));
        grad.addColorStop(1, hsl(hue, sat, light - theme.shade));
        ctx.fillStyle = grad;
      } else {
        ctx.fillStyle = hsl(hue, sat, light);
      }
      ctx.fillRect(node.x0, node.y0, w, h);
      if (w > 56 && h > 34) {
        ctx.font = FONT_BOLD;
        drawLabel(ctx, displayName(d.name), node.x0 + 5, node.y0 + 11, w - 10, text);
        ctx.font = FONT;
        drawLabel(ctx, formatBytes(d.v), node.x0 + 5, node.y0 + 25, w - 10, muted);
      } else if (w > 40 && h > 16) {
        ctx.font = FONT;
        drawLabel(ctx, displayName(d.name), node.x0 + 4, node.y0 + h / 2 + 0.5, w - 8, text);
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
    // The rest of a multi-selection: a thinner outline than the cursor's.
    if (selection && selection.size > 1) {
      for (const id of selection) {
        const n = id !== selectedId ? byId.get(id) : undefined;
        if (n && n !== root) {
          outline(ctx, n, dark ? "#60cdff" : "#0067c0", 1.5);
        }
      }
    }
    if (selected) {
      outline(ctx, selected, dark ? "#ffffff" : "#000000", 3);
      outline(ctx, selected, dark ? "#60cdff" : "#0067c0", 2);
    }
    if (hoverNode) {
      outline(ctx, hoverNode, dark ? "rgba(255,255,255,0.9)" : "rgba(0,0,0,0.75)", 1);
    }
  }, [root, byId, hoverNode, selected, selectedId, selection, width, height, dark, dpr]);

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
          role="img"
          aria-roledescription="treemap"
          aria-label={
            selected
              ? `Treemap. Selected: ${displayName(selected.data.name)}, ${formatBytes(selected.data.v)}. Enter opens a folder, Shift+F10 the item menu.`
              : "Treemap of the folder shown. Select an item in the tree to act on it here."
          }
          className={`absolute inset-0 focus-ring ${hover ? "cursor-pointer" : ""}`}
          onMouseMove={(e) => {
            const found = hit(e);
            const node = found && found.depth > 0 ? found : null;
            const r = e.currentTarget.getBoundingClientRect();
            const x = e.clientX - r.left;
            const y = e.clientY - r.top;
            if (node === (hover?.node ?? null)) {
              // Same node: only move the tooltip, without a React render.
              const el = tooltipRef.current;
              if (el) {
                const pos = tooltipPosition(x, y, width, height);
                el.style.left = `${pos.left}px`;
                el.style.top = `${pos.top}px`;
              }
              return;
            }
            setHovered(node && root ? { root, node, x, y } : null);
          }}
          onMouseLeave={() => {
            setHovered(null);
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
            position={tooltipPosition(hover.x, hover.y, width, height)}
          />
        )}
      </div>
      {changes ? (
        <GrowthLegend dark={dark} />
      ) : (
        <Legend dark={dark} coloring={coloring} root={root} groups={groups} onColoring={onColoring} />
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
}: {
  dark: boolean;
  coloring: Coloring;
  root: Rect | null;
  groups: Map<string, number> | null;
  onColoring?: (c: Coloring) => void;
}) {
  const theme = dark ? DARK : LIGHT;
  // By type, only the groups this map shows, in their fixed order.
  const present = useMemo(() => {
    const seen = new Set<number>();
    if (coloring === "type" && root) {
      for (const n of root.leaves()) {
        if (!n.data.dir && !n.data.other) {
          seen.add(typeOf(n.data.name, groups));
        }
      }
    }
    return seen;
  }, [coloring, root, groups]);
  const swatch = (color: string) => <span className="size-3 shrink-0 rounded-[3px]" style={{ background: color }} />;
  return (
    <div className="flex h-7 shrink-0 items-center gap-4 border-t border-line bg-canvas pr-1.5 pl-3 text-[12px] whitespace-nowrap text-fg-muted">
      <div className="flex min-w-0 flex-1 items-center gap-4 overflow-hidden">
        {coloring === "folder" && (
          <span className="flex items-center gap-1.5">
            <span className="flex overflow-hidden rounded-[3px]">
              {[0, 1, 2].map((i) => (
                <span
                  key={i}
                  className="size-3"
                  style={{ background: hsl(hueAt(i), theme.fileSat, theme.leafLight(1)) }}
                />
              ))}
            </span>
            One color per subfolder
          </span>
        )}
        {coloring === "type" && (
          <>
            {TYPE_GROUPS.map((g, i) =>
              present.has(i) ? (
                <span key={g.id} className="flex items-center gap-1.5">
                  {swatch(typeColor(i, dark))}
                  {g.label}
                </span>
              ) : null,
            )}
            {present.has(OTHER_TYPE) && (
              <span className="flex items-center gap-1.5">
                {swatch(typeColor(OTHER_TYPE, dark))}
                Other files
              </span>
            )}
            <span className="flex items-center gap-1.5">
              {swatch(hsl(null, theme.dirSat, theme.leafLight(1)))}
              Folders
            </span>
          </>
        )}
        {coloring === "age" && (
          <span
            className="flex items-center gap-1.5"
            title="Folders show their newest file. Last-access times are not recorded."
          >
            <span>Modified</span>
            {AGE_BUCKETS.map((b, i) => (
              <span key={b.key} className="flex items-center gap-1">
                {swatch(ageColor(i, dark))}
                {b.short}
              </span>
            ))}
            <span className="flex items-center gap-1">
              {swatch(ageColor(UNKNOWN_AGE, dark))}
              Unknown
            </span>
          </span>
        )}
        <span className={`items-center gap-1.5 ${coloring === "folder" ? "flex" : "hidden 2xl:flex"}`}>
          <span
            className="size-3 rounded-[3px] border border-line-strong"
            style={{
              background: `repeating-linear-gradient(135deg, ${theme.hatchStrong} 0 1px, transparent 1px 3px), ${hsl(null, theme.otherSat, theme.otherLight)}`,
            }}
          />
          Small items, grouped
        </span>
        {coloring === "folder" && <span className="ml-auto hidden xl:inline">Double-click a folder to open it</span>}
      </div>
      {onColoring && (
        <div className="flex shrink-0 items-center gap-1.5">
          <span className="hidden lg:inline" aria-hidden="true">
            Color by
          </span>
          <Segmented
            label="Color by"
            size="xs"
            value={coloring}
            options={COLORINGS.map((c) => [c.id, c.label] as const)}
            onChange={onColoring}
          />
        </div>
      )}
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
  position,
}: {
  ref: React.Ref<HTMLDivElement>;
  node: Rect;
  change: Change | undefined;
  mode: Mode;
  paint: Coloring | "growth";
  groups: Map<string, number> | null;
  total: number;
  position: { left: number; top: number };
}) {
  const path = node.ancestors().reverse().slice(1, -1);
  return (
    <div
      ref={ref}
      className="pointer-events-none absolute z-10 rounded-lg border border-line bg-raised px-3 py-2 shadow-[0_8px_24px_rgb(0_0_0/0.14)]"
      style={{ ...position, width: TOOLTIP_WIDTH }}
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
      <div className="tabular mt-1.5 flex items-baseline justify-between border-t border-line pt-1.5">
        <span className="font-semibold">{formatBytes(node.data.v)}</span>
        <span className="text-[12px] text-fg-muted">{formatPercent(node.value ?? 0, total)} of this view</span>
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
