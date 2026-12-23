import { useEffect, useState } from "react";
import { Disk } from "./api";
import { HUES } from "./colors";

/** What the treemap's colors show (settings: treemap.coloring). */
export type Coloring = "folder" | "type" | "age";

export const COLORINGS: { id: Coloring; label: string }[] = [
  { id: "folder", label: "Folder" },
  { id: "type", label: "Type" },
  { id: "age", label: "Age" },
];

/** An sRGB color as a hex string, from HSL in degrees and percent. */
function hslHex(h: number, s: number, l: number): string {
  const sat = s / 100;
  const light = l / 100;
  const a = sat * Math.min(light, 1 - light);
  const f = (n: number) => {
    const k = (n + h / 30) % 12;
    const v = light - a * Math.max(-1, Math.min(k - 3, 9 - k, 1));
    return Math.round(v * 255)
      .toString(16)
      .padStart(2, "0");
  };
  return `#${f(0)}${f(8)}${f(4)}`;
}

/** Relative luminance (WCAG) of a hex color. */
function luminance(hex: string): number {
  const c = [1, 3, 5].map((i) => {
    const v = parseInt(hex.slice(i, i + 2), 16) / 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * (c[0] ?? 0) + 0.7152 * (c[1] ?? 0) + 0.0722 * (c[2] ?? 0);
}

/** Label inks for text on a tile of the given fill: whichever of black and white contrasts more. */
export function inkOn(hex: string): { text: string; muted: string } {
  const l = luminance(hex);
  const onBlack = (l + 0.05) / 0.05;
  const onWhite = 1.05 / (l + 0.05);
  return onBlack >= onWhite
    ? { text: "rgba(0,0,0,0.88)", muted: "rgba(0,0,0,0.66)" }
    : { text: "rgba(255,255,255,0.96)", muted: "rgba(255,255,255,0.74)" };
}

// ---- By file type ---------------------------------------------------------

/**
 * The search's type: groups (internal/scan typeGroups), in the order they
 * take the categorical hues. The extensions come from the backend.
 */
export const TYPE_GROUPS: { id: string; label: string }[] = [
  { id: "video", label: "Video" },
  { id: "image", label: "Images" },
  { id: "audio", label: "Audio" },
  { id: "archive", label: "Archives" },
  { id: "disk-image", label: "Disk images" },
  { id: "document", label: "Documents" },
  { id: "code", label: "Code" },
  { id: "installer", label: "Installers" },
];

/** A file's type group: an index into TYPE_GROUPS, or OTHER_TYPE. */
export const OTHER_TYPE = -1;

/**
 * The color of a type group: the File types tab's swatch colors
 * (categoryColor) by group, so the same hue table, saturation and
 * lightness; gray for other files.
 */
export function typeColor(group: number, dark: boolean): string {
  const hue = group >= 0 ? HUES[group] : undefined;
  if (hue === undefined) {
    return dark ? hslHex(240, 4, 46) : hslHex(240, 5, 65);
  }
  return hslHex(hue, dark ? 55 : 60, dark ? 52 : 55);
}

let groupsPromise: Promise<Map<string, number>> | null = null;

function loadTypeGroups(): Promise<Map<string, number>> {
  groupsPromise ??= Disk.TypeGroups().then(
    (groups) => {
      const byExt = new Map<string, number>();
      TYPE_GROUPS.forEach((g, i) => {
        for (const ext of groups?.[g.id] ?? []) {
          byExt.set(ext, i);
        }
      });
      return byExt;
    },
    () => {
      groupsPromise = null; // try again next time
      return new Map<string, number>();
    },
  );
  return groupsPromise;
}

/** The extension → type group map, once loaded from the backend (null before). */
export function useTypeGroups(enabled: boolean): Map<string, number> | null {
  const [groups, setGroups] = useState<Map<string, number> | null>(null);
  useEffect(() => {
    if (!enabled || groups) {
      return;
    }
    let live = true;
    void loadTypeGroups().then((g) => {
      if (live) {
        setGroups(g);
      }
    });
    return () => {
      live = false;
    };
  }, [enabled, groups]);
  return groups;
}

/** The extension of a file name, lowercase and without the dot, as the backend's extOf finds it; "" for none. */
export function extOf(name: string): string {
  const i = name.lastIndexOf(".");
  if (i <= 0 || i === name.length - 1 || name.length - i > 16) {
    return "";
  }
  return name.slice(i + 1).toLowerCase();
}

export function typeOf(name: string, groups: Map<string, number> | null): number {
  return groups?.get(extOf(name)) ?? OTHER_TYPE;
}

// ---- By age ---------------------------------------------------------------

/** The age buckets, newest first, as internal/scan ageBuckets makes them (the unknown one last). */
export const AGE_BUCKETS: { key: string; short: string; months: number }[] = [
  { key: "1mo", short: "< 1 mo", months: 1 },
  { key: "6mo", short: "1–6 mo", months: 6 },
  { key: "1y", short: "6–12 mo", months: 12 },
  { key: "2y", short: "1–2 y", months: 24 },
  { key: "5y", short: "2–5 y", months: 60 },
  { key: "old", short: "> 5 y", months: Infinity },
];
export const UNKNOWN_AGE = AGE_BUCKETS.length;

/**
 * One blue ramp from new to old, checked with the dataviz validator
 * (monotone lightness, visible steps, single hue: readable with any color
 * vision). On light, old is dark; on dark, old is bright: the further from
 * the background, the older.
 */
const AGE_LIGHT = ["#84b9f3", "#519ced", "#257de0", "#1b64be", "#0f4a96", "#0b3266"];
const AGE_DARK = ["#0f4a96", "#1b64be", "#257de0", "#519ced", "#84b9f3", "#b6d5f8"];

export function ageColor(bucket: number, dark: boolean): string {
  const c = (dark ? AGE_DARK : AGE_LIGHT)[bucket];
  return c ?? (dark ? "#4a4a4a" : "#c8c8c8");
}

/** The bucket boundaries for now (unix seconds), newest first: a time >= bounds[i] is in bucket i. */
export function ageBounds(nowMs: number): number[] {
  return AGE_BUCKETS.slice(0, -1).map((b) => {
    const d = new Date(nowMs);
    d.setMonth(d.getMonth() - b.months);
    return Math.floor(d.getTime() / 1000);
  });
}

/** The bucket of a modification time (unix seconds); UNKNOWN_AGE for none. */
export function ageBucket(mtime: number | undefined, bounds: number[]): number {
  if (!mtime || mtime <= 0) {
    return UNKNOWN_AGE;
  }
  const i = bounds.findIndex((b) => mtime >= b);
  return i < 0 ? AGE_BUCKETS.length - 1 : i;
}
