import { useEffect, useMemo, useRef, useState } from "react";
import { hierarchy, treemap, treemapSquarify, type HierarchyRectangularNode } from "d3-hierarchy";
import type { TMNode } from "../lib/api";
import { hueAt } from "../lib/colors";
import { formatBytes, formatPercent } from "../lib/format";
import { useDarkMode, useDevicePixelRatio, useSize, useThrottled } from "../lib/hooks";

type Rect = HierarchyRectangularNode<TMNode>;

const HEADER = 16; // height of a directory's label band
const FONT = `11px "Segoe UI Variable Text", "Segoe UI", -apple-system, system-ui, sans-serif`;
const TOOLTIP_WIDTH = 260;
/** At most one relayout per this many ms while the pane is being resized. */
const RESIZE_THROTTLE = 100;

/** A color in a branch's hue; nodes outside every branch (hue null) are gray. */
function hsl(hue: number | null, sat: number, light: number) {
  return hue === null ? `hsl(240 5% ${light}%)` : `hsl(${hue} ${sat}% ${light}%)`;
}

function tooltipPosition(x: number, y: number, width: number, height: number) {
  const left = x + 16 + TOOLTIP_WIDTH > width ? x - 16 - TOOLTIP_WIDTH : x + 16;
  const top = Math.min(y + 16, height - 80);
  return { left: Math.max(4, left), top: Math.max(4, top) };
}

interface Props {
  data: TMNode | undefined;
  selectedId: number;
  onSelect: (id: number) => void;
  onOpen: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
}

