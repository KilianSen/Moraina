import type { HealthSample, WearETA, WearForecast } from "./api";
import { niceRange } from "./chart";
import type { Point } from "./health";

/**
 * Pure helpers for the drive health trends (HealthTrends.tsx): the series
 * the charts draw, and the wear forecast as text. The forecast itself is
 * computed by the backend (health.ForecastWear).
 */

/** The time ranges offered, in days (0: all of the history). */
export const TREND_RANGES = [
  [30, "30 d", "The last 30 days"],
  [365, "1 y", "The last year"],
  [0, "All", "All of the history"],
] as const;

export type TrendRange = (typeof TREND_RANGES)[number][0];

/** Wear at which "10% left" is reached, percent (as the backend). */
export const WEAR_LOW = 90;

/** The error counters charted, worst first, with their sample key. */
export const COUNTERS = [
  { key: "m", label: "Media errors", hint: "Data the drive could not read back correctly" },
  { key: "p", label: "Pending sectors", hint: "Unreadable sectors waiting to be replaced (SMART 197)" },
  { key: "x", label: "Uncorrectable sectors", hint: "Sectors the drive's own scan could not read (SMART 198)" },
  { key: "r", label: "Reallocated sectors", hint: "Sectors replaced with spares (SMART 5)" },
  { key: "ru", label: "Reported errors", hint: "Reads the drive could not correct (SMART 187)" },
  { key: "crc", label: "CRC errors", hint: "Data garbled in the cable or connector (SMART 199)" },
] as const;

export type CounterKey = (typeof COUNTERS)[number]["key"] | "us";

type NumKey = "w" | "rd" | "u" | "h" | "c" | "cn" | "cx" | "s" | "p" | "r" | "x" | "crc" | "ru" | "m" | "us";

/** The values of one field as points, leaving out samples without one. */
export function pointsOf(samples: readonly HealthSample[], key: NumKey): Point[] {
  const out: Point[] = [];
  for (const s of samples) {
    const v = s[key];
    if (typeof v === "number") {
      out.push({ t: s.t, v });
    }
  }
  return out;
}

/** A temperature band point: the lowest and highest of a merged day. */
export interface Band {
  t: number;
  lo: number;
  hi: number;
}

/** The temperature range of the samples that stand for a whole day (merged). */
export function tempBand(samples: readonly HealthSample[]): Band[] {
  const out: Band[] = [];
  for (const s of samples) {
    const lo = s.cn ?? s.c;
    const hi = s.cx ?? s.c;
    if (typeof lo === "number" && typeof hi === "number" && hi > lo) {
      out.push({ t: s.t, lo, hi });
    }
  }
  return out;
}

const DAY = 86400;

/**
 * The temperature by day (UTC, as the backend merges old samples): the
 * median of the day's readings at its middle, and the day's range. Below
 * `minDays` days of readings the readings themselves are kept, each its
 * own range.
 */
export function dailyTemp(samples: readonly HealthSample[], minDays = 10): { line: Point[]; band: Band[] } {
  const raw = pointsOf(samples, "c");
  const first = raw[0];
  const last = raw[raw.length - 1];
  if (!first || !last) {
    return { line: [], band: [] };
  }
  if (last.t - first.t < minDays * DAY) {
    return { line: raw, band: tempBand(samples) };
  }
  const days = new Map<number, { vals: number[]; lo: number; hi: number }>();
  for (const s of samples) {
    if (typeof s.c !== "number") {
      continue;
    }
    const k = Math.floor(s.t / DAY);
    const d = days.get(k) ?? { vals: [], lo: Infinity, hi: -Infinity };
    d.vals.push(s.c);
    d.lo = Math.min(d.lo, s.cn ?? s.c);
    d.hi = Math.max(d.hi, s.cx ?? s.c);
    days.set(k, d);
  }
  const sorted = [...days.entries()].sort(([a], [b]) => a - b);
  // Today, begun with a single reading, is folded into yesterday rather
  // than drawn as a day of its own.
  const today = sorted[sorted.length - 1];
  const yesterday = sorted[sorted.length - 2];
  if (today && yesterday && today[1].vals.length === 1 && today[0] === yesterday[0] + 1) {
    yesterday[1].vals.push(...today[1].vals);
    yesterday[1].lo = Math.min(yesterday[1].lo, today[1].lo);
    yesterday[1].hi = Math.max(yesterday[1].hi, today[1].hi);
    sorted.pop();
  }
  const line: Point[] = [];
  const band: Band[] = [];
  for (const [k, d] of sorted) {
    const t = Math.min(k * DAY + DAY / 2, last.t);
    const vals = d.vals.sort((a, b) => a - b);
    const mid =
      vals.length % 2
        ? vals[(vals.length - 1) / 2]
        : ((vals[vals.length / 2 - 1] ?? 0) + (vals[vals.length / 2] ?? 0)) / 2;
    line.push({ t, v: Math.round(mid ?? 0) });
    band.push({ t, lo: d.lo, hi: d.hi });
  }
  return { line, band };
}

