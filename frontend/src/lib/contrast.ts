/**
 * Color math for legible data colors: WCAG contrast of (translucent) inks on
 * fills, and OKLCH, whose lightness follows perceived lightness, so a palette
 * of one L reads as one lightness whatever the hue (HSL's does not: yellow at
 * 55% is far lighter than blue at 55%).
 */

/** An sRGB color, channels 0–255, alpha 0–1. */
export interface RGBA {
  r: number;
  g: number;
  b: number;
  a: number;
}

/** Parses #rgb, #rrggbb, rgb(…) and rgba(…) (comma or space separated, "/ a" alpha). */
export function parseColor(css: string): RGBA {
  const s = css.trim();
  if (s.startsWith("#")) {
    const hex =
      s.length === 4
        ? s
            .slice(1)
            .split("")
            .map((c) => c + c)
            .join("")
        : s.slice(1, 7);
    return {
      r: parseInt(hex.slice(0, 2), 16),
      g: parseInt(hex.slice(2, 4), 16),
      b: parseInt(hex.slice(4, 6), 16),
      a: 1,
    };
  }
  const m = /^rgba?\(([^)]*)\)$/i.exec(s);
  if (!m?.[1]) {
    throw new Error(`unsupported color: ${css}`);
  }
  const parts = m[1]
    .split(/[\s,/]+/)
    .filter(Boolean)
    .map(Number);
  const [r = 0, g = 0, b = 0, a = 1] = parts;
  return { r, g, b, a };
}

/** A translucent color over an opaque one. */
export function composite(fg: RGBA, bg: RGBA): RGBA {
  const mix = (f: number, b: number) => f * fg.a + b * (1 - fg.a);
  return { r: mix(fg.r, bg.r), g: mix(fg.g, bg.g), b: mix(fg.b, bg.b), a: 1 };
}

const toLinear = (v: number) => {
  const c = v / 255;
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
};

/** WCAG relative luminance of an opaque color. */
export function relativeLuminance(c: RGBA): number {
  return 0.2126 * toLinear(c.r) + 0.7152 * toLinear(c.g) + 0.0722 * toLinear(c.b);
}

/**
 * The WCAG contrast ratio of text in color `ink` on `bg`. A translucent ink
 * is composited onto the background first; a translucent background onto
 * `under` (the surface the background itself lies on).
 */
export function contrast(ink: string, bg: string, under = "#ffffff"): number {
  const back = composite(parseColor(bg), parseColor(under));
  const fore = composite(parseColor(ink), back);
  const a = relativeLuminance(fore);
  const b = relativeLuminance(back);
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

// ---- OKLCH ------------------------------------------------------------------

/** Linear sRGB (0–1, maybe out of gamut) from OKLab. */
function oklabToLinear(L: number, a: number, b: number): [number, number, number] {
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
}

const toGamma = (v: number) => (v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055);

const hex2 = (v: number) =>
  Math.round(Math.min(1, Math.max(0, v)) * 255)
    .toString(16)
    .padStart(2, "0");

/**
 * An sRGB hex color from OKLCH (lightness 0–1, chroma, hue in degrees).
 * Out of gamut, the chroma is lowered until it fits: lightness and hue stay.
 */
export function oklch(L: number, C: number, h: number): string {
  const rad = (h * Math.PI) / 180;
  const fits = (c: number) => {
    const rgb = oklabToLinear(L, c * Math.cos(rad), c * Math.sin(rad));
    return rgb.every((v) => v >= -1e-4 && v <= 1 + 1e-4);
  };
  let c = C;
  if (!fits(c)) {
    let lo = 0;
    let hi = C;
    for (let i = 0; i < 20; i++) {
      const mid = (lo + hi) / 2;
      if (fits(mid)) {
        lo = mid;
      } else {
        hi = mid;
      }
    }
    c = lo;
  }
  const [r, g, b] = oklabToLinear(L, c * Math.cos(rad), c * Math.sin(rad));
  return `#${hex2(toGamma(r))}${hex2(toGamma(g))}${hex2(toGamma(b))}`;
}

/** The OKLCH hue (degrees) of an sRGB hex color. */
export function oklchHue(hex: string): number {
  const c = parseColor(hex);
  const lr = toLinear(c.r);
  const lg = toLinear(c.g);
  const lb = toLinear(c.b);
  const l = Math.cbrt(0.4122214708 * lr + 0.5363325363 * lg + 0.0514459929 * lb);
  const m = Math.cbrt(0.2119034982 * lr + 0.6806995451 * lg + 0.1073969566 * lb);
  const s = Math.cbrt(0.0883024619 * lr + 0.2817188376 * lg + 0.6299787005 * lb);
  const a = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s;
  const b = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s;
  const h = (Math.atan2(b, a) * 180) / Math.PI;
  return h < 0 ? h + 360 : h;
}
