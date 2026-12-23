import { afterEach, describe, expect, it } from "vitest";
import { formatAge, formatAgo, formatBytes, formatDuration, formatPercent, middleEllipsis, setUnits } from "./format";

describe("formatBytes", () => {
  it.each([
    [0, "0 B"],
    [1023, "1023 B"],
    [1024, "1.00 KiB"],
    [1536, "1.50 KiB"],
    [10239, "10.0 KiB"],
    [102399, "100 KiB"],
    [1048575, "1.00 MiB"],
    [1048576, "1.00 MiB"],
    [1073741823, "1.00 GiB"],
    [5.5 * 1024 ** 4, "5.50 TiB"],
    [-2048, "-2.00 KiB"],
    [Number.NaN, "–"],
    [Number.POSITIVE_INFINITY, "–"],
  ])("binary: %d → %s", (n, want) => {
    expect(formatBytes(n, "binary")).toBe(want);
  });

  it.each([
    [0, "0 B"],
    [999, "999 B"],
    [1000, "1.00 kB"],
    [1024, "1.02 kB"],
    [1500, "1.50 kB"],
    [99_999, "100 kB"],
    [999_499, "999 kB"],
    [999_999, "1.00 MB"],
    [1_048_576, "1.05 MB"],
    [5.5e12, "5.50 TB"],
    [-2000, "-2.00 kB"],
    [Number.NaN, "–"],
  ])("decimal: %d → %s", (n, want) => {
    expect(formatBytes(n, "decimal")).toBe(want);
  });

  afterEach(() => {
    setUnits("binary");
  });
  it("uses the units set by setUnits", () => {
    expect(formatBytes(2000)).toBe("1.95 KiB");
    setUnits("decimal");
    expect(formatBytes(2000)).toBe("2.00 kB");
  });
});

describe("formatPercent", () => {
  it.each([
    [0, 100, "0%"],
    [0.05, 100, "<0.1%"],
    [0.1, 100, "0.1%"],
    [9.97, 100, "10%"],
    [9.94, 100, "9.9%"],
    [55.4, 100, "55%"],
    [99.4, 100, "99%"],
    [99.6, 100, "99.6%"],
    [99.96, 100, "100%"],
    [100, 100, "100%"],
    [5, 0, ""],
    [Number.NaN, 100, ""],
  ])("%d of %d → %s", (part, whole, want) => {
    expect(formatPercent(part, whole)).toBe(want);
  });
});

describe("formatDuration", () => {
  it.each([
    [0, "0 ms"],
    [999, "999 ms"],
    [1000, "1.0 s"],
    [59_940, "59.9 s"],
    [59_960, "1 min 0 s"],
    [119_600, "2 min 0 s"],
    [125_000, "2 min 5 s"],
    [3_725_000, "1 h 2 min"],
  ])("%d ms → %s", (ms, want) => {
    expect(formatDuration(ms)).toBe(want);
  });
});

describe("formatAge / formatAgo", () => {
  const now = Date.UTC(2026, 0, 1);
  const daysAgo = (d: number) => now / 1000 - d * 86_400;
  it("says today without 'ago'", () => {
    expect(formatAge(daysAgo(0.5), now)).toBe("today");
    expect(formatAgo(daysAgo(0.5), now)).toBe("today");
  });
  it("adds 'ago' otherwise", () => {
    expect(formatAgo(daysAgo(1), now)).toBe("1 day ago");
    expect(formatAgo(daysAgo(90), now)).toBe("2 months ago");
    expect(formatAgo(daysAgo(800), now)).toBe("2 years ago");
  });
});

describe("middleEllipsis", () => {
  it("keeps short strings", () => {
    expect(middleEllipsis("abc", 5)).toBe("abc");
  });
  it("cuts the middle", () => {
    const s = middleEllipsis("abcdefghijklmnopqrstuvwxyz", 10);
    expect(s).toHaveLength(10);
    expect(s.startsWith("abcd")).toBe(true);
    expect(s.endsWith("vwxyz")).toBe(true);
  });
});
