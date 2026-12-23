// @vitest-environment happy-dom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { isMenuKey, openMenuAtRow } from "./keyboardMenu";

afterEach(cleanup);

const key = (k: string, mods: Partial<KeyboardEvent> = {}) => ({
  key: k,
  shiftKey: false,
  ctrlKey: false,
  altKey: false,
  metaKey: false,
  ...mods,
});

describe("keyboard context menu", () => {
  it("knows the ContextMenu key and Shift+F10", () => {
    expect(isMenuKey(key("ContextMenu"))).toBe(true);
    expect(isMenuKey(key("F10", { shiftKey: true }))).toBe(true);
    expect(isMenuKey(key("F10"))).toBe(false);
    expect(isMenuKey(key("F10", { shiftKey: true, ctrlKey: true }))).toBe(false);
  });

  it("opens the menu of a list's active row, at the row, through its own handler", () => {
    const onRow = vi.fn((e: React.MouseEvent) => [e.clientX, e.clientY]);
    render(
      <div role="listbox" tabIndex={0} aria-activedescendant="row-2">
        <div id="row-1" role="option" aria-selected={false} onContextMenu={vi.fn()}>
          one
        </div>
        <div id="row-2" role="option" aria-selected onContextMenu={onRow}>
          two
        </div>
      </div>,
    );
    const row = screen.getByText("two");
    vi.spyOn(row, "getBoundingClientRect").mockReturnValue({
      left: 10,
      top: 100,
      right: 610,
      bottom: 130,
      width: 600,
      height: 30,
      x: 10,
      y: 100,
      toJSON: () => ({}),
    });
    expect(openMenuAtRow(screen.getByRole("listbox"))).toBe(true);
    expect(onRow).toHaveBeenCalledTimes(1);
    expect(onRow.mock.results[0]?.value).toEqual([130, 128]);
  });

  it("opens the menu of a focused row, and nothing without one", () => {
    const onRow = vi.fn();
    render(
      <div>
        <div role="option" aria-selected tabIndex={0} onContextMenu={onRow}>
          <span>name</span>
        </div>
        <button>other</button>
      </div>,
    );
    expect(openMenuAtRow(screen.getByText("name"))).toBe(true);
    expect(onRow).toHaveBeenCalledTimes(1);
    expect(openMenuAtRow(screen.getByRole("button"))).toBe(false);
  });
});
