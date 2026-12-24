import type { Advice, HealthData, HealthSample, HealthSummary } from "./api";
import { formatBytes } from "./format";

/**
 * Pure helpers for the drive health views (DriveHealth.tsx and the disk
 * map's health badge): the overall status of a drive, its figures as text,
 * and what its history says.
 */

/** NVMe critical warning bit 1: the temperature is outside the drive's limits (health.NVMeWarnTemperature). */
export const NVME_WARN_TEMPERATURE = 1 << 1;

/** A drive's overall status, as its badge shows it. */
export type HealthStatus = "good" | "warning" | "failing" | "unknown";

export const STATUS_LABEL: Record<HealthStatus, string> = {
  good: "Good",
  warning: "Warning",
  failing: "Failing",
  unknown: "Unknown",
};

/** How long the history must span before a wear rate is estimated (as the backend). */
export const MIN_WEAR_DAYS = 14;

/** Temperature limits without a limit from the drive, °C (as the backend's advice). */
const TEMP_SSD = 60;
const TEMP_HDD = 50;

/** Whether anything beyond the drive's identity was read (Health.HasData in Go). */
export function hasData(h: HealthData): boolean {
  return (
    h.temperature !== null ||
    h.powerOnHours !== null ||
    h.percentUsed !== null ||
    h.smartPassed !== null ||
    (h.attributes?.length ?? 0) > 0 ||
    h.dataWritten !== null
  );
}

/**
 * The overall status of a drive: failing when it says so itself (SMART
 * failed, an NVMe critical warning other than the temperature, spare
 * blocks below their threshold), a
 * warning when any advice warns, unknown when nothing could be read, else
 * good.
 */
export function healthStatus(h: HealthData, advice: readonly Advice[] | null): HealthStatus {
  if (h.smartPassed === false) {
    return "failing";
  }
  // The temperature bit is not a failing drive: the temperature advice warns about it.
  if (h.criticalWarning !== null && (h.criticalWarning & ~NVME_WARN_TEMPERATURE) !== 0) {
    return "failing";
  }
  const spare = h.availableSpare;
  const limit = h.availableSpareThreshold;
  if (spare !== null && limit !== null && limit > 0 && spare < limit) {
    return "failing";
  }
  if ((advice ?? []).some((a) => a.level === "warn")) {
    return "warning";
  }
  return hasData(h) ? "good" : "unknown";
}

/** Power-on time from hours: "17 h", "41 d", "3 y 41 d". */
export function formatPowerOn(hours: number): string {
  if (!Number.isFinite(hours) || hours < 0) {
    return "–";
  }
  const h = Math.floor(hours);
  if (h < 48) {
    return `${h} h`;
  }
  const days = Math.floor(h / 24);
  if (days < 365) {
    return `${days} d`;
  }
  const years = Math.floor(days / 365);
  const rest = days % 365;
  return rest > 0 ? `${years} y ${rest} d` : `${years} y`;
}

/** How hot a drive is against its limits. */
export type TempLevel = "ok" | "warn" | "critical";

/**
 * The temperature against the drive's own warning and critical limits, or
 * 60 °C for SSDs and 50 °C for hard disks without one (as the advice).
 */
export function tempLevel(t: number, warning: number | null, critical: number | null, hdd: boolean): TempLevel {
  if (critical !== null && critical > 0 && t >= critical) {
    return "critical";
  }
  const limit = warning !== null && warning > 0 ? warning : hdd ? TEMP_HDD : TEMP_SSD;
  return t >= limit ? "warn" : "ok";
}

/** A point of a derived series: a time (Unix seconds) and a value. */
export interface Point {
  t: number;
  v: number;
}

/** Intervals shorter than this are merged into the next one for write rates. */
const MIN_RATE_SPAN = 3 * 3600;

/**
 * The data written per day between samples, from the growth of the
 * "written" counter: one point per interval of at least three hours, at its
 * end. A counter that went backwards (a reset, another drive) starts over.
 */
