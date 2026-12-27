import { type ReactNode, useEffect, useMemo, useState } from "react";
import { Info, TriangleAlert } from "lucide-react";
import { Health, type HealthReport, type HealthSample, type HealthTrendsData, type TrendWarning } from "../lib/api";
import { niceRange, niceTicks } from "../lib/chart";
import { formatBytes, formatCount } from "../lib/format";
import { type Point, formatWearRate, formatWriteRate } from "../lib/health";
import {
  type Band,
  type TrendRange,
  COUNTERS,
  TREND_RANGES,
  WEAR_LOW,
  counterSeries,
  dailyTemp,
  dailyWrites,
  forecastText,
  hoursPerDay,
  intRange,
  pointsOf,
  projection,
  projectionDays,
} from "../lib/healthTrends";
import { Segmented } from "./Segmented";
import { type ChartScales, TimeChart } from "./TimeChart";

/** At most this many samples are fetched for a range (merged by the backend). */
const MAX_POINTS = 400;
const CHART_H = 140;
const CHART_MARGIN = { top: 10, right: 14, bottom: 24, left: 56 };
const DAY = 86400;

const dayFmt = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });
const monthFmt = new Intl.DateTimeFormat(undefined, { month: "short", year: "numeric" });
const dayTime = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
});
const fullDay = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

interface RefLine {
  v: number;
  label: string;
  tone: "warn" | "danger";
}

/**
 * A drive's trends: its history over a chosen time range as small charts
 * (temperature, data written per day, wear with the forecast, the error
 * counters that are not zero), the wear forecast as text, and what is
 * getting worse. Fetched when shown, again after each reading.
 */
export function HealthTrends({
  report: r,
  now,
  onOpenSettings,
  onError,
}: {
  report: HealthReport;
  /** Unix seconds. */
  now: number;
  onOpenSettings: () => void;
  onError: (message: string) => void;
}) {
  const [range, setRange] = useState<TrendRange>(30);
  const [loaded, setLoaded] = useState<{ key: string; data: HealthTrendsData } | null>(null);
  const id = r.id;
  const readAt = r.readAt;
  const key = `${id}:${range}:${readAt}`;
  useEffect(() => {
    if (!id) {
      return;
    }
    let live = true;
    Health.HealthTrends(id, range, MAX_POINTS)
      .then((data) => {
        if (live) {
          setLoaded({ key, data });
        }
      })
      .catch((e: unknown) => {
        if (live) {
          setLoaded({ key, data: EMPTY });
          onError(errorText(e));
        }
      });
    return () => {
      live = false;
    };
  }, [id, range, readAt, key, onError]);

  // A drive without an ID (no model nor serial) has no history.
  const data = !id ? EMPTY : loaded?.key === key ? loaded.data : null;
  const samples = useMemo(() => data?.samples ?? [], [data]);
  const on = r.historyOn;
  const fc = data ? forecastText(data.forecast) : null;
  const warnings = data?.warnings ?? [];
  const perDay = hoursPerDay(samples);
  const facts = [
    r.summary.writeRate !== null && `${formatWriteRate(r.summary.writeRate)} written`,
    data?.forecast.available && `wear ${formatWearRate(data.forecast.ratePerDay * 365)}`,
    perDay !== null && `on ≈ ${perDay >= 10 ? Math.round(perDay) : perDay.toFixed(1)} h a day`,
  ].filter((x): x is string => !!x);

  return (
    <section aria-label="Trends" className="@container space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-[12px] font-semibold text-fg-muted">Trends</h3>
        <Segmented
          size="sm"
          label="Time range"
          value={range}
          options={TREND_RANGES.map(([v, label, hint]) => [v, label, hint] as const)}
          onChange={setRange}
        />
      </div>
      {facts.length > 0 && <p className="tabular text-[13px]">{facts.join(" · ")}</p>}
      {fc && (
        <div className="rounded-md border border-line bg-surface px-3 py-2">
          <div className="text-[13px] font-medium">{fc.headline}</div>
          {fc.basis && <div className="text-[12px] text-fg-muted">{fc.basis}</div>}
        </div>
      )}
      <TrendWarnings warnings={warnings} />
      {!on && (
        <div className="flex flex-wrap items-center gap-3 rounded-md border border-dashed border-line-strong px-3 py-2 text-[12px] text-fg-muted">
          <span className="min-w-0 flex-1">
            The health history is off{(data?.total ?? 0) > 0 ? ": what is shown was recorded before" : ""}. It is
            recorded along with the free space, every 6 hours while Moraina runs, when Disk history is on (Settings ›
            Integration).
          </span>
          <button
            onClick={onOpenSettings}
            className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed"
          >
            Turn it on in Settings
          </button>
        </div>
      )}
      {data === null ? (
        <div className="py-4 text-center text-[12px] text-fg-muted">Loading…</div>
      ) : samples.length < 2 ? (
        on && (
          <div className="text-[12px] text-fg-muted">
            Recorded every 6 hours while Moraina runs: the charts appear after a few readings.
          </div>
        )
      ) : (
        <TrendCharts samples={samples} data={data} report={r} now={now} />
      )}
    </section>
  );
}

