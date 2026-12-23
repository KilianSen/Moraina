import { describe, expect, it } from "vitest";
import { UNKNOWN_AGE, ageBounds, ageBucket, ageColor, extOf, inkOn, typeColor } from "./treemapColors";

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
    expect(ageColor(UNKNOWN_AGE, false)).toBe("#c8c8c8");
  });
  it("matches the File types tab's first swatch", () => {
    // categoryColor(0, false) is hsl(212 60% 55%).
    expect(typeColor(0, false)).toBe("#4788d1");
  });
});
