import { fireEvent } from "@testing-library/react";
import { expect } from "vitest";

/**
 * Checks a list's arrow keys the platform's way. The first three of `rows`
 * are items; the first must be the cursor, selected alone, and keys go to
 * `target()` (the focused row, or the list). A plain arrow moves and
 * selects, Shift extends the range, Ctrl (Option on macOS) moves only the
 * cursor, and up one level (Alt+Up, Cmd+Up on macOS) is left to bubble up.
 */
export function expectArrowKeys(mac: boolean, rows: HTMLElement[], target: () => HTMLElement): void {
  const selected = () => rows.slice(0, 3).map((r) => r.getAttribute("aria-selected") === "true");
  const moveOnly = mac ? { altKey: true } : { ctrlKey: true };
  const upLevel = mac ? { metaKey: true } : { altKey: true };
  expect(selected()).toEqual([true, false, false]);
  fireEvent.keyDown(target(), { key: "ArrowDown" });
  expect(selected()).toEqual([false, true, false]);
  fireEvent.keyDown(target(), { key: "ArrowDown", shiftKey: true });
  expect(selected()).toEqual([false, true, true]);
  // Move only: the selection stays, the cursor goes up to the second…
  fireEvent.keyDown(target(), { key: "ArrowUp", ...moveOnly });
  expect(selected()).toEqual([false, true, true]);
  // …so a plain arrow from there goes to the first.
  fireEvent.keyDown(target(), { key: "ArrowUp" });
  expect(selected()).toEqual([true, false, false]);
  // Up one level is the scan view's: not prevented, nothing changes.
  expect(fireEvent.keyDown(target(), { key: "ArrowUp", ...upLevel })).toBe(true);
  expect(selected()).toEqual([true, false, false]);
}