export function Treemap({ data, selectedId, onSelect, onOpen, onContextMenu }: Props) {
  const [boxRef, liveSize] = useSize<HTMLDivElement>();
  // Dragging the splitter changes the size every frame; a full relayout and
  // redraw each time would make the drag stutter.
  const { width, height } = useThrottled(liveSize, RESIZE_THROTTLE);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const overlayRef = useRef<HTMLCanvasElement>(null);
  const tooltipRef = useRef<HTMLDivElement>(null);
  const dark = useDarkMode();
  const dpr = useDevicePixelRatio();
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
    ctx.fillStyle = dark ? "#18181b" : "#f4f4f5";
    ctx.fillRect(0, 0, width, height);
    if (!root) {
      return;
    }

    ctx.font = FONT;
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
    base.children?.forEach((c, i) => branchHue.set(c, hueAt(i)));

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

      if (d.other) {
        // Many items too small to draw: a muted tile in the branch's hue.
        ctx.fillStyle = hsl(hue, dark ? 14 : 18, dark ? 30 : 72);
        ctx.fillRect(node.x0, node.y0, w, h);
        if (w > 70 && h > 16) {
          drawLabel(
            ctx,
            d.name,
            node.x0 + 4,
            node.y0 + Math.min(h / 2, 10),
            w - 8,
            dark ? "rgba(255,255,255,0.5)" : "rgba(24,24,27,0.5)",
          );
        }
        continue;
      }
      if (node.children) {
        // A directory frame; its children are drawn on top.
        ctx.fillStyle = hsl(
          hue,
          dark ? 26 : 32,
          dark ? 24 + Math.min(node.depth, 6) * 2.5 : 82 - Math.min(node.depth, 6) * 3,
        );
        ctx.fillRect(node.x0, node.y0, w, h);
        if (node.y1 - node.y0 > HEADER + 12 && w > 48) {
          drawLabel(
            ctx,
            `${d.name}  ${formatBytes(d.v)}`,
            node.x0 + 4,
            node.y0 + HEADER / 2 + 0.5,
            w - 8,
            dark ? "#e4e4e7" : "#27272a",
          );
        }
        continue;
      }
      // A leaf: a file, or a directory not expanded further.
      const light = dark ? 40 + Math.min(node.depth, 8) * 2 : 62 + Math.min(node.depth, 8) * 1.5;
      const sat = d.dir ? (dark ? 34 : 38) : dark ? 52 : 58;
      const grad = ctx.createLinearGradient(node.x0, node.y0, node.x1, node.y1);
      grad.addColorStop(0, hsl(hue, sat, light + 8));
      grad.addColorStop(1, hsl(hue, sat, light - 6));
      ctx.fillStyle = grad;
      ctx.fillRect(node.x0, node.y0, w, h);
      if (w > 56 && h > 30) {
        const color = dark ? "rgba(255,255,255,0.92)" : "rgba(24,24,27,0.88)";
        drawLabel(ctx, d.name, node.x0 + 4, node.y0 + 10, w - 8, color);
        drawLabel(
          ctx,
          formatBytes(d.v),
          node.x0 + 4,
          node.y0 + 24,
          w - 8,
          dark ? "rgba(255,255,255,0.6)" : "rgba(24,24,27,0.6)",
        );
      } else if (w > 40 && h > 15) {
        drawLabel(
          ctx,
          d.name,
          node.x0 + 3,
          node.y0 + h / 2,
          w - 6,
          dark ? "rgba(255,255,255,0.85)" : "rgba(24,24,27,0.8)",
        );
      }
    }
  }, [root, width, height, dark, dpr]);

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
    if (selected) {
      outline(ctx, selected, dark ? "#38bdf8" : "#0284c7", 2);
    }
    if (hoverNode) {
      outline(ctx, hoverNode, dark ? "#ffffff" : "#18181b", 1.5);
    }
  }, [root, hoverNode, selected, width, height, dark, dpr]);

  const hit = (e: React.MouseEvent): Rect | null => {
    if (!root) {
      return null;
    }
    const r = e.currentTarget.getBoundingClientRect();
    return findAt(root, e.clientX - r.left, e.clientY - r.top);
  };

  return (
    <div ref={boxRef} className="relative h-full w-full overflow-hidden">
      <canvas ref={canvasRef} className="absolute inset-0" />
      <canvas
        ref={overlayRef}
        className="absolute inset-0"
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
          onSelect(node.data.id);
          onContextMenu(e, node.data.id);
        }}
      />
      {!root && data && data.v <= 0 && (
        <div className="absolute inset-0 flex items-center justify-center text-zinc-500">This folder is empty.</div>
      )}
      {hover && root && (
        <Tooltip
          ref={tooltipRef}
          node={hover.node}
          total={root.value ?? 0}
          position={tooltipPosition(hover.x, hover.y, width, height)}
        />
      )}
    </div>
  );
}

function Tooltip({
  ref,
  node,
  total,
  position,
}: {
  ref: React.Ref<HTMLDivElement>;
  node: Rect;
  total: number;
  position: { left: number; top: number };
}) {
  const path = node.ancestors().reverse().slice(1, -1);
  return (
    <div
      ref={ref}
      className="pointer-events-none absolute z-10 rounded-md border border-zinc-200 bg-white/95 px-3 py-2 shadow-lg backdrop-blur dark:border-zinc-700 dark:bg-zinc-800/95"
      style={{ ...position, width: TOOLTIP_WIDTH }}
    >
      <div className="truncate font-medium">
        <bdi>{node.data.name}</bdi>
      </div>
      {path.length > 0 && (
        <div className="truncate text-[11px] text-zinc-600 dark:text-zinc-400">
          {path.map((n, i) => (
            <span key={n.data.id}>
              {i > 0 && " › "}
              <bdi>{n.data.name}</bdi>
            </span>
          ))}
        </div>
      )}
      <div className="tabular mt-1 flex justify-between text-zinc-700 dark:text-zinc-300">
        <span>{formatBytes(node.data.v)}</span>
        <span>{formatPercent(node.value ?? 0, total)} of view</span>
      </div>
      {node.data.dir && !node.data.other && (
        <div className="mt-0.5 text-[11px] text-zinc-500 dark:text-zinc-400">Double-click to open</div>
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
