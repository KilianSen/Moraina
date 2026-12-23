import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { composite, contrast, parseColor } from "./contrast";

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

  it("control borders reach 3:1", () => {
    for (const bg of [tok("surface"), tok("canvas")]) {
      expect(contrast(tok("control-border"), bg)).toBeGreaterThanOrEqual(3);
    }
  });
});
