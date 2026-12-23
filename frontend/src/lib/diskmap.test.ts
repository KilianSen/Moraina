import { describe, expect, it } from "vitest";
import {
  CELL,
  CellClass,
  GAP,
  cellAt,
  classColor,
  classLabel,
  decodeBytes,
  formatFragmentation,
  gridFor,
  gridOffset,
  legendClasses,
} from "./diskmap";

describe("decodeBytes", () => {
  it("decodes base64 into bytes", () => {
    expect([...decodeBytes(btoa(String.fromCharCode(0, 3, 5, 6, 255)))]).toEqual([0, 3, 5, 6, 255]);
  });
  it("treats null and empty as no bytes", () => {
    expect(decodeBytes(null).length).toBe(0);
    expect(decodeBytes("").length).toBe(0);
  });
});

describe("gridFor", () => {
  it("fills the box with cells and gaps", () => {
    const g = gridFor(10 * (CELL + GAP) - GAP, 4 * (CELL + GAP) - GAP);
    expect(g).toEqual({ cols: 10, rows: 4, count: 40, pitch: CELL + GAP });
  });
  it("is empty for a box too small for a cell", () => {
    expect(gridFor(CELL - 1, 100).count).toBe(0);
    expect(gridFor(0, 0).count).toBe(0);
  });
  it("grows the cells to stay under the limit", () => {
    const g = gridFor(4000, 3000, 32768);
    expect(g.count).toBeLessThanOrEqual(32768);
    expect(g.pitch).toBeGreaterThan(CELL + GAP);
    expect(g.cols).toBe(Math.floor((4000 + GAP) / g.pitch));
  });
});

describe("cellAt", () => {
  const g = gridFor(5 * (CELL + GAP), 3 * (CELL + GAP));
  it("finds the cell under a point", () => {
    expect(cellAt(g, g.count, 0, 0)).toBe(0);
    expect(cellAt(g, g.count, g.pitch * 2 + 1, g.pitch + 1)).toBe(g.cols + 2);
  });
  it("returns -1 off the cells", () => {
    expect(cellAt(g, g.count, -1, 0)).toBe(-1);
    expect(cellAt(g, g.count, g.cols * g.pitch, 0)).toBe(-1);
    expect(cellAt(g, 3, g.pitch * 4, 0)).toBe(-1); // fewer cells than the grid holds
  });
  it("centers fewer cells than the grid holds", () => {
    const off = gridOffset(g, g.cols, 5 * (CELL + GAP), 3 * (CELL + GAP));
    expect(off.y).toBeGreaterThan(0);
  });
});

describe("classes", () => {
  it("lists free and used space only with a bitmap", () => {
    expect(legendClasses(true)).toContain(CellClass.Free);
    expect(legendClasses(true)).not.toContain(CellClass.Unknown);
    expect(legendClasses(false)).toContain(CellClass.Unknown);
    expect(legendClasses(false)).not.toContain(CellClass.Used);
    expect(legendClasses(false)).not.toContain(CellClass.Free);
  });
  it("has a distinct color per class and theme", () => {
    for (const dark of [false, true]) {
      const colors = Object.values(CellClass).map((c) => classColor(c, dark));
      expect(new Set(colors).size).toBe(colors.length);
    }
    expect(classColor(99, false)).toBe(classColor(CellClass.Unknown, false));
  });
  it("names the classes", () => {
    expect(classLabel(CellClass.Fragmented)).toBe("Fragmented");
    expect(classLabel(42)).toBe("Unknown");
  });
});

describe("formatFragmentation", () => {
  it.each([
    [0, "0%"],
    [0.05, "<0.1%"],
    [4.25, "4.3%"],
    [12.6, "13%"],
    [Number.NaN, "0%"],
  ])("%s → %s", (p, want) => {
    expect(formatFragmentation(p)).toBe(want);
  });
});