const EMPTY: HealthTrendsData = {
  samples: [],
  first: 0,
  total: 0,
  warnings: [],
  tempLimit: 0,
  forecast: {
    available: false,
    reason: "no-data",
    from: 0,
    to: 0,
    basisDays: 0,
    points: 0,
    used: 0,
    fitted: 0,
    ratePerDay: 0,
    rateLow: 0,
    rateHigh: 0,
    to90: null,
    to100: null,
    confidence: "",
  },
};

function TrendWarnings({ warnings }: { warnings: TrendWarning[] }) {
  if (warnings.length === 0) {
    return null;
  }
  return (
    <ul aria-label="Getting worse" className="space-y-1.5">
      {warnings.map((w) => (
        <li
          key={w.kind}
          className={`flex gap-2 rounded-md border px-3 py-2 text-[12px] ${
            w.level === "warn" ? "border-warn/40 bg-warn/10" : "border-line bg-surface"
          }`}
        >
          {w.level === "warn" ? (
            <TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-warn-text" strokeWidth={2} aria-label="Warning" />
          ) : (
            <Info className="mt-0.5 size-3.5 shrink-0 text-accent-text" strokeWidth={2} aria-label="Note" />
          )}
          <span className="min-w-0">
            <span className="font-semibold text-fg">{w.title}.</span> <span className="text-fg-muted">{w.text}</span>
          </span>
        </li>
      ))}
    </ul>
  );
}

