import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { composite, contrast, parseColor, relativeLuminance } from "./contrast";

// Read as text: vitest stubs CSS imports (?raw included).
const css = readFileSync(new URL("../index.css", import.meta.url), "utf8");

/** The --dv-* tokens of a theme block in index.css. */
function tokens(selector: string): Record<string, string> {
  const start = css.indexOf(`${selector} {`);
  const body = css.slice(start, css.indexOf("}", start));
  const out: Record<string, string> = {};
  for (const m of body.matchAll(/--dv-([\w-]+):\s*([^;]+);/g)) {
    if (m[1] && m[2]) {
      out[m[1]] = m[2].trim();
    }
  }
  return out;
}

/** An opaque hex color: c over `under`. */
function flatten(c: string, under: string): string {
  const f = composite(parseColor(c), parseColor(under));
  return `#${[f.r, f.g, f.b].map((v) => Math.round(v).toString(16).padStart(2, "0")).join("")}`;
}

describe.each([
  ["light", ":root"],
  ["dark", ':root[data-theme="dark"]'],
])("%s theme tokens", (_, selector) => {
  const t = tokens(selector);
  const tok = (name: string) => {
    const v = t[name];
    if (!v) {
      throw new Error(`no --dv-${name}`);
    }
    return v;
  };
  const backgrounds = ["canvas", "surface", "raised"].map(tok);
  // A focused selection: the tree's selected row.
  const selected = flatten(tok("select-focus"), tok("surface"));

  it.each(["fg", "fg-muted", "fg-subtle", "grow", "shrink"])("--dv-%s text reaches 4.5:1", (name) => {
    for (const bg of [...backgrounds, selected]) {
      expect(contrast(tok(name), bg), `${name} on ${bg}`).toBeGreaterThanOrEqual(4.5);
    }
  });

  it.each(["safe", "rebuild", "review"])("the %s chip's text reaches 4.5:1", (name) => {
    for (const under of [tok("surface"), tok("canvas"), selected]) {
      expect(contrast(tok(name), tok(`${name}-bg`), under), `${name} over ${under}`).toBeGreaterThanOrEqual(4.5);
    }
  });

  // Text on a filled control: primary and destructive buttons, at rest and on hover.
  it.each([
    ["on-accent", "accent"],
    ["on-accent", "accent-hover"],
    ["on-danger", "danger"],
    ["on-danger", "danger-hover"],
  ])("--dv-%s text on --dv-%s reaches 4.5:1", (ink, fill) => {
    expect(contrast(tok(ink), tok(fill))).toBeGreaterThanOrEqual(4.5);
  });

  // Hover darkens a fill in both themes, so white text never loses contrast.
  it.each(["accent", "danger"])("--dv-%s-hover is darker than --dv-%s", (name) => {
    expect(relativeLuminance(parseColor(tok(`${name}-hover`)))).toBeLessThan(relativeLuminance(parseColor(tok(name))));
  });

  // The highlighted row of a menu or the command palette: select on raised.
  it.each(["fg", "fg-muted", "fg-subtle"])("--dv-%s reaches 4.5:1 on a highlighted menu row", (name) => {
    const highlighted = flatten(tok("select"), tok("raised"));
    expect(contrast(tok(name), highlighted)).toBeGreaterThanOrEqual(4.5);
  });

  it.each(["warn-text", "danger-text", "accent-text"])("--dv-%s text reaches 4.5:1", (name) => {
    for (const bg of [...backgrounds, selected]) {
      expect(contrast(tok(name), bg), `${name} on ${bg}`).toBeGreaterThanOrEqual(4.5);
    }
  });

  // Meaningful graphics (the "could not be read" icon, status dots) need 3:1.
  it.each(["warn", "danger", "accent"])("--dv-%s icons and fills reach 3:1", (name) => {
    for (const bg of [...backgrounds, selected]) {
      expect(contrast(tok(name), bg), `${name} on ${bg}`).toBeGreaterThanOrEqual(3);
    }
  });

  it("control borders reach 3:1", () => {
    for (const bg of [tok("surface"), tok("canvas")]) {
      expect(contrast(tok("control-border"), bg)).toBeGreaterThanOrEqual(3);
    }
  });
});
