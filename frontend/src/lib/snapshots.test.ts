import { describe, expect, it } from "vitest";
import { baseName, formatCountDelta, formatDelta, isSnapshotPath } from "./snapshots";

describe("snapshots", () => {
  it("formats changes with a sign", () => {
    expect(formatDelta(0)).toBe("±0");
    expect(formatDelta(1536)).toBe("+1.50 KiB");
    expect(formatDelta(-2048)).toBe("−2.00 KiB");
    expect(formatCountDelta(-1200)).toMatch(/^−1.?200$/);
  });
  it("recognises saved scans", () => {
    expect(isSnapshotPath("C:\\x\\nas.DiskVis")).toBe(true);
    expect(isSnapshotPath("/home/report.json")).toBe(true);
    expect(isSnapshotPath("/home/folder")).toBe(false);
  });
  it("names the last part of a path", () => {
    expect(baseName("C:\\Users\\me\\")).toBe("me");
    expect(baseName("/data")).toBe("data");
    expect(baseName("C:\\")).toBe("C:\\");
  });
});
