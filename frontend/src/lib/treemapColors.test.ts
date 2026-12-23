import { describe, expect, it } from "vitest";
import { HUES, folderFill, folderTypeFill, type TileKind } from "./colors";
import { contrast } from "./contrast";
import { intensityColor } from "./snapshots";
import {
  AGE_BUCKETS,
  OTHER_TYPE,
  TYPE_GROUPS,
  UNKNOWN_AGE,
  ageBounds,
  ageBucket,
  ageColor,
  extOf,
  inkOn,
  typeColor,
} from "./treemapColors";

describe("ageBucket", () => {
  const now = new Date(2026, 5, 15, 12).getTime();
  const bounds = ageBounds(now);
  const ago = (y: number, m: number, d: number) => {
    const t = new Date(now);
    t.setFullYear(t.getFullYear() - y, t.getMonth() - m, t.getDate() - d);
    return Math.floor(t.getTime() / 1000);
  };
  it.each([
    [ago(0, 0, 1), 0],
    [now / 1000 + 3600, 0], // in the future
    [ago(0, 1, 0), 0], // exactly a month: age<1mo, as the backend counts it
    [ago(0, 1, 1), 1],
    [ago(0, 9, 0), 2],
    [ago(1, 6, 0), 3],
    [ago(3, 0, 0), 4],
    [ago(10, 0, 0), 5],
    [0, UNKNOWN_AGE],
  ])("%i is in bucket %i", (mtime, want) => {
    expect(ageBucket(mtime, bounds)).toBe(want);
  });
});

describe("extOf", () => {
  it.each([
    ["Movie.MKV", "mkv"],
    [".bashrc", ""],
    ["name.", ""],
    ["noext", ""],
    ["report.final-version-2-long", ""],
    ["a.tar.gz", "gz"],
  ])("%s → %s", (name, want) => {
    expect(extOf(name)).toBe(want);
  });
});

describe("colors", () => {
  it("picks the more legible ink", () => {
    expect(inkOn("#ffffff").text).toMatch(/^rgba\(0,0,0/);
    expect(inkOn("#0b3266").text).toMatch(/^rgba\(255,255,255/);
  });
  it("has a color per age bucket, gray when unknown", () => {
    const light = [0, 1, 2, 3, 4, 5].map((i) => ageColor(i, false));
    expect(new Set(light).size).toBe(6);
    expect(light).not.toContain(ageColor(UNKNOWN_AGE, false));
  });
  it("gives other files a gray apart from the groups", () => {
    const groups = TYPE_GROUPS.map((_, i) => typeColor(i, false));
    expect(new Set(groups).size).toBe(TYPE_GROUPS.length);
    expect(groups).not.toContain(typeColor(OTHER_TYPE, false));
    expect(typeColor(OTHER_TYPE, true)).not.toBe(folderTypeFill(true));
  });
  it("colors growth and shrinking with different hues", () => {
    expect(intensityColor(1, false)).not.toBe(intensityColor(-1, false));
    expect(intensityColor(0, false)).toBe(intensityColor(0.0001, false));
  });
});

/**
 * Every fill a treemap label can sit on, by theme, with the fill its ink is
 * chosen for (a gradient tile's ink is its middle color's, as Treemap.tsx draws it).
 */
function tileFills(dark: boolean): { name: string; fill: string; inkFor: string }[] {
  const fills: { name: string; fill: string; inkFor: string }[] = [];
  const add = (name: string, fill: string, inkFor = fill) => fills.push({ name, fill, inkFor });
  TYPE_GROUPS.forEach((g, i) => {
    add(`type ${g.id}`, typeColor(i, dark));
  });
  add("other files", typeColor(OTHER_TYPE, dark));
  add("folders by type", folderTypeFill(dark));
  AGE_BUCKETS.forEach((b, i) => {
    add(`age ${b.key}`, ageColor(i, dark));
  });
  add("age unknown", ageColor(UNKNOWN_AGE, dark));
  for (let g = -1; g <= 1.0001; g += 0.01) {
    add(`growth ${g.toFixed(2)}`, intensityColor(g, dark));
  }
  const kinds: TileKind[] = ["frame", "file", "dir", "other"];
  for (const hue of [...HUES, null]) {
    for (const kind of kinds) {
      for (let depth = 1; depth <= 6; depth++) {
        const mid = folderFill(hue, kind, depth, dark);
        for (const shade of [-1, 0, 1]) {
          add(`folder ${hue} ${kind} d${depth} s${shade}`, folderFill(hue, kind, depth, dark, shade), mid);
        }
      }
    }
  }
  return fills;
}

describe("treemap label contrast", () => {
  it.each([
    ["light", false],
    ["dark", true],
  ])("every tile's labels reach 4.5:1 (%s)", (_, dark) => {
    const failures: string[] = [];
    for (const { name, fill, inkFor } of tileFills(dark)) {
      const ink = inkOn(inkFor);
      for (const [which, color] of [
        ["text", ink.text],
        ["muted", ink.muted],
      ] as const) {
        const c = contrast(color, fill);
        if (c < 4.5) {
          failures.push(`${name} ${fill} ${which} ${c.toFixed(2)}`);
        }
      }
    }
    expect(failures).toEqual([]);
  });
});