function TrendCharts({
  samples,
  data,
  report: r,
  now,
}: {
  samples: HealthSample[];
  data: HealthTrendsData;
  report: HealthReport;
  now: number;
}) {
  const { line: temp, band } = useMemo(() => dailyTemp(samples), [samples]);
  const lastTemp = [...samples].reverse().find((x) => typeof x.c === "number")?.c;
  const writes = useMemo(() => dailyWrites(samples), [samples]);
  const wear = useMemo(() => pointsOf(samples, "u"), [samples]);
  const spare = useMemo(() => pointsOf(samples, "s"), [samples]);
  const counters = useMemo(() => counterSeries(samples), [samples]);

  const first = samples[0]?.t ?? now;
  const t1 = Math.max(samples[samples.length - 1]?.t ?? now, Math.min(r.readAt, now));
  const t0 = Math.min(first, t1 - DAY);
  const spanDays = (t1 - t0) / DAY;
  const xLabel = (t: number) => (spanDays > 300 ? monthFmt : dayFmt).format(new Date(t * 1000));

  const f = data.forecast;
  const ahead = projectionDays(f, spanDays);
  const proj = projection(f, ahead);
  const wearT1 = proj ? Math.max(t1, f.to + ahead * DAY) : t1;

  const h = r.health;
  const tempLines: RefLine[] = [];
  if (data.tempLimit > 0) {
    tempLines.push({ v: data.tempLimit, label: `limit ${data.tempLimit} °C`, tone: "warn" });
  }
  if (h.tempCritical !== null && h.tempCritical > 0 && h.tempCritical !== data.tempLimit) {
    tempLines.push({ v: h.tempCritical, label: `critical ${h.tempCritical} °C`, tone: "danger" });
  }

  const charts: ReactNode[] = [];
  if (temp.length > 0) {
    const lo = Math.min(...temp.map((p) => p.v), ...band.map((b) => b.lo));
    const hi = Math.max(...temp.map((p) => p.v), ...band.map((b) => b.hi));
    // Show the limit when the temperature comes within 8 °C of it.
    const reach = Math.max(hi, ...tempLines.filter((l) => l.v - hi <= 8).map((l) => l.v + 1));
    charts.push(
      <TrendChart
        key="temp"
        title="Temperature"
        current={`${lastTemp ?? ""} °C`}
        points={temp}
        t0={t0}
        t1={t1}
        xLabel={xLabel}
        axis={niceRange(lo - 2, reach + 2, 3)}
        formatY={(v) => `${v} °C`}
        tip={(p) => tipOf(p, `${p.v} °C`, band)}
        legend={band.length > 0 ? "line: the day's median; band: its range" : undefined}
        summary={`from ${lo} to ${hi} °C`}
        refLines={tempLines}
        overlay={band.length > 0 ? (s) => <BandPath band={band} s={s} /> : undefined}
      />,
    );
  }
  if (writes.length > 0) {
    const hi = Math.max(...writes.map((p) => p.v));
    const avg = writes.reduce((a, p) => a + p.v, 0) / writes.length;
    charts.push(
      <TrendChart
        key="writes"
        title="Data written per day"
        current={`avg ${formatBytes(avg)}`}
        points={writes}
        t0={t0}
        t1={t1}
        xLabel={xLabel}
        axis={niceTicks(0, Math.max(hi * 1.1, 1), 3)}
        formatY={(v) => formatBytes(v)}
        tip={(p) => tipOf(p, `${formatBytes(p.v)} per day`)}
        summary={`up to ${formatBytes(hi)} a day, ${formatBytes(avg)} on average`}
        area
      />,
    );
  }
  if (wear.length > 0) {
    const lo = Math.min(...wear.map((p) => p.v));
    const top = Math.max(...wear.map((p) => p.v), proj?.mid[proj.mid.length - 1]?.v ?? 0);
    const axis = intRange(Math.max(0, lo - 2), Math.min(Math.max(top + 2, lo + 4), 110), 3);
    const wearLines: RefLine[] = [
      { v: WEAR_LOW, label: "10% left", tone: "warn" },
      { v: 100, label: "rated endurance", tone: "danger" },
    ];
    charts.push(
      <TrendChart
        key="wear"
        title="Wear (rated endurance used)"
        current={`${wear[wear.length - 1]?.v ?? ""}%`}
        points={wear}
        t0={t0}
        t1={wearT1}
        xLabel={xLabel}
        axis={axis}
        formatY={(v) => `${v}%`}
        tip={(p) => tipOf(p, `${p.v}% used`)}
        summary={`from ${lo}% to ${wear[wear.length - 1]?.v ?? lo}% used${proj ? ", with the forecast" : ""}`}
        refLines={wearLines}
        step
        overlay={proj ? (s) => <ProjectionPath proj={proj} hi={axis.hi} s={s} /> : undefined}
        footer={
          proj && (
            <div className="flex items-center gap-3 px-3 pt-1 text-[11px] text-fg-subtle">
              <span className="inline-flex items-center gap-1.5">
                <svg width="18" height="6" aria-hidden>
                  <line
                    x1="0"
                    x2="18"
                    y1="3"
                    y2="3"
                    stroke="var(--color-accent)"
                    strokeWidth="2"
                    strokeDasharray="4 3"
                  />
                </svg>
                forecast
              </span>
              <span className="inline-flex items-center gap-1.5">
                <span className="inline-block h-2 w-4 rounded-sm bg-accent/15" aria-hidden />
                likely range
              </span>
            </div>
          )
        }
      />,
    );
  }
  if (spare.length > 0 && Math.min(...spare.map((p) => p.v)) < 100) {
    const lo = Math.min(...spare.map((p) => p.v));
    const t = h.availableSpareThreshold;
    charts.push(
      <TrendChart
        key="spare"
        title="Available spare"
        current={`${spare[spare.length - 1]?.v ?? ""}%`}
        points={spare}
        t0={t0}
        t1={t1}
        xLabel={xLabel}
        axis={intRange(Math.max(0, Math.min(lo, t ?? lo) - 5), 100, 3)}
        formatY={(v) => `${v}%`}
        tip={(p) => tipOf(p, `${p.v}% spare`)}
        summary={`down to ${lo}%`}
        refLines={t !== null && t > 0 ? [{ v: t, label: `limit ${t}%`, tone: "danger" }] : []}
        step
      />,
    );
  }
  for (const c of counters.shown) {
    const hi = Math.max(...c.points.map((p) => p.v));
    const warn = c.key !== "us" && c.key !== "crc";
    charts.push(
      <TrendChart
        key={c.key}
        title={c.label}
        hint={c.hint}
        current={formatCount(c.last)}
        points={c.points}
        t0={t0}
        t1={t1}
        xLabel={xLabel}
        axis={intRange(0, Math.max(hi, 4), 3)}
        formatY={(v) => formatCount(v)}
        tip={(p) => tipOf(p, formatCount(p.v))}
        summary={`${c.rose ? "rose to" : "at"} ${formatCount(c.last)}`}
        step
        color={warn ? "var(--color-warn)" : undefined}
      />,
    );
  }

  const zero = counters.zero;
  return (
    <div className="space-y-3">
      <div className="grid gap-3 @2xl:grid-cols-2">{charts}</div>
      {zero.length > 0 && (
        <p className="text-[12px] text-fg-muted">
          {listText(zero)} stayed at 0{counters.shown.length === 0 ? ": no errors over this time" : ""}.
        </p>
      )}
      <ReadingsTable samples={samples} />
    </div>
  );
}