/**
 * The data written per day, in buckets of a day (or longer, so that there
 * are at most `maxBuckets`): the growth of the "written" counter between
 * samples at most three days apart, put in the bucket of the later one,
 * over the time it took. A counter that went backwards starts over.
 * Each point sits at its bucket's middle.
 */
export function dailyWrites(samples: readonly HealthSample[], maxBuckets = 120): Point[] {
  const w = pointsOf(samples, "w");
  const first = w[0];
  const last = w[w.length - 1];
  if (!first || !last || w.length < 2) {
    return [];
  }
  const width = Math.max(DAY, Math.ceil((last.t - first.t) / maxBuckets / DAY) * DAY);
  const buckets = new Map<number, { bytes: number; secs: number }>();
  for (let i = 1; i < w.length; i++) {
    const a = w[i - 1];
    const b = w[i];
    if (!a || !b || b.v < a.v || b.t - a.t > 3 * DAY || b.t <= a.t) {
      continue;
    }
    const k = Math.floor(b.t / width);
    const cur = buckets.get(k) ?? { bytes: 0, secs: 0 };
    cur.bytes += b.v - a.v;
    cur.secs += b.t - a.t;
    buckets.set(k, cur);
  }
  return [...buckets.entries()]
    .filter(([, x]) => x.secs >= 3 * 3600)
    .sort(([a], [b]) => a - b)
    .map(([k, x]) => ({ t: Math.min(k * width + width / 2, last.t), v: (x.bytes * DAY) / x.secs }));
}

/** Hours powered on per day over the samples, null if unknown. */
export function hoursPerDay(samples: readonly HealthSample[]): number | null {
  const h = pointsOf(samples, "h");
  const a = h[0];
  const b = h[h.length - 1];
  if (!a || !b || b.t - a.t < DAY || b.v < a.v) {
    return null;
  }
  return Math.min(24, ((b.v - a.v) * DAY) / (b.t - a.t));
}

/** A counter as charted: its points, and whether it is worth a chart. */
export interface CounterSeries {
  key: CounterKey;
  label: string;
  hint: string;
  points: Point[];
  last: number;
  /** It rose over the range. */
  rose: boolean;
}

/**
 * The error counters that have something to show: any that is above zero
 * in the range. Unsafe shutdowns count normal events, so only when they
 * rose. `zero` lists the counters the drive gives that stayed at 0.
 */
export function counterSeries(samples: readonly HealthSample[]): { shown: CounterSeries[]; zero: string[] } {
  const shown: CounterSeries[] = [];
  const zero: string[] = [];
  const all = [
    ...COUNTERS,
    { key: "us" as const, label: "Unsafe shutdowns", hint: "Power lost without the drive being told first" },
  ];
  for (const c of all) {
    const points = pointsOf(samples, c.key);
    const first = points[0];
    const lastP = points[points.length - 1];
    if (!first || !lastP) {
      continue;
    }
    const max = Math.max(...points.map((p) => p.v));
    const rose = lastP.v > first.v;
    if (c.key === "us" ? !rose : max === 0) {
      if (c.key !== "us") {
        zero.push(c.label);
      }
      continue;
    }
    shown.push({ key: c.key, label: c.label, hint: c.hint, points, last: lastP.v, rose });
  }
  return { shown, zero };
}

/** A span of days as text, a little finer than formatDays: "5 days", "12 weeks", "8 months", "2.2 years". */
export function spanText(d: number): string {
  const n = Math.max(0, Math.round(d));
  if (n < 14) {
    return `${n} ${n === 1 ? "day" : "days"}`;
  }
  if (n < 90) {
    return `${Math.round(n / 7)} weeks`;
  }
  if (n < 730) {
    return `${Math.round(n / 30.4)} months`;
  }
  const y = n / 365;
  return `${y < 10 ? y.toFixed(1) : Math.round(y)} years`;
}

/** A span of days as text, capped: "≈ 8 months", "more than 20 years". */
export function etaDays(d: number): string {
  if (d >= 20 * 365) {
    return "more than 20 years";
  }
  return `≈ ${spanText(Math.max(1, d))}`;
}

