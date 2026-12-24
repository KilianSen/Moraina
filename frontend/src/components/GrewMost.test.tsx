// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
  CancellablePromise: Promise,
  Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
  Events: { On: () => () => undefined },
}));

import type { GrowthItem } from "../lib/api";
import { useSelection } from "../lib/selection";
import { GrewMost } from "./GrewMost";

const item = (id: number): GrowthItem =>
  ({
    id,
    name: `f${id}`,
    dir: "C:\\root\\sub",
    isDir: false,
    size: id * 1000,
    alloc: id * 1024,
    change: { size: id * 100, alloc: id * 100, new: false },
  }) as unknown as GrowthItem;
const ITEMS = [item(3), item(2), item(1)];

function View({ dense = false }: { dense?: boolean }) {
  const sel = useSelection(1, 0);
  return (
    <GrewMost
      items={ITEMS}
      mode="size"
      rootPath="C:\root"
      sel={sel}
      onSelect={sel.only}
      onContextMenu={vi.fn()}
      dense={dense}
    />
  );
}

// happy-dom lays nothing out: give the virtualized list a viewport.
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({
    x: 0,
    y: 0,
    top: 0,
    left: 0,
    right: 800,
    bottom: 600,
    width: 800,
    height: 600,
    toJSON: () => ({}),
  });
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(800);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("GrewMost", () => {
  it("selects several items as the other lists do", () => {
    render(<View />);
    const list = screen.getByRole("listbox", { name: "What grew most" });
    expect(list.getAttribute("aria-multiselectable")).toBe("true");
    const rows = within(list).getAllByRole("option");
    expect(rows).toHaveLength(3);
    const [a, b, c] = rows as [HTMLElement, HTMLElement, HTMLElement];
    const selected = () =>
      within(list)
        .getAllByRole("option")
        .map((r) => r.getAttribute("aria-selected") === "true");
    fireEvent.mouseDown(a);
    expect(selected()).toEqual([true, false, false]);
    fireEvent.keyDown(list, { key: "ArrowDown", shiftKey: true });
    expect(selected()).toEqual([true, true, false]);
    fireEvent.mouseDown(c, { ctrlKey: true });
    expect(selected()).toEqual([true, true, true]);
    fireEvent.mouseDown(b, { ctrlKey: true });
    expect(selected()).toEqual([true, false, true]);
    fireEvent.keyDown(list, { key: "Escape" });
    expect(selected()).toEqual([false, true, false]);
    fireEvent.keyDown(list, { key: "a", ctrlKey: true });
    expect(selected()).toEqual([true, true, true]);
  });

  it("has column headings above the list and names its numbers for screen readers", () => {
    render(<View />);
    expect(screen.getByText("Grew by")).toBeTruthy();
    expect(screen.getByText("Size now")).toBeTruthy();
    const first = within(screen.getByRole("listbox", { name: "What grew most" })).getAllByRole("option")[0];
    expect(first?.textContent).toMatch(/grew by \+?300 B/);
    expect(first?.textContent).toMatch(/size now 2\.93 KiB/);
  });

  it("has compact rows in dense mode", () => {
    const { unmount } = render(<View />);
    const height = () =>
      within(screen.getByRole("listbox", { name: "What grew most" })).getAllByRole("option")[0]?.style.height;
    expect(height()).toBe("42px");
    unmount();
    render(<View dense />);
    expect(height()).toBe("34px");
  });
});
