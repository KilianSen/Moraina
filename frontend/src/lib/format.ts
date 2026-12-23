const UNITS = ["B", "KB", "MB", "GB", "TB", "PB", "EB"];

/** Formats a byte count with binary units, the way Windows Explorer does. */
export function formatBytes(n: number): string {
  if (n < 1024) {
    return `${n} B`;
  }
  let v = n;
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v >= 100 ? 0 : v >= 10 ? 1 : 2)} ${UNITS[i]}`;
}

const countFormat = new Intl.NumberFormat();
export const formatCount = (n: number) => countFormat.format(n);

const dateFormat = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
export function formatDate(unix: number): string {
  return unix > 0 ? dateFormat.format(new Date(unix * 1000)) : "";
}

export function formatDuration(ms: number): string {
  if (ms < 1000) {
    return `${ms} ms`;
  }
  if (ms < 60_000) {
    return `${(ms / 1000).toFixed(1)} s`;
  }
  const m = Math.floor(ms / 60_000);
  const s = Math.round((ms % 60_000) / 1000);
  return `${m} min ${s} s`;
}

export function formatPercent(part: number, whole: number): string {
  if (whole <= 0) {
    return "";
  }
  const p = (part / whole) * 100;
  if (p >= 99.95) {
    return "100%";
  }
  if (p >= 10) {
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
