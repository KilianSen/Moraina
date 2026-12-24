import { useEffect, useState } from "react";
import { Disk } from "./api";
import { categoryColor } from "./colors";
import { contrast, oklch } from "./contrast";

/** What the treemap's colors show (settings: treemap.coloring). */
export type Coloring = "folder" | "type" | "age";

export const COLORINGS: { id: Coloring; label: string }[] = [
  { id: "folder", label: "Folder" },
  { id: "type", label: "Type" },
  { id: "age", label: "Age" },
];

/** Label inks on a light tile and on a dark one. Muted is the size line: at least 4.5:1 too. */
export const INKS = {
  onLight: { text: "rgba(0,0,0,0.88)", muted: "rgba(0,0,0,0.74)" },
  onDark: { text: "rgba(255,255,255,0.96)", muted: "rgba(255,255,255,0.80)" },
};

/** Label inks for text on a tile of the given fill (hex): whichever of dark and light contrasts more. */
export function inkOn(hex: string): { text: string; muted: string } {
  return contrast(INKS.onLight.muted, hex) >= contrast(INKS.onDark.muted, hex) ? INKS.onLight : INKS.onDark;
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
 * (categoryColor) by group, so the same hue table and lightness; gray for
 * other files.
 */
export function typeColor(group: number, dark: boolean): string {
  return categoryColor(group >= 0 && group < TYPE_GROUPS.length ? group : -1, dark);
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
 * One blue ramp from new to old (OKLCH lightness steps, single hue: readable
 * with any color vision). On light, old is dark; on dark, old is bright: the
 * further from the background, the older. The ramp skips the mid-tones
 * between its third and fourth step, where neither dark nor light labels
 * reach 4.5:1 on a tile.
 */
const AGE_L = [0.92, 0.82, 0.71, 0.46, 0.38, 0.3];
const AGE_HUE = 255;
const AGE_LIGHT = AGE_L.map((L) => oklch(L, 0.12, AGE_HUE));
const AGE_DARK = [...AGE_LIGHT].reverse();
const AGE_UNKNOWN = { light: oklch(0.84, 0, 0), dark: oklch(0.38, 0, 0) };

export function ageColor(bucket: number, dark: boolean): string {
  const c = (dark ? AGE_DARK : AGE_LIGHT)[bucket];
  return c ?? (dark ? AGE_UNKNOWN.dark : AGE_UNKNOWN.light);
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