/** The likely range of an estimate: "likely between 6 months and 14 months", or "6 months at the earliest". */
function etaRange(e: WearETA): string {
  const early = spanText(Math.max(1, e.early));
  if (e.late === null || e.late >= 20 * 365) {
    return `${early} at the earliest`;
  }
  const late = spanText(Math.max(1, e.late));
  return late === early ? "" : `likely between ${early} and ${late}`;
}

const CONFIDENCE: Record<string, string> = {
  rough: "a rough estimate",
  fair: "a fair estimate",
  good: "a firm estimate",
};

/** The forecast as text: a headline and what it is based on; null with no wear figure. */
export function forecastText(f: WearForecast): { headline: string; basis: string | null } | null {
  const days = Math.max(0, Math.round(f.basisDays));
  if (!f.available) {
    switch (f.reason) {
      case "short":
        return {
          headline: "Not enough history for a wear forecast yet",
          basis: `It needs readings over at least a week; the history covers ${spanText(days)} so far.`,
        };
      case "no-wear":
        return {
          headline: `No measurable wear over ${spanText(days)}`,
          basis: "The drive counts its wear in whole percents: a forecast follows once it moves.",
        };
      default:
        return null;
    }
  }
  const basis = `Based on ${spanText(days)} of readings: ${CONFIDENCE[f.confidence] ?? "an estimate"}.`;
  const to90 = f.to90;
  const to100 = f.to100;
  if (to100?.days === 0) {
    return { headline: `The rated endurance is used up (${f.used}% used)`, basis };
  }
  if (to90?.days === 0) {
    const rest = to100 ? `: at the current rate all of it is used in ${etaDays(to100.days)}` : "";
    return { headline: `10% or less of the rated endurance is left${rest}`, basis };
  }
  if (!to90) {
    return null;
  }
  const range = etaRange(to90);
  return {
    headline: `At the current rate, 10% of the rated endurance is left in ${etaDays(to90.days)}${range ? ` (${range})` : ""}`,
    basis,
  };
}

/** The wear projection drawn after the last reading: the fitted line and its likely range, `days` ahead. */
export function projection(f: WearForecast, days: number): { mid: Point[]; lo: Point[]; hi: Point[] } | null {
  if (!f.available || days <= 0) {
    return null;
  }
  const steps = 12;
  const mid: Point[] = [];
  const lo: Point[] = [];
  const hi: Point[] = [];
  for (let i = 0; i <= steps; i++) {
    const d = (days * i) / steps;
    const t = f.to + d * DAY;
    mid.push({ t, v: f.fitted + f.ratePerDay * d });
    lo.push({ t, v: f.fitted + f.rateLow * d });
    hi.push({ t, v: f.fitted + f.rateHigh * d });
  }
  return { mid, lo, hi };
}

/** How far ahead to project, in days: to 10% left if that is near, else a share of the range shown. */
export function projectionDays(f: WearForecast, spanDays: number): number {
  if (!f.available) {
    return 0;
  }
  const base = Math.max(14, spanDays * 0.35);
  const to90 = f.to90?.days ?? 0;
  if (to90 > 0 && to90 <= spanDays * 1.5) {
    return Math.max(base, to90);
  }
  const to100 = f.to100?.days ?? 0;
  if (to90 === 0 && to100 > 0 && to100 <= spanDays * 1.5) {
    return Math.max(base, to100);
  }
  return base;
}

/**
 * The wear chart's axis: from just under the lowest reading to just over the
 * highest reading or forecast point. A forecast is cut off at 110% so it does
 * not squash the readings, but readings past that (NVMe "Percentage Used"
 * goes up to 255) always fit.
 */
export function wearAxis(readings: number[], forecastEnd = 0): { lo: number; hi: number; ticks: number[] } {
  const lo = Math.min(...readings);
  const hiRead = Math.max(...readings);
  const top = Math.max(hiRead, forecastEnd);
  const hi = Math.max(Math.min(Math.max(top + 2, lo + 4), 110), hiRead + 2, lo + 4);
  return intRange(Math.max(0, lo - 2), hi, 3);
}

/** Like niceRange, but whole numbers only: for percents and counts. */
export function intRange(lo: number, hi: number, count: number): { lo: number; hi: number; ticks: number[] } {
  const r = niceRange(lo, hi, count);
  if (r.ticks.every((t) => Number.isInteger(t))) {
    return r;
  }
  const step = Math.max(1, Math.ceil((hi - lo) / count));
  const nlo = Math.floor(lo / step) * step;
  const nhi = Math.max(Math.ceil(hi / step) * step, nlo + step);
  const ticks: number[] = [];
  for (let v = nlo; v <= nhi; v += step) {
    ticks.push(v);
  }
  return { lo: nlo, hi: nhi, ticks };
}
