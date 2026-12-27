import { type ReactNode, useLayoutEffect, useMemo, useRef, useState } from "react";
import { gapLimit } from "../lib/chart";
import { chartTipLeft } from "../lib/placement";
import { useSize } from "../lib/hooks";

/** A point of a time chart: Unix seconds and a value. */
interface ChartPoint {
  t: number;
  v: number;
}

/** A horizontal line across the plot: a limit such as a warning temperature. */
interface RefLine {
  v: number;
  label: string;
  /** warn: the warning color; danger: the danger color. */
  tone: "warn" | "danger";
}

interface Margin {
  top: number;
  right: number;
  bottom: number;
  left: number;
}

/** The scales of a plot, for drawing over it. */
export interface ChartScales {
  x: (t: number) => number;
  y: (v: number) => number;
  top: number;
  bottom: number;
  left: number;
  right: number;
}

const DEFAULT_MARGIN: Margin = { top: 12, right: 16, bottom: 28, left: 72 };
const TIP_WIDTH = 190;

/**
 * A line chart of values over time with a hover readout, as the free space
 * history draws it: gaps (Moraina was not running) break the line, lone
 * points show as dots.
 */
export function TimeChart({
  points,
  t0,
  t1,
  height,
  lo,
  hi,
  ticks,
  formatY,
  xLabel,
  tip,
  label,
  margin = DEFAULT_MARGIN,
  refLines = [],
  minGap,
  area = false,
  step = false,
  color = "var(--color-accent)",
  overlay,
}: {
  points: readonly ChartPoint[];
  /** The time range shown, Unix seconds. */
  t0: number;
  t1: number;
  height: number;
  /** The value range and the values labelled on the axis. */
  lo: number;
  hi: number;
  ticks: readonly number[];
  formatY: (v: number) => string;
  xLabel: (t: number) => string;
  /** The readout of the hovered point, by index. */
  tip: (i: number) => ReactNode;
  /** The chart's accessible name. */
  label: string;
  margin?: Margin;
  refLines?: readonly RefLine[];
  /** The shortest stretch between points drawn as a gap, in seconds. */
  minGap?: number;
  /**
   * A faint fill under the line, and dashed connectors across the gaps (so
   * a gap reads as "not recorded", not as the end of the data).
   */
  area?: boolean;
  /** Steps rather than slopes between points: for counters, which jump. */
  step?: boolean;
  /** The line's color (a CSS color or variable). */
  color?: string;
  /** Drawn under the line: a band, a projection. */
  overlay?: (s: ChartScales) => ReactNode;
}) {
  const M = margin;
  const [ref, { width }] = useSize<HTMLDivElement>();
  const [hover, setHover] = useState<number | null>(null);
  const w = Math.max(width, 200);
  const plotW = w - M.left - M.right;
  const plotH = height - M.top - M.bottom;

  const x = (t: number) => M.left + ((t - t0) / (t1 - t0 || 1)) * plotW;
  const y = (v: number) => M.top + (1 - (v - lo) / (hi - lo || 1)) * plotH;

  const gap = gapLimit(points, minGap);
  let d = "";
  let fill = ""; // the area under each run of joined points
  let gaps = ""; // dashed connectors across the gaps
  const bottom = (M.top + plotH).toFixed(1);
  const dots: ChartPoint[] = []; // points with no neighbour within the gap limit
  points.forEach((p, i) => {
    const prev = points[i - 1];
    const next = points[i + 1];
    const joinsPrev = !!prev && p.t - prev.t <= gap;
    const joinsNext = !!next && next.t - p.t <= gap;
    const px = x(p.t).toFixed(1);
    const py = y(p.v).toFixed(1);
    const stepTo = step && prev && joinsPrev ? `H${px}` : "";
    d += `${joinsPrev ? `${stepTo}L` : "M"}${px},${py}`;
    fill += joinsPrev ? `${stepTo}L${px},${py}` : `M${px},${bottom}L${px},${py}`;
    if (!joinsNext) {
      fill += `L${px},${bottom}Z`;
    }
    if (prev && !joinsPrev) {
      gaps += `M${x(prev.t).toFixed(1)},${y(prev.v).toFixed(1)}L${px},${py}`;
    }
    if (!joinsPrev && !joinsNext) {
      dots.push(p);
    }
  });

  const xTicks = useMemo(() => {
    const n = Math.max(2, Math.min(6, Math.floor(plotW / 110)));
    return Array.from({ length: n }, (_, i) => t0 + ((t1 - t0) * (i + 0.5)) / n);
  }, [t0, t1, plotW]);

  const hovered = hover === null ? undefined : points[hover];
  // The readout sits beside the hovered point, flipped to its left on the
  // right third of the plot; placed by its measured width before it is painted.
  const tipRef = useRef<HTMLDivElement>(null);
  const tipX = hovered ? x(hovered.t) : 0;
  useLayoutEffect(() => {
    const el = tipRef.current;
    if (el) {
      el.style.left = `${chartTipLeft(tipX, w - M.right, M.left, el.offsetWidth)}px`;
    }
  }, [tipX, w, M.left, M.right, hover]);
  const onMove = (e: React.PointerEvent<SVGRectElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const t = t0 + ((e.clientX - rect.left) / rect.width) * (t1 - t0);
    // The nearest point.
    let best = -1;
    let bestDist = Infinity;
    points.forEach((p, i) => {
      const dist = Math.abs(p.t - t);
      if (dist < bestDist) {
        best = i;
        bestDist = dist;
      }
    });
    setHover(best >= 0 ? best : null);
  };

  return (
    <div ref={ref} className="relative">
      <svg width={w} height={height} role="img" aria-label={label} className="block">
        {ticks.map((v) => (
          <g key={v}>
            <line x1={M.left} x2={w - M.right} y1={y(v)} y2={y(v)} stroke="var(--color-line)" strokeWidth={1} />
            <text x={M.left - 8} y={y(v)} dy="0.32em" textAnchor="end" className="tabular fill-fg-subtle text-[11px]">
              {formatY(v)}
            </text>
          </g>
        ))}
        {refLines
          .filter((r) => r.v >= lo && r.v <= hi)
          .map((r) => {
            const color = r.tone === "danger" ? "var(--color-danger-text)" : "var(--color-warn-text)";
            return (
              <g key={`${r.tone}:${r.v}`}>
                <line
                  x1={M.left}
                  x2={w - M.right}
                  y1={y(r.v)}
                  y2={y(r.v)}
                  stroke={color}
                  strokeWidth={1}
                  strokeDasharray="4 3"
                />
                <text x={w - M.right} y={y(r.v) - 3} textAnchor="end" fill={color} className="text-[10px]">
                  {r.label}
                </text>
              </g>
            );
          })}
        {xTicks.map((t) => (
          <text key={t} x={x(t)} y={height - 8} textAnchor="middle" className="fill-fg-subtle text-[11px]">
            {xLabel(t)}
          </text>
        ))}
        {overlay?.({ x, y, top: M.top, bottom: M.top + plotH, left: M.left, right: w - M.right })}
        {area && <path d={fill} fill={color} fillOpacity={0.08} stroke="none" />}
        {area && gaps && (
          <path d={gaps} fill="none" stroke={color} strokeOpacity={0.55} strokeWidth={1.25} strokeDasharray="3 4" />
        )}
        <path d={d} fill="none" stroke={color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
        {dots.map((p) => (
          <circle key={p.t} cx={x(p.t)} cy={y(p.v)} r={3} fill={color} />
        ))}
        {hovered && (
          <g pointerEvents="none">
            <line
              x1={x(hovered.t)}
              x2={x(hovered.t)}
              y1={M.top}
              y2={M.top + plotH}
              stroke="var(--color-line-strong)"
              strokeWidth={1}
            />
            <circle
              cx={x(hovered.t)}
              cy={y(hovered.v)}
              r={4.5}
              fill={color}
              stroke="var(--color-surface)"
              strokeWidth={2}
            />
          </g>
        )}
        <rect
          x={M.left}
          y={M.top}
          width={Math.max(0, plotW)}
          height={Math.max(0, plotH)}
          fill="transparent"
          onPointerMove={onMove}
          onPointerLeave={() => {
            setHover(null);
          }}
        />
      </svg>
      {hovered && hover !== null && (
        <div
          ref={tipRef}
          className="pointer-events-none absolute top-1 z-10 rounded-md border border-line bg-raised px-2.5 py-1.5 text-[12px] whitespace-nowrap shadow-md"
          style={{ left: chartTipLeft(tipX, w - M.right, M.left, TIP_WIDTH) }}
        >
          {tip(hover)}
        </div>
      )}
    </div>
  );
}
