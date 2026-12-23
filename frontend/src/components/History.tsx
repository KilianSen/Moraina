import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { LineChart, X } from "lucide-react";
import { Integration, type Sample, type Volume } from "../lib/api";
import { formatBytes, getUnits } from "../lib/format";
import { useSize } from "../lib/hooks";
import { SPARK_DAYS, useHistories } from "../lib/history";

/** The time ranges the detail view offers, in days. */
const RANGES: [number, string][] = [
  [1, "24 hours"],
  [7, "7 days"],
  [30, "30 days"],
  [90, "90 days"],
  [365, "1 year"],
];

/** The drive's name as the drive cards show it. */
function driveName(v: Volume | undefined, path: string) {
  if (!v) {
    return path;
  }
  return v.label && v.label !== v.path ? `${v.label} (${v.path.replace(/\\$/, "")})` : v.path;
}

/** "+4.2 GB" / "−4.2 GB": a change in free space. */
function formatChange(bytes: number) {
  if (Math.abs(bytes) < 1) {
    return "no change";
  }
  return `${bytes > 0 ? "+" : "−"}${formatBytes(Math.abs(bytes))}`;
}

const dayTime = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
});
const day = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });
const time = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });

/**
 * A drive card's sparkline: free space over the last SPARK_DAYS days and
 * how much it changed. Nothing for fewer than two samples.
 */
export function Sparkline({ samples }: { samples: Sample[] | undefined }) {
  const path = useMemo(() => (samples && samples.length >= 2 ? linePath(samples, 64, 16, 1.5) : null), [samples]);
  if (!samples || !path) {
    return null;
  }
  const first = samples[0];
  const last = samples[samples.length - 1];
  if (!first || !last) {
    return null;
  }
  const change = last.free - first.free;
  const label = `Free space ${formatChange(change)} in ${SPARK_DAYS} days`;
  return (
    <span className="flex shrink-0 items-center gap-1.5" title={label}>
      <svg width={64} height={16} viewBox="0 0 64 16" aria-hidden className="overflow-visible">
        <path d={path} fill="none" stroke="var(--color-accent)" strokeWidth={1.5} strokeLinejoin="round" />
      </svg>
      <span className="sr-only">{label}</span>
      <span aria-hidden className={`tabular text-[11px] ${change < 0 ? "text-fg-muted" : "text-fg-subtle"}`}>
        {formatChange(change)}
      </span>
    </span>
  );
}

/**
 * An SVG path through the free space of samples, scaled to w×h (minus pad)
 * between their own minimum and maximum. Gaps (DiskVis was not running)
 * break the line.
 */
function linePath(samples: Sample[], w: number, h: number, pad: number) {
  const t0 = samples[0]?.t ?? 0;
  const t1 = samples[samples.length - 1]?.t ?? t0;
  let lo = Infinity;
  let hi = -Infinity;
  for (const s of samples) {
    lo = Math.min(lo, s.free);
    hi = Math.max(hi, s.free);
  }
  const span = hi - lo || 1;
  const x = (t: number) => pad + ((t - t0) / (t1 - t0 || 1)) * (w - 2 * pad);
  const y = (f: number) => (hi === lo ? h / 2 : pad + (1 - (f - lo) / span) * (h - 2 * pad));
  const gap = gapLimit(samples);
  let d = "";
  let prev: Sample | undefined;
  for (const s of samples) {
    const cmd = !prev || s.t - prev.t > gap ? "M" : "L";
    d += `${cmd}${x(s.t).toFixed(1)},${y(s.free).toFixed(1)}`;
    prev = s;
  }
  return d;
}

/**
 * The longest stretch between two samples drawn as a line: four times the
 * usual spacing, at least two hours. Longer ones are gaps.
 */
function gapLimit(samples: Sample[]) {
  const steps: number[] = [];
  for (let i = 1; i < samples.length; i++) {
    const a = samples[i - 1];
    const b = samples[i];
    if (a && b) {
      steps.push(b.t - a.t);
    }
  }
  steps.sort((a, b) => a - b);
  const median = steps[Math.floor(steps.length / 2)] ?? 0;
  return Math.max(4 * median, 2 * 3600);
}