/** "A, b and c" (acronyms kept). */
function listText(items: string[]): string {
  const low = items.map((x, i) => (i > 0 && !/^[A-Z]{2}/.test(x) ? x.charAt(0).toLowerCase() + x.slice(1) : x));
  if (low.length <= 1) {
    return low.join("");
  }
  return `${low.slice(0, -1).join(", ")} and ${low[low.length - 1]}`;
}

function tipOf(p: Point, value: string, band?: Band[]): ReactNode {
  const b = band?.find((x) => x.t === p.t);
  return (
    <>
      <div className="text-fg-muted">{(b ? dayFmt : dayTime).format(new Date(p.t * 1000))}</div>
      <div className="tabular font-semibold">{b ? `median ${value}` : value}</div>
      {b && (
        <div className="tabular text-fg-muted">
          range {b.lo}–{b.hi} °C
        </div>
      )}
    </>
  );
}

/** The lowest to highest temperature of merged days, as a faint band. */
function BandPath({ band, s }: { band: Band[]; s: ChartScales }) {
  // One band per run of consecutive days (a gap of more than 2 days breaks it).
  const runs: Band[][] = [];
  for (const b of band) {
    const run = runs[runs.length - 1];
    const prev = run?.[run.length - 1];
    if (run && prev && b.t - prev.t <= 2 * DAY) {
      run.push(b);
    } else {
      runs.push([b]);
    }
  }
  const d = runs
    .map((run) => {
      if (run.length === 1) {
        const b = run[0];
        return b ? `M${s.x(b.t) - 1.5},${s.y(b.hi)}h3V${s.y(b.lo)}h-3Z` : "";
      }
      const top = run.map((b, i) => `${i ? "L" : "M"}${s.x(b.t).toFixed(1)},${s.y(b.hi).toFixed(1)}`).join("");
      const bottom = [...run]
        .reverse()
        .map((b) => `L${s.x(b.t).toFixed(1)},${s.y(b.lo).toFixed(1)}`)
        .join("");
      return `${top}${bottom}Z`;
    })
    .join("");
  return <path d={d} fill="var(--color-accent)" fillOpacity={0.14} stroke="none" />;
}

/** The wear forecast: a dashed line from the last reading, in a faint cone of its likely range. */
function ProjectionPath({
  proj,
  hi,
  s,
}: {
  proj: { mid: Point[]; lo: Point[]; hi: Point[] };
  hi: number;
  s: ChartScales;
}) {
  const clamp = (v: number) => s.y(Math.min(v, hi));
  const line = proj.mid.map((p, i) => `${i ? "L" : "M"}${s.x(p.t).toFixed(1)},${clamp(p.v).toFixed(1)}`).join("");
  const cone =
    proj.hi.map((p, i) => `${i ? "L" : "M"}${s.x(p.t).toFixed(1)},${clamp(p.v).toFixed(1)}`).join("") +
    [...proj.lo]
      .reverse()
      .map((p) => `L${s.x(p.t).toFixed(1)},${clamp(p.v).toFixed(1)}`)
      .join("") +
    "Z";
  const start = proj.mid[0];
  return (
    <g aria-hidden>
      {start && (
        <line
          x1={s.x(start.t)}
          x2={s.x(start.t)}
          y1={s.top}
          y2={s.bottom}
          stroke="var(--color-line-strong)"
          strokeDasharray="2 3"
        />
      )}
      <path d={cone} fill="var(--color-accent)" fillOpacity={0.16} stroke="none" />
      <path d={line} fill="none" stroke="var(--color-accent)" strokeWidth={2} strokeDasharray="5 4" />
    </g>
  );
}

