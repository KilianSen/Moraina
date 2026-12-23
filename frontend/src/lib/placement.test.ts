import { describe, expect, it } from "vitest";
import { chartTipLeft, fitCount, tooltipPosition } from "./placement";

describe("tooltipPosition", () => {
  it("goes below and right of the cursor where it fits", () => {
    expect(tooltipPosition(100, 100, 260, 140, 1000, 600)).toEqual({ left: 116, top: 116 });
  });
  it("flips left near the right edge", () => {
    expect(tooltipPosition(900, 100, 260, 140, 1000, 600).left).toBe(900 - 16 - 260);
  });
  it("flips above near the bottom instead of clipping a tall tooltip", () => {
    const pos = tooltipPosition(100, 500, 260, 145, 1000, 600);
    expect(pos.top).toBe(500 - 16 - 145);
    expect(pos.top + 145).toBeLessThanOrEqual(600);
  });
  it("stays inside a box too small for it", () => {
    expect(tooltipPosition(50, 50, 260, 145, 200, 100)).toEqual({ left: 4, top: 4 });
  });
});

describe("chartTipLeft", () => {
  it("sits right of points on the left of the plot", () => {
    expect(chartTipLeft(200, 800, 72, 190)).toBe(212);
  });
  it("flips left of points on the right third", () => {
    expect(chartTipLeft(700, 800, 72, 190)).toBe(700 - 12 - 190);
  });
  it("never starts left of the plot", () => {
    expect(chartTipLeft(80, 260, 72, 190)).toBe(72);
  });
});

describe("fitCount", () => {
  it("fits everything when there is room, without a +N", () => {
    expect(fitCount([50, 50, 50], 10, 170, 40)).toBe(3);
  });
  it("leaves room for the +N more", () => {
    // 50 + 10 + 50 = 110; a third would need 170 > 150, and +N needs 10 + 40.
    expect(fitCount([50, 50, 50], 10, 160, 40)).toBe(2);
    expect(fitCount([50, 50, 50], 10, 159, 40)).toBe(1);
  });
  it("can show none", () => {
    expect(fitCount([200], 10, 100, 40)).toBe(0);
  });
});
