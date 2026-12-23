import { describe, expect, it } from "vitest";
import { MORE_WIDTH, fitTabs, tabWidth } from "./viewTabs";

describe("fitTabs", () => {
  const widths = [100, 120, 110, 90, 100];

  it("shows every tab when all fit", () => {
    expect(fitTabs(widths, 520, 0)).toEqual([0, 1, 2, 3, 4]);
  });

  it("puts the tabs that do not fit into More, leaving room for its button", () => {
    // 330 + More (82) fits in 420; a fourth tab would not.
    expect(fitTabs(widths, 420, 0)).toEqual([0, 1, 2]);
    expect(420 - MORE_WIDTH).toBeGreaterThanOrEqual(330);
  });

  it("keeps the tab shown out of the menu, in its place", () => {
    expect(fitTabs(widths, 420, 4)).toEqual([0, 1, 4]);
  });

  it("shows only the tab shown when nothing else fits", () => {
    expect(fitTabs(widths, 150, 2)).toEqual([2]);
  });

  it("estimates wider tabs for longer labels and badges", () => {
    expect(tabWidth("Largest files", false)).toBeGreaterThan(tabWidth("Age", false));
    expect(tabWidth("Patterns", true)).toBeGreaterThan(tabWidth("Patterns", false));
  });
});