function TrendChart({
  title,
  hint,
  current,
  points,
  t0,
  t1,
  xLabel,
  axis,
  formatY,
  tip,
  summary,
  refLines,
  overlay,
  area,
  step,
  color,
  footer,
  legend,
}: {
  title: string;
  /** A short key under the chart. */
  legend?: string;
  hint?: string;
  /** The latest value, beside the title. */
  current: string;
  points: Point[];
  t0: number;
  t1: number;
  xLabel: (t: number) => string;
  axis: { lo: number; hi: number; ticks: number[] };
  formatY: (v: number) => string;
  tip: (p: Point) => ReactNode;
  /** What the chart shows, for screen readers. */
  summary: string;
  refLines?: RefLine[];
  overlay?: (s: ChartScales) => ReactNode;
  area?: boolean;
  step?: boolean;
  color?: string;
  footer?: ReactNode;
}) {
  return (
    <figure className="m-0 min-w-0">
      <figcaption className="mb-1 flex items-baseline justify-between gap-2 text-[12px]">
        <span className="truncate font-medium text-fg-muted" title={hint}>
          {title}
        </span>
        <span className="tabular shrink-0 font-semibold text-fg">{current}</span>
      </figcaption>
      <div className="rounded-lg border border-line bg-surface py-1">
        <TimeChart
          points={points}
          t0={t0}
          t1={t1}
          height={CHART_H}
          lo={axis.lo}
          hi={axis.hi}
          ticks={axis.ticks}
          formatY={formatY}
          xLabel={xLabel}
          label={`${title}: ${summary}, ${fullDay.format(new Date(t0 * 1000))} to ${fullDay.format(new Date(Math.min(t1, points[points.length - 1]?.t ?? t1) * 1000))}`}
          margin={CHART_MARGIN}
          refLines={refLines}
          // Samples are taken every 6 hours, older ones merged to one a day.
          minGap={3 * DAY}
          area={area}
          step={step}
          color={color}
          overlay={overlay}
          tip={(i) => {
            const p = points[i];
            return p && tip(p);
          }}
        />
        {footer}
        {legend && <div className="px-3 pt-0.5 text-[11px] text-fg-subtle">{legend}</div>}
      </div>
    </figure>
  );
}

/** The readings of the range as a table, collapsed: the charts' text equivalent. */
function ReadingsTable({ samples }: { samples: HealthSample[] }) {
  const has = (k: keyof HealthSample) => samples.some((s) => typeof s[k] === "number");
  const cols: { key: keyof HealthSample; label: string; fmt: (v: number) => string }[] = [
    { key: "c" as const, label: "Temp.", fmt: (v: number) => `${v} °C` },
    { key: "u" as const, label: "Wear", fmt: (v: number) => `${v}%` },
    { key: "w" as const, label: "Written", fmt: (v: number) => formatBytes(v) },
    { key: "h" as const, label: "Hours on", fmt: (v: number) => formatCount(v) },
    { key: "s" as const, label: "Spare", fmt: (v: number) => `${v}%` },
    ...COUNTERS.map((c) => ({ key: c.key, label: c.label, fmt: (v: number) => formatCount(v) })),
  ].filter((c) => has(c.key));
  const rows = [...samples].reverse();
  return (
    <details className="text-[12px]">
      <summary className="cursor-default font-medium text-fg-muted focus-ring hover:text-fg">
        Readings as a table ({formatCount(samples.length)})
      </summary>
      <div className="mt-2 max-h-64 overflow-auto rounded-md border border-line">
        <table className="w-full">
          <caption className="sr-only">Health readings, newest first</caption>
          <thead className="sticky top-0 bg-sunken text-left text-fg-muted">
            <tr>
              <th scope="col" className="px-3 py-1 font-medium">
                Date
              </th>
              {cols.map((c) => (
                <th key={c.key} scope="col" className="px-3 py-1 text-right font-medium whitespace-nowrap">
                  {c.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody className="tabular divide-y divide-line select-text">
            {rows.map((s) => (
              <tr key={s.t}>
                <th scope="row" className="px-3 py-0.5 text-left font-normal whitespace-nowrap">
                  {dayTime.format(new Date(s.t * 1000))}
                </th>
                {cols.map((c) => {
                  const v = s[c.key];
                  return (
                    <td key={c.key} className="px-3 py-0.5 text-right whitespace-nowrap">
                      {typeof v === "number" ? c.fmt(v) : "–"}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  );
}
