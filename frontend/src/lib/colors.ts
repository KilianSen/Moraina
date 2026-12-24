import { oklch, oklchHue } from "./contrast";

/**
 * A categorical palette of hues that stay distinguishable next to each
 * other in the treemap and in the file-type chart (HSL hue angles).
 */
export const HUES = [212, 28, 152, 348, 268, 46, 188, 316, 96, 8, 236, 128];

export function hueAt(i: number): number {
  return HUES[i % HUES.length] ?? 210;
}

/** An sRGB color as a hex string, from HSL in degrees and percent. */
export function hslHex(h: number, s: number, l: number): string {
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

/**
 * The OKLCH hue of each HSL hue, so the palettes below keep the look of the
 * hue table while their lightness is perceptual: one L reads as one
 * lightness for yellow and blue alike, which keeps tile labels legible.
 */
const okHue = new Map<number, number>();
function toOkHue(hslHue: number): number {
  let h = okHue.get(hslHue);
  if (h === undefined) {
    h = oklchHue(hslHex(hslHue, 60, 55));
    okHue.set(hslHue, h);
  }
  return h;
}

/**
 * Lightness and chroma of the categorical swatches. Light tiles carry dark
 * labels, dark tiles light ones: both stay clear of the mid-tones where
 * neither black nor white text reaches 4.5:1.
 */
const CATEGORY = { light: { L: 0.78, C: 0.11 }, dark: { L: 0.48, C: 0.095 } };
/** The gray past the palette (the File types tab's "Other", other files in the treemap). */
const CATEGORY_GRAY = { light: 0.82, dark: 0.42 };

/** Swatch color for a ranked category (file types), gray past the palette. */
export function categoryColor(i: number, dark: boolean): string {
  if (i < 0 || i >= HUES.length) {
    return oklch(dark ? CATEGORY_GRAY.dark : CATEGORY_GRAY.light, 0, 0);
  }
  const p = dark ? CATEGORY.dark : CATEGORY.light;
  return oklch(p.L, p.C, toOkHue(hueAt(i)));
}

/** The kinds of tile the folder coloring draws. */
export type TileKind = "frame" | "file" | "dir" | "other";

/** Lightness by depth (1–6) and chroma of each kind, per theme. */
const FOLDER = {
  light: {
    frame: { L: (d: number) => 0.955 - d * 0.022, C: 0.035 },
    file: { L: (d: number) => 0.83 - d * 0.01, C: 0.1 },
    dir: { L: (d: number) => 0.83 - d * 0.01, C: 0.06 },
    other: { L: () => 0.9, C: 0.025 },
    shade: 0.025,
  },
  dark: {
    frame: { L: (d: number) => 0.19 + d * 0.012, C: 0.024 },
    file: { L: (d: number) => 0.4 + d * 0.01, C: 0.075 },
    dir: { L: (d: number) => 0.39 + d * 0.01, C: 0.045 },
    other: { L: () => 0.28, C: 0.018 },
    shade: 0.018,
  },
};

const folderCache = new Map<string, string>();

/**
 * A tile's fill in the folder coloring: its branch's hue (an HSL hue from
 * HUES; null for gray, outside every branch), by kind and depth. shade -1 / 1
 * are the ends of a leaf's top-to-bottom gradient (1 the lighter, at the top).
 */
export function folderFill(hue: number | null, kind: TileKind, depth: number, dark: boolean, shade = 0): string {
  const key = `${hue}|${kind}|${depth}|${dark ? 1 : 0}|${shade}`;
  let c = folderCache.get(key);
  if (!c) {
    const t = dark ? FOLDER.dark : FOLDER.light;
    const k = t[kind];
    const L = k.L(Math.min(Math.max(depth, 1), 6)) + shade * t.shade;
    c = hue === null ? oklch(L, 0, 0) : oklch(L, k.C, toOkHue(hue));
    folderCache.set(key, c);
  }
  return c;
}

/** Unexpanded folders in the type coloring: a neutral apart from "other files", drawn with a dashed edge. */
export function folderTypeFill(dark: boolean): string {
  return oklch(dark ? 0.29 : 0.93, 0, 0);
}
/** The dashed edge of folderTypeFill tiles (and their legend swatch). */
export const FOLDER_TYPE_EDGE = { light: "rgba(0,0,0,0.45)", dark: "rgba(255,255,255,0.5)" };
