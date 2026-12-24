import { getUnits } from "./format";

/** Axis helpers for the time charts (free space history, drive health). */

/**
 * The longest stretch between two samples drawn as a line: four times the
 * usual spacing, at least `min` seconds (two hours). Longer ones are gaps.
 */
export function gapLimit(samples: readonly { t: number }[], min = 2 * 3600) {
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
  return Math.max(4 * median, min);
}

/**
 * Round numbers for a byte axis between lo and hi: about `count` of them,
 * round in the unit they are shown in (GiB or GB, …).
 */
export function niceTicks(lo: number, hi: number, count: number) {
  const base = getUnits() === "decimal" ? 1000 : 1024;
  let unit = 1;
  while (hi / unit >= base) {
    unit *= base;
  }
  const r = niceRange(lo / unit, hi / unit, count);
  return { lo: r.lo * unit, hi: r.hi * unit, ticks: r.ticks.map((t) => t * unit) };
}

/** Round numbers between lo and hi: about `count` of them, steps of 1, 2, 2.5 or 5 times a power of ten. */
export function niceRange(lo: number, hi: number, count: number) {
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
