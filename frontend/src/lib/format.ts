/** How byte counts are shown: powers of 1024 (KiB) or of 1000 (kB). */
export type Units = "binary" | "decimal";

const UNITS: Record<Units, { base: number; names: readonly string[] }> = {
  binary: { base: 1024, names: ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"] },
  decimal: { base: 1000, names: ["B", "kB", "MB", "GB", "TB", "PB", "EB"] },
};

let currentUnits: Units = "binary";

/** The units formatBytes uses by default. */
export const getUnits = (): Units => currentUnits;

/** Sets the units formatBytes uses by default (from the settings). */
export function setUnits(units: Units) {
  currentUnits = units;
}

/** Digits after the point for a value shown with three significant figures. */
const decimals = (v: number) => (v >= 100 ? 0 : v >= 10 ? 1 : 2);

/** Formats a byte count with three significant figures, in the units set by setUnits. */
export function formatBytes(n: number, units: Units = currentUnits): string {
  if (!Number.isFinite(n)) {
    return "–";
  }
  if (n < 0) {
    return `-${formatBytes(-n, units)}`;
  }
  const { base, names } = UNITS[units];
  if (n < base) {
    return `${Math.round(n)} B`;
  }
  let v = n;
  let i = 0;
  while (v >= base && i < names.length - 1) {
    v /= base;
    i++;
  }
  // Rounding can carry into the next digit (99.996 → "100.00") or the next
  // unit (1023.9 KiB → "1024 KiB"): choose the digits from the rounded value.
  let rounded = Number(v.toFixed(decimals(v)));
  if (rounded >= base && i < names.length - 1) {
    v /= base;
    i++;
    rounded = Number(v.toFixed(decimals(v)));
  }
  return `${v.toFixed(decimals(rounded))} ${names[i] ?? ""}`;
}

const countFormat = new Intl.NumberFormat();
export const formatCount = (n: number) => countFormat.format(n);

const dateFormat = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
export function formatDate(unix: number): string {
  return unix > 0 ? dateFormat.format(new Date(unix * 1000)) : "";
}

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) {
    return "";
  }
  if (ms < 1000) {
    return `${Math.round(ms)} ms`;
  }
  // Below a minute, unless the one decimal would round up to "60.0 s".
  if (ms < 59_950) {
    return `${(ms / 1000).toFixed(1)} s`;
  }
  const total = Math.round(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  return h > 0 ? `${h} h ${m} min` : `${m} min ${s} s`;
}

export function formatPercent(part: number, whole: number): string {
  if (!(whole > 0) || !Number.isFinite(part)) {
    return "";
  }
  const p = (part / whole) * 100;
  // Never round up to 100%: that would claim one item is everything.
  if (p >= 99.95) {
    return "100%";
  }
  if (p >= 99.5) {
    return `${p.toFixed(1)}%`;
  }
  if (p >= 9.95) {
    return `${p.toFixed(0)}%`;
  }
  if (p >= 0.1) {
    return `${p.toFixed(1)}%`;
  }
  return p > 0 ? "<0.1%" : "0%";
}

/** Shortens a long path by cutting out its middle. */
export function middleEllipsis(s: string, max: number): string {
  if (s.length <= max) {
    return s;
  }
  const keep = max - 1;
  const head = Math.ceil(keep * 0.4);
  return `${s.slice(0, head)}…${s.slice(s.length - (keep - head))}`;
}

/** How long ago a unix time was, coarsely: "3 days", "5 months", "2 years". */
export function formatAge(unix: number, now = Date.now()): string {
  const days = Math.floor((now / 1000 - unix) / 86_400);
  const plural = (n: number, unit: string) => `${n} ${unit}${n === 1 ? "" : "s"}`;
  if (days < 1) {
    return "today";
  }
  if (days < 60) {
    return plural(days, "day");
  }
  if (days < 730) {
    return plural(Math.floor(days / 30.44), "month");
  }
  return plural(Math.floor(days / 365.25), "year");
}

/** formatAge as a phrase: "today", "3 days ago". */
export function formatAgo(unix: number, now = Date.now()): string {
  const age = formatAge(unix, now);
  return age === "today" ? age : `${age} ago`;
}