/**
 * Round numbers for a byte axis between lo and hi: about `count` of them,
 * round in the unit they are shown in (GiB or GB, …).
 */
function niceTicks(lo: number, hi: number, count: number) {
  const base = getUnits() === "decimal" ? 1000 : 1024;
  let unit = 1;
  while (hi / unit >= base) {
    unit *= base;
  }
  const r = niceRange(lo / unit, hi / unit, count);
  return { lo: r.lo * unit, hi: r.hi * unit, ticks: r.ticks.map((t) => t * unit) };
}

function niceRange(lo: number, hi: number, count: number) {
  const span = hi - lo;
  if (span <= 0) {
    return { lo: lo - 1, hi: hi + 1, ticks: [lo] };
  }
  const raw = span / count;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = ([1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? 10 * mag) || 1;
  const nlo = Math.floor(lo / step) * step;
  const nhi = Math.ceil(hi / step) * step;
  const ticks: number[] = [];
  for (let v = nlo; v <= nhi + step / 2; v += step) {
    ticks.push(v);
  }
  return { lo: nlo, hi: nhi, ticks };
}

const CHART_H = 260;
const M = { top: 12, right: 16, bottom: 28, left: 72 };

/** The free space of one drive as a line chart with a hover readout. */
function FreeSpaceChart({ samples, days, now }: { samples: Sample[]; days: number; now: number }) {
  const [ref, { width }] = useSize<HTMLDivElement>();
  const [hover, setHover] = useState<number | null>(null);
  const w = Math.max(width, 200);
  const plotW = w - M.left - M.right;
  const plotH = CHART_H - M.top - M.bottom;

  const t0 = now - days * 86400;
  const t1 = now;
  const { lo, hi, ticks } = useMemo(() => {
    let min = Infinity;
    let max = -Infinity;
    for (const s of samples) {
      min = Math.min(min, s.free);
      max = Math.max(max, s.free);
    }
    // Some room above and below, never below zero.
    const pad = Math.max((max - min) * 0.1, max * 0.002, 1);
    return niceTicks(Math.max(0, min - pad), max + pad, 4);
  }, [samples]);

  const x = (t: number) => M.left + ((t - t0) / (t1 - t0)) * plotW;
  const y = (f: number) => M.top + (1 - (f - lo) / (hi - lo || 1)) * plotH;

  const gap = gapLimit(samples);
  let d = "";
  const dots: Sample[] = []; // samples with no neighbour within the gap limit
  samples.forEach((s, i) => {
    const prev = samples[i - 1];
    const next = samples[i + 1];
    const joinsPrev = !!prev && s.t - prev.t <= gap;
    const joinsNext = !!next && next.t - s.t <= gap;
    d += `${joinsPrev ? "L" : "M"}${x(s.t).toFixed(1)},${y(s.free).toFixed(1)}`;
    if (!joinsPrev && !joinsNext) {
      dots.push(s);
    }
  });

  const xTicks = useMemo(() => {
    const n = Math.max(2, Math.min(6, Math.floor(plotW / 110)));
    return Array.from({ length: n }, (_, i) => t0 + ((t1 - t0) * (i + 0.5)) / n);
  }, [t0, t1, plotW]);
  const xLabel = (t: number) => (days <= 1 ? time : day).format(new Date(t * 1000));

  const hovered = hover === null ? undefined : samples[hover];
  const onMove = (e: React.PointerEvent<SVGRectElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const t = t0 + ((e.clientX - rect.left) / rect.width) * (t1 - t0);
    // The nearest sample.
    let best = -1;
    let bestDist = Infinity;
    samples.forEach((s, i) => {
      const dist = Math.abs(s.t - t);
      if (dist < bestDist) {
        best = i;
        bestDist = dist;
      }
    });
    setHover(best >= 0 ? best : null);
  };

  return (
    <div ref={ref} className="relative">
      <svg width={w} height={CHART_H} role="img" aria-label="Free space over time" className="block">
        {ticks.map((v) => (
          <g key={v}>
            <line x1={M.left} x2={w - M.right} y1={y(v)} y2={y(v)} stroke="var(--color-line)" strokeWidth={1} />
            <text x={M.left - 8} y={y(v)} dy="0.32em" textAnchor="end" className="tabular fill-fg-subtle text-[11px]">
              {formatBytes(v)}
            </text>
          </g>
        ))}
        {xTicks.map((t) => (
          <text key={t} x={x(t)} y={CHART_H - 8} textAnchor="middle" className="fill-fg-subtle text-[11px]">
            {xLabel(t)}
          </text>
        ))}
        <path
          d={d}
          fill="none"
          stroke="var(--color-accent)"
          strokeWidth={2}
          strokeLinejoin="round"
          strokeLinecap="round"
        />
        {dots.map((s) => (
          <circle key={s.t} cx={x(s.t)} cy={y(s.free)} r={3} fill="var(--color-accent)" />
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
              cy={y(hovered.free)}
              r={4.5}
              fill="var(--color-accent)"
              stroke="var(--color-surface)"
              strokeWidth={2}
            />
          </g>
        )}
        <rect
          x={M.left}
          y={M.top}
          width={plotW}
          height={plotH}
          fill="transparent"
          onPointerMove={onMove}
          onPointerLeave={() => {
            setHover(null);
          }}
        />
      </svg>
      {hovered && (
        <div
          className="pointer-events-none absolute top-1 z-10 rounded-md border border-line bg-raised px-2.5 py-1.5 text-[12px] shadow-md"
          style={{
            left: Math.min(Math.max(x(hovered.t) + 12, M.left), w - 190),
          }}
        >
          <div className="text-fg-muted">{dayTime.format(new Date(hovered.t * 1000))}</div>
          <div className="tabular font-semibold">{formatBytes(hovered.free)} free</div>
          <div className="tabular text-fg-muted">
            {((hovered.free / hovered.total) * 100).toFixed(1)}% of {formatBytes(hovered.total)}
          </div>
        </div>
      )}
    </div>
  );
}

/** The samples as a table, newest first, for those who cannot use the chart. */
function SampleTable({ samples }: { samples: Sample[] }) {
  const rows = samples.slice(-60).reverse();
  return (
    <details className="mt-3 text-[12px]">
      <summary className="cursor-default text-fg-muted focus-ring hover:text-fg">
        Show as a table{samples.length > rows.length ? ` (latest ${rows.length})` : ""}
      </summary>
      <div className="mt-2 max-h-56 overflow-y-auto rounded-md border border-line">
        <table className="w-full">
          <thead className="sticky top-0 bg-sunken text-left text-fg-muted">
            <tr>
              <th className="px-3 py-1 font-medium">Time</th>
              <th className="px-3 py-1 text-right font-medium">Free</th>
              <th className="px-3 py-1 text-right font-medium">Size</th>
            </tr>
          </thead>
          <tbody className="tabular divide-y divide-line select-text">
            {rows.map((s) => (
              <tr key={s.t}>
                <td className="px-3 py-1">{dayTime.format(new Date(s.t * 1000))}</td>
                <td className="px-3 py-1 text-right">{formatBytes(s.free)}</td>
                <td className="px-3 py-1 text-right">{formatBytes(s.total)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  );
}

/**
 * "Free space over time": a dialog with a drive's history as a line chart
 * and a time range to choose.
 */
export function HistorySheet({
  volumes,
  initialPath,
  recording,
  onOpenSettings,
  onClose,
}: {
  volumes: Volume[];
  initialPath?: string;
  /** Whether history is being recorded (Settings > Integration). */
  recording: boolean;
  onOpenSettings: () => void;
  onClose: () => void;
}) {
  const titleId = useId();
  const dialogRef = useRef<HTMLDivElement>(null);
  const [days, setDays] = useState(30);
  const [path, setPath] = useState(initialPath ?? volumes.find((v) => v.available)?.path ?? "");
  // The samples of the shown drive and range, and when they were fetched.
  const key = `${path}|${days}`;
  const [loaded, setLoaded] = useState<{ key: string; at: number; samples: Sample[] } | null>(null);
  const samples = loaded?.key === key ? loaded.samples : null;
  const histories = useHistories(0, 1, null); // which drives have any history at all

  useEffect(() => {
    let live = true;
    const done = (list: Sample[]) => {
      if (live) {
        setLoaded({ key: `${path}|${days}`, at: Date.now() / 1000, samples: list });
      }
    };
    Integration.History(path, days, 600)
      .then((s) => {
        done(s ?? []);
      })
      .catch((e: unknown) => {
        console.error(e);
        done([]);
      });
    return () => {
      live = false;
    };
  }, [path, days]);

  useLayoutEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    dialogRef.current?.querySelector<HTMLElement>("button")?.focus();
    return () => {
      if (previous?.isConnected) {
        previous.focus();
      }
    };
  }, []);

  // Drives listed now, and drives that have history but are gone.
  const drives = useMemo(() => {
    const list = volumes.map((v) => ({ path: v.path, name: driveName(v, v.path) }));
    for (const p of histories.keys()) {
      if (!list.some((d) => d.path === p)) {
        list.push({ path: p, name: `${p} (not connected)` });
      }
    }
    return list;
  }, [volumes, histories]);

  const first = samples?.[0];
  const last = samples?.[samples.length - 1];

  return createPortal(
    <div
      className="no-drag fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-6 dark:bg-black/45"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          onClose();
        }
        e.stopPropagation();
      }}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="flex max-h-full w-[min(820px,100%)] flex-col overflow-hidden rounded-xl border border-line bg-canvas shadow-[0_8px_48px_rgb(0_0_0/0.25)]"
      >
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-line bg-surface px-4">
          <LineChart className="size-4 text-fg-muted" />
          <h2 id={titleId} className="text-[15px] font-semibold">
            Free space over time
          </h2>
          <div className="flex-1" />
          <button
            className="flex size-8 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
            title="Close (Esc)"
            aria-label="Close"
            onClick={onClose}
          >
            <X className="size-4" />
          </button>
        </header>
        <div className="min-h-0 overflow-y-auto px-5 py-4">
          <div className="mb-4 flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2">
              <span className="text-fg-muted">Drive</span>
              <select
                value={path}
                onChange={(e) => {
                  setPath(e.target.value);
                }}
                className="h-7 rounded-md border border-line-strong bg-surface px-2 focus-ring"
              >
                {drives.map((d) => (
                  <option key={d.path} value={d.path}>
                    {d.name}
                  </option>
                ))}
              </select>
            </label>
            <div className="flex-1" />
            <div
              role="radiogroup"
              aria-label="Time range"
              className="flex rounded-md border border-line-strong bg-sunken p-0.5"
            >
              {RANGES.map(([d, label]) => (
                <button
                  key={d}
                  role="radio"
                  aria-checked={days === d}
                  onClick={() => {
                    setDays(d);
                  }}
                  className={`rounded px-2.5 py-0.5 font-medium whitespace-nowrap focus-ring transition-colors ${
                    days === d ? "bg-surface text-fg shadow-sm" : "text-fg-muted hover:text-fg"
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
          {first && last ? (
            <>
              <p className="mb-3 text-[13px]">
                <span className="tabular font-semibold">{formatBytes(last.free)}</span>{" "}
                <span className="text-fg-muted">
                  free of {formatBytes(last.total)} · {formatChange(last.free - first.free)} since{" "}
                  {dayTime.format(new Date(first.t * 1000))}
                </span>
              </p>
              <div className="rounded-lg border border-line bg-surface py-2">
                <FreeSpaceChart samples={samples} days={days} now={loaded?.at ?? 0} />
              </div>
              <SampleTable samples={samples} />
            </>
          ) : (
            <div className="flex h-[260px] flex-col items-center justify-center gap-3 rounded-lg border border-dashed border-line-strong text-center text-fg-muted">
              {samples === null ? (
                <span>Loading…</span>
              ) : (
                <>
                  <span>No free space recorded for this drive in this time.</span>
                  {!recording && (
                    <>
                      <span className="max-w-md text-[12px]">
                        DiskVis records the free space of every drive while it runs, if you turn it on. With the tray
                        icon it keeps recording while the window is closed.
                      </span>
                      <button
                        onClick={onOpenSettings}
                        className="inline-flex h-7 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed"
                      >
                        Turn it on in Settings
                      </button>
                    </>
                  )}
                </>
              )}
            </div>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}