export function writesPerDay(samples: readonly HealthSample[]): Point[] {
  const out: Point[] = [];
  let from: { t: number; w: number } | null = null;
  for (const s of samples) {
    const w = s.w;
    if (w === undefined || w === null) {
      continue;
    }
    if (!from || w < from.w) {
      from = { t: s.t, w };
      continue;
    }
    const span = s.t - from.t;
    if (span < MIN_RATE_SPAN) {
      continue;
    }
    out.push({ t: s.t, v: ((w - from.w) * 86400) / span });
    from = { t: s.t, w };
  }
  return out;
}

/** The samples' values of one field as points, leaving out those without one. */
export function seriesOf(samples: readonly HealthSample[], field: "u" | "c" | "w" | "h" | "p" | "r"): Point[] {
  const out: Point[] = [];
  for (const s of samples) {
    const v = s[field];
    if (v !== undefined && v !== null) {
      out.push({ t: s.t, v });
    }
  }
  return out;
}

/** "≈ 12.0 GB/day". */
export function formatWriteRate(bytesPerDay: number): string {
  return `≈ ${formatBytes(bytesPerDay)}/day`;
}

/** "≈ 1.5% per year". */
export function formatWearRate(percentPerYear: number): string {
  const digits = percentPerYear >= 10 ? 0 : 1;
  return `≈ ${percentPerYear.toFixed(digits)}% per year`;
}

/** A span of days, coarsely: "12 days", "8 months", "9 years". */
export function formatDays(d: number): string {
  if (d >= 730) {
    return `${Math.floor(d / 365)} years`;
  }
  if (d >= 60) {
    return `${Math.floor(d / 30)} months`;
  }
  return `${d} ${d === 1 ? "day" : "days"}`;
}

/**
 * What the history says about the drive's life, or null when there is
 * nothing to say (no wear figure). now is in Unix seconds.
 */
export function lifeText(summary: HealthSummary, percentUsed: number | null, now: number): string | null {
  if (summary.daysLeft === 0 || (percentUsed !== null && percentUsed >= 100)) {
    return "Rated endurance used up";
  }
  if (summary.daysLeft !== null && summary.daysLeft > 0) {
    if (summary.daysLeft >= 20 * 365) {
      return "More than 20 years left at the current rate";
    }
    return `≈ ${formatDays(summary.daysLeft)} left at the current rate`;
  }
  if (percentUsed === null) {
    return null;
  }
  const span = summary.samples > 0 && summary.since > 0 ? Math.floor((now - summary.since) / 86400) : 0;
  if (span < MIN_WEAR_DAYS) {
    return `Not enough history yet for an estimate: needs ${MIN_WEAR_DAYS} days${
      summary.samples > 0 ? `, has ${formatDays(Math.max(0, span))}` : ""
    }`;
  }
  return "No measurable wear yet: the drive counts whole percents";
}

/** Who gave the data, for the source line. */
export function sourceLabel(source: string): string {
  switch (source) {
    case "native":
      return "Read natively";
    case "smartctl":
      return "Read via smartctl";
    case "native+smartctl":
      return "Read natively and via smartctl";
    default:
      return "Only the identity could be read";
  }
}

/** Where the wear figure comes from, as a hint under the meter. */
export function wearSourceLabel(src: string): string {
  if (src === "nvme") {
    return "NVMe Percentage Used";
  }
  if (src === "windows-endurance") {
    return "reported by Windows";
  }
  if (src === "ata:device-statistics") {
    return "the drive's endurance indicator";
  }
  const m = /^ata:(\d+)$/.exec(src);
  if (m) {
    return `SMART attribute ${m[1] ?? ""}`;
  }
  return src;
}

/** "read just now", "read 5 min ago", "read 2 h ago". now and readAt in Unix seconds. */
export function formatReadAgo(readAt: number, now: number): string {
  if (readAt <= 0) {
    return "";
  }
  const s = Math.max(0, now - readAt);
  if (s < 60) {
    return "read just now";
  }
  const min = Math.floor(s / 60);
  if (min < 60) {
    return `read ${min} min ago`;
  }
  const h = Math.floor(min / 60);
  if (h < 48) {
    return `read ${h} h ago`;
  }
  return `read ${Math.floor(h / 24)} days ago`;
}

/** The protocol as shown on a chip, "" for unknown. */
export function protocolLabel(p: string): string {
  switch (p) {
    case "nvme":
      return "NVMe";
    case "ata":
      return "ATA";
    case "scsi":
      return "SCSI";
    default:
      return "";
  }
}
