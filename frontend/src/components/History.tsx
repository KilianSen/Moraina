import { useEffect, useId, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import { LineChart, X } from "lucide-react";
import { Integration, type Sample, type Volume } from "../lib/api";
import { gapLimit, niceTicks } from "../lib/chart";
import { formatBytes } from "../lib/format";
import { SPARK_DAYS, useHistories } from "../lib/history";
import { TimeChart } from "./TimeChart";
import { Segmented } from "./Segmented";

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
 * between their own minimum and maximum. Gaps (Moraina was not running)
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
  // A floor on the span keeps a few MB of churn from looking like a cliff:
  // 1% of the drive (or of the free space when the size is unknown), at least 64 MiB.
  const total = samples[samples.length - 1]?.total ?? 0;
  const size = total > 0 ? total : hi;
  const floor = Math.max(size * 0.01, 64 * 1024 * 1024);
  if (hi - lo < floor) {
    const mid = (hi + lo) / 2;
    lo = mid - floor / 2;
    hi = mid + floor / 2;
  }
  const span = hi - lo || 1;
  const x = (t: number) => pad + ((t - t0) / (t1 - t0 || 1)) * (w - 2 * pad);
  const y = (f: number) => pad + (1 - (f - lo) / span) * (h - 2 * pad);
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

const CHART_H = 260;
/** The free space of one drive as a line chart with a hover readout. */
function FreeSpaceChart({ samples, days, now }: { samples: Sample[]; days: number; now: number }) {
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
  const points = useMemo(() => samples.map((s) => ({ t: s.t, v: s.free })), [samples]);
  const label = useMemo(() => chartLabel(samples, days), [samples, days]);
  return (
    <TimeChart
      points={points}
      t0={now - days * 86400}
      t1={now}
      height={CHART_H}
      lo={lo}
      hi={hi}
      ticks={ticks}
      formatY={formatBytes}
      xLabel={(t) => (days <= 1 ? time : day).format(new Date(t * 1000))}
      label={label}
      area
      tip={(i) => {
        const s = samples[i];
        return (
          s && (
            <>
              <div className="text-fg-muted">{dayTime.format(new Date(s.t * 1000))}</div>
              <div className="tabular font-semibold">{formatBytes(s.free)} free</div>
              {s.total > 0 && (
                <div className="tabular text-fg-muted">
                  {((s.free / s.total) * 100).toFixed(1)}% of {formatBytes(s.total)}
                </div>
              )}
            </>
          )
        );
      }}
    />
  );
}

/** The chart's accessible name: the range shown and what free space did in it. */
function chartLabel(samples: Sample[], days: number) {
  const range = RANGES.find(([d]) => d === days)?.[1] ?? `${days} days`;
  const first = samples[0];
  const last = samples[samples.length - 1];
  if (!first || !last) {
    return `Free space over the last ${range}: nothing recorded`;
  }
  let min = first;
  let max = first;
  for (const s of samples) {
    if (s.free < min.free) {
      min = s;
    }
    if (s.free > max.free) {
      max = s;
    }
  }
  const change = last.free - first.free;
  const trend = Math.abs(change) < 1 ? "unchanged" : change > 0 ? "rising" : "falling";
  return (
    `Free space over the last ${range}, ${trend}: ${formatBytes(first.free)} on ${dayTime.format(new Date(first.t * 1000))}, ` +
    `${formatBytes(last.free)} now (${formatChange(change)}). ` +
    `Lowest ${formatBytes(min.free)}, highest ${formatBytes(max.free)}.`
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
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({ onClose });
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
      ref={modalRef}
      className={`${MODAL_OVERLAY} flex items-center justify-center bg-black/25 p-6 dark:bg-black/45`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
      onKeyDown={onModalKey}
    >
      <div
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
                className="h-7 rounded-md border border-control bg-surface px-2 focus-ring"
              >
                {drives.map((d) => (
                  <option key={d.path} value={d.path}>
                    {d.name}
                  </option>
                ))}
              </select>
            </label>
            <div className="flex-1" />
            <Segmented label="Time range" value={days} options={RANGES} onChange={setDays} />
          </div>
          {first && last ? (
            <>
              <p className="tabular mb-3 text-[13px]">
                <span className="font-semibold">{formatBytes(last.free)}</span>{" "}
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
                  <span>No free space recorded for this drive in this time range.</span>
                  {!recording && (
                    <>
                      <span className="max-w-md text-[12px]">
                        Moraina records the free space of every drive while it runs, if you turn it on. With the tray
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
