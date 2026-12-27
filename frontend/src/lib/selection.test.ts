import { describe, expect, it } from "vitest";
import {
  clear,
  click,
  extend,
  handleSelectionKey,
  initialSelection,
  isUpLevelKey,
  moveCursor,
  prune,
  remap,
  selectAll,
  toggle,
  without,
  type Selection,
} from "./selection";

const ids = (s: { ids: ReadonlySet<number> }) => [...s.ids].sort((a, b) => a - b);
const order = [10, 11, 12, 13, 14];

describe("selection", () => {
  it("toggles items", () => {
    let s = initialSelection(10);
    s = toggle(s, 12);
    expect(ids(s)).toEqual([10, 12]);
    expect(s.cursor).toBe(12);
    s = toggle(s, 10);
    expect(ids(s)).toEqual([12]);
  });

  it("selects a range from the anchor", () => {
    let s = initialSelection(11);
    s = extend(s, order, 13);
    expect(ids(s)).toEqual([11, 12, 13]);
    s = extend(s, order, 10); // the anchor stays
    expect(ids(s)).toEqual([10, 11]);
    expect(s.anchor).toBe(11);
    expect(s.cursor).toBe(10);
  });

  it("adds a range with Ctrl+Shift", () => {
    let s = initialSelection(10);
    s = toggle(s, 13);
    s = click(s, order, 14, { toggle: true, range: true });
    expect(ids(s)).toEqual([10, 13, 14]);
  });

  it("starts a range at the item when the anchor is in another list", () => {
    const s = extend(initialSelection(99), order, 12);
    expect(ids(s)).toEqual([12]);
    expect(s.anchor).toBe(12);
  });

  it("ignores items that are not in the list", () => {
    const s = initialSelection(10);
    expect(extend(s, order, 42)).toBe(s);
  });

  it("selects all and clears", () => {
    let s = selectAll(initialSelection(12), order);
    expect(ids(s)).toEqual(order);
    expect(s.cursor).toBe(12);
    s = clear(s);
    expect(ids(s)).toEqual([12]);
    expect(selectAll(initialSelection(99), order).cursor).toBe(10);
  });

  it("plain clicks select one", () => {
    const s = click(toggle(initialSelection(10), 11), order, 13, { toggle: false, range: false });
    expect(ids(s)).toEqual([13]);
  });

  it("moves the cursor alone", () => {
    const s = moveCursor(toggle(initialSelection(10), 11), 14);
    expect(ids(s)).toEqual([10, 11]);
    expect(s.cursor).toBe(14);
  });

  it("drops trashed items", () => {
    let s = toggle(toggle(initialSelection(10), 11), 12);
    s = without(s, new Set([11]), 13);
    expect(ids(s)).toEqual([10, 12]);
    s = without(s, new Set([12]), 13);
    expect(ids(s)).toEqual([13]);
  });

  it("prunes what a live refresh removed", () => {
    // The cursor's item is gone: the cursor moves to its nearest ancestor.
    expect(prune(initialSelection(10), [10], 10, 2)).toEqual(initialSelection(2));
    // The user moved on meanwhile: the late answer does not move them back.
    const moved = initialSelection(20);
    expect(prune(moved, [10], 10, 2)).toBe(moved);
    // Other removed items leave the selection; the cursor stays.
    const multi = toggle(toggle(initialSelection(10), 11), 12);
    const s = prune(multi, [11, 99], 12, 12);
    expect(ids(s)).toEqual([10, 12]);
    expect(s.cursor).toBe(12);
    // Nothing selected was removed: unchanged.
    expect(prune(multi, [99], 12, 12)).toBe(multi);
  });

  it("follows renamed items to their new IDs", () => {
    const s = toggle(toggle(initialSelection(10), 11), 12);
    const r = remap(
      s,
      new Map([
        [11, 21],
        [12, 22],
      ]),
    );
    expect(ids(r)).toEqual([10, 21, 22]);
    expect(r.cursor).toBe(22);
    const a = remap({ ids: new Set([10, 11]), cursor: 11, anchor: 10 }, new Map([[10, 20]]));
    expect(a).toEqual({ ids: new Set([20, 11]), cursor: 11, anchor: 20 });
    // Nothing selected was renamed: unchanged.
    expect(remap(s, new Map([[99, 100]]))).toBe(s);
  });
});

describe("up one level", () => {
  const key = (over: Partial<KeyboardEvent>) => {
    const e = {
      key: "ArrowUp",
      altKey: false,
      ctrlKey: false,
      metaKey: false,
      shiftKey: false,
      defaultPrevented: false,
      preventDefault() {
        e.defaultPrevented = true;
      },
      stopPropagation() {
        // not needed here
      },
      ...over,
    };
    return e;
  };

  it("is Alt+Up off macOS", () => {
    expect(isUpLevelKey(key({ altKey: true }))).toBe(true);
    expect(isUpLevelKey(key({ ctrlKey: true }))).toBe(false);
    expect(isUpLevelKey(key({ altKey: true, shiftKey: true }))).toBe(false);
    expect(isUpLevelKey(key({ altKey: true, key: "ArrowDown" }))).toBe(false);
  });

  it("is left by the lists to the scan view", () => {
    const e = key({ altKey: true });
    const sel = {} as Selection;
    expect(handleSelectionKey(e as unknown as React.KeyboardEvent, sel, order, 10)).toBe(true);
    expect(e.defaultPrevented).toBe(false);
  });
});
