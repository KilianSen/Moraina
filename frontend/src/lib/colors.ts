/**
 * A categorical palette of hues that stay distinguishable next to each
 * other in the treemap and in the file-type chart.
 */
export const HUES = [212, 28, 152, 348, 268, 46, 188, 316, 96, 8, 236, 128];

export function hueAt(i: number): number {
  return HUES[i % HUES.length] ?? 210;
}

/** Swatch color for a ranked category (file types), gray past the palette. */
export function categoryColor(i: number, dark: boolean): string {
  if (i >= HUES.length) {
    return dark ? "hsl(240 4% 46%)" : "hsl(240 5% 65%)";
  }
  return `hsl(${hueAt(i)} ${dark ? 55 : 60}% ${dark ? 52 : 55}%)`;
}
