import { useCallback, useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import { type Change, Disk, type Mode, type RecentScan, SnapshotsChanged, sizeOf } from "./api";
import { formatBytes } from "./format";

/** The extension of saved scans. */
export const SNAPSHOT_EXT = ".diskvis";

/** Whether a path names a saved scan (or a diskvis-cli JSON report). */
export const isSnapshotPath = (p: string) => /\.(diskvis|json)$/i.test(p);

/** A size change: "+1.20 GB", "−300 MB", "±0". */
export function formatDelta(n: number): string {
  if (n === 0) {
    return "±0";
  }
  return `${n > 0 ? "+" : "−"}${formatBytes(Math.abs(n))}`;
}

/** A file-count change: "+12", "−3". */
export function formatCountDelta(n: number): string {
  const f = new Intl.NumberFormat().format(Math.abs(n));
  return n > 0 ? `+${f}` : n < 0 ? `−${f}` : "±0";
}

const takenFormat = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
});

/** When a saved scan was made (unix milliseconds). */
export function formatTaken(ms: number): string {
  return ms > 0 ? takenFormat.format(new Date(ms)) : "an unknown date";
}

/** The saved scans for the welcome screen and the Drives menu, kept current. */
export function useRecentScans(limit: number): [RecentScan[], () => void] {
  const [scans, setScans] = useState<RecentScan[]>([]);
  const refresh = useCallback(() => {
    Disk.RecentScans(limit)
      .then((r) => {
        setScans(r ?? []);
      })
      .catch(console.error);
  }, [limit]);
  useEffect(() => {
    refresh();
    return Events.On(SnapshotsChanged, refresh);
  }, [refresh]);
  return [scans, refresh];
}

/** The last part of a path, for short labels. */
export function baseName(path: string): string {
  const trimmed = path.replace(/[\\/]+$/, "");
  const i = Math.max(trimmed.lastIndexOf("/"), trimmed.lastIndexOf("\\"));
  return i >= 0 && i < trimmed.length - 1 ? trimmed.slice(i + 1) : path;
}

const GROW_HUE = 4;
const SHRINK_HUE = 145;

/**
 * How strongly a tile changed, from 0 to 1: growth relative to its size now,
 * shrinking relative to its size before. New items count fully.
 */
export function growthIntensity(change: Change | undefined, size: number, mode: Mode): number {
  if (!change) {
    return 0;
  }
  if (change.new) {
    return 1;
  }
  const delta = sizeOf(change, mode);
  if (delta > 0) {
    return Math.min(1, delta / Math.max(size, 1));
  }
  if (delta < 0) {
    return -Math.min(1, -delta / Math.max(size - delta, 1));
  }
  return 0;
}

/** A tile's color by growth: gray when unchanged, red as it grew, green as it shrank. */
export function growthColor(change: Change | undefined, size: number, mode: Mode, dark: boolean): string {
  return intensityColor(growthIntensity(change, size, mode), dark);
}

/** The color for a growth intensity from -1 (shrank) to 1 (grew). */
export function intensityColor(g: number, dark: boolean): string {
  // A square root makes small changes visible without saturating large ones.
  const t = Math.sqrt(Math.abs(g));
  if (t < 0.02) {
    return dark ? "hsl(220 4% 30%)" : "hsl(220 4% 82%)";
  }
  const hue = g > 0 ? GROW_HUE : SHRINK_HUE;
  return dark ? `hsl(${hue} ${25 + 45 * t}% ${30 + 10 * t}%)` : `hsl(${hue} ${30 + 50 * t}% ${82 - 30 * t}%)`;
}
