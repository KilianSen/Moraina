import { useCallback, useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import { type Change, Disk, type Mode, type RecentScan, SnapshotsChanged, sizeOf } from "./api";
import { formatBytes } from "./format";
import { oklch } from "./contrast";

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

/**
 * The comparison colors: a diverging scale of vermilion-orange (grew) and
 * blue (shrank) around a neutral gray, OKLCH hues that stay apart for every
 * color vision (red and green collapse under deuteranopia and protanopia).
 */
export const GROW_HUE = 45;
export const SHRINK_HUE = 250;
/** Lightness and chroma from no change (t = 0) to the strongest (t = 1), per theme. */
const GROWTH_RAMP = {
  light: { L0: 0.87, L1: 0.72, C1: 0.16 },
  dark: { L0: 0.34, L1: 0.47, C1: 0.13 },
};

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

/** A tile's color by growth: gray when unchanged, orange as it grew, blue as it shrank. */
export function growthColor(change: Change | undefined, size: number, mode: Mode, dark: boolean): string {
  return intensityColor(growthIntensity(change, size, mode), dark);
}

const rampCache = new Map<string, string>();

/** The color for a growth intensity from -1 (shrank) to 1 (grew). */
export function intensityColor(g: number, dark: boolean): string {
  // A square root makes small changes visible without saturating large ones.
  const t = Math.sqrt(Math.abs(g));
  const r = dark ? GROWTH_RAMP.dark : GROWTH_RAMP.light;
  if (t < 0.02) {
    return oklch(r.L0, 0.005, 250);
  }
  // Rounded so a map's ~12k tiles share a few hundred colors (and label inks).
  const q = Math.round(t * 50) / 50;
  const key = `${dark ? "d" : "l"}${g > 0 ? q : -q}`;
  let c = rampCache.get(key);
  if (!c) {
    c = oklch(r.L0 + (r.L1 - r.L0) * q, 0.03 + (r.C1 - 0.03) * q, g > 0 ? GROW_HUE : SHRINK_HUE);
    rampCache.set(key, c);
  }
  return c;
}
