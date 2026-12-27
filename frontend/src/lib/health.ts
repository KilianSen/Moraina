import { type DriveVerdict, type HealthSample, type HealthSummary, VerdictLevel } from "./api";
import { formatBytes } from "./format";

/**
 * Pure helpers for the drive health views (DriveHealth.tsx and the disk
 * map's health badge): the verdict's labels, a drive's figures as text,
 * and what its history says.
 */

/** A drive's verdict, computed by the backend (health.Judge). */
export type VerdictKey = "good" | "watch" | "replace" | "unknown";

export const VERDICT_LABEL: Record<VerdictKey, string> = {
  good: "Good",
  watch: "Watch",
  replace: "Replace soon",
  unknown: "Unknown",
};

/** The verdict's level as a key, unknown for anything else. */
export function verdictKey(level: string | undefined): VerdictKey {
  return level === "good" || level === "watch" || level === "replace" ? level : "unknown";
}

/** How long the history must span before a wear rate is estimated (as the backend). */
export const MIN_WEAR_DAYS = 14;

/** Temperature limits without a limit from the drive, °C (as the backend's advice). */
const TEMP_SSD = 60;
const TEMP_HDD = 50;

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

/** How serious each verdict is, the most serious first. */
const VERDICT_RANK: Record<VerdictKey, number> = { replace: 0, watch: 1, good: 2, unknown: 3 };

/**
 * A volume path compared across lists: "C:\\" and "c:" are one, "/home/"
 * and "/home" too (only drive letters ignore case).
 */
export function volumeKey(path: string): string {
  const p = path.replace(/[\\/]+$/, "") || path;
  return /^[a-z]:/i.test(p) ? p.toLowerCase() : p;
}

/** What the drive lists show of a volume's health: the worst verdict of the drives it lies on. */
export interface VolumeHealth {
  level: VerdictKey;
  /** The drives the volume lies on (several for Storage Spaces, RAID, md), the worst first. */
  drives: DriveVerdict[];
}

/**
 * The health of the volume from the verdicts known (HealthService.KnownHealth),
 * null when none of its drives has a known verdict: nothing is shown then.
 */
export function volumeHealth(path: string, known: readonly DriveVerdict[]): VolumeHealth | null {
  const key = volumeKey(path);
  const drives = known
    .filter((d) => (d.volumes ?? []).some((v) => volumeKey(v) === key))
    .sort((a, b) => VERDICT_RANK[verdictKey(a.verdict.level)] - VERDICT_RANK[verdictKey(b.verdict.level)]);
  const worst = drives[0];
  if (!worst) {
    return null;
  }
  const level = verdictKey(worst.verdict.level);
  return level === "unknown" ? null : { level, drives };
}

/** The finding behind a verdict worth naming: its most serious reason that is not only a note. */
export function verdictReason(d: DriveVerdict): string {
  return (d.verdict.reasons ?? []).find((r) => r.level !== VerdictLevel.ReasonInfo)?.text ?? "";
}

/** "last known, read 3 days ago, the disk was asleep" for a verdict of an earlier reading; "" otherwise. */
function staleText(d: DriveVerdict, now: number): string {
  const at = d.verdict.staleAt;
  if (!at) {
    return "";
  }
  return `last known, ${formatReadAgo(at, now)}${d.asleep ? ", the disk was asleep" : ""}`;
}

/**
 * A volume's health in words, for a tooltip and an accessible name:
 * "Health: Replace soon — 4 sectors waiting to be remapped", with the
 * drives it lies on when there are several.
 */
export function volumeHealthText(h: VolumeHealth, now: number): string {
  const [worst] = h.drives;
  if (!worst) {
    return "";
  }
  const reason = h.level === "good" ? "" : verdictReason(worst);
  const stale = staleText(worst, now);
  let text = `Health: ${VERDICT_LABEL[h.level]}${reason ? ` — ${reason}` : ""}${stale ? ` (${stale})` : ""}`;
  if (h.drives.length > 1) {
    const members = h.drives.map((d) => `${d.name}: ${VERDICT_LABEL[verdictKey(d.verdict.level)]}`).join("; ");
    text += `. On ${h.drives.length} drives: ${members}`;
  }
  return text;
}

/** The drive Drive health opens at for a volume: its worst drive. */
export function volumeHealthId(h: VolumeHealth): string {
  const [worst] = h.drives;
  return worst ? worst.id || worst.device : "";
}

/**
 * The volumes listed whose health asks for attention (watch or replace
 * soon), the most serious first; with the level of the most serious, for
 * the Drives button's badge. Unavailable volumes are left out, as the
 * menu's marks leave them out.
 */
export function healthAlerts<V extends { path: string; available?: boolean }>(
  vols: readonly V[],
  known: readonly DriveVerdict[],
): { level: "watch" | "replace"; volumes: { volume: V; health: VolumeHealth }[] } | null {
  const out = vols
    .filter((volume) => volume.available !== false)
    .map((volume) => ({ volume, health: volumeHealth(volume.path, known) }))
    .filter(
      (x): x is { volume: V; health: VolumeHealth } => x.health?.level === "watch" || x.health?.level === "replace",
    )
    .sort((a, b) => VERDICT_RANK[a.health.level] - VERDICT_RANK[b.health.level]);
  const first = out[0];
  if (!first) {
    return null;
  }
  return { level: first.health.level === "replace" ? "replace" : "watch", volumes: out };
}
