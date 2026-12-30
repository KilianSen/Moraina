// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type * as Platform from "../lib/platform";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
  CancellablePromise: Promise,
  Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
  Events: { On: () => () => undefined },
}));
const platform = vi.hoisted(() => ({ mac: false }));
vi.mock("../lib/platform", async (importOriginal) => ({
  ...(await importOriginal<typeof Platform>()),
  get isMac() {
    return platform.mac;
  },
}));

import { useSelection } from "../lib/selection";
import { expectArrowKeys } from "../test/arrowKeys";
import { FileList } from "./DiskMap";

afterEach(() => {
  cleanup();
  platform.mac = false;
});

const ROWS = [1, 2, 3].map((id) => ({ id, path: `C:\\data\\f${id}`, right: null }));

function View() {
  const sel = useSelection(1, 99);
  return (
    <FileList rows={ROWS} rootPath="C:\data" label="Files" sel={sel} onSelect={sel.only} onContextMenu={vi.fn()} />
  );
}

describe("DiskMap file list", () => {
  it.each([false, true])("takes arrow keys with modifiers, the platform's way (macOS: %s)", (mac) => {
    platform.mac = mac;
    render(<View />);
    const list = screen.getByRole("listbox", { name: "Files" });
    const rows = within(list).getAllByRole("option");
    const [a] = rows as [HTMLElement];
    fireEvent.click(a);
    list.focus();
    expectArrowKeys(mac, rows, () => list);
  });

  it.each([false, true])("rings and points at the moved cursor (macOS: %s)", (mac) => {
    platform.mac = mac;
    render(<View />);
    const list = screen.getByRole("listbox", { name: "Files" });
    const rows = within(list).getAllByRole("option");
    const [a, b] = rows as [HTMLElement, HTMLElement];
    fireEvent.click(a);
    expect(list.getAttribute("aria-activedescendant")).toBe(a.id);
    fireEvent.keyDown(list, { key: "ArrowDown", ctrlKey: !mac, altKey: mac });
    expect(a.getAttribute("aria-selected")).toBe("true");
    expect(b.getAttribute("aria-selected")).toBe("false");
    expect(list.getAttribute("aria-activedescendant")).toBe(b.id);
    expect(b.className).toContain("group-focus-visible:shadow");
    expect(a.className).not.toContain("group-focus-visible:shadow");
  });

  it("scrolls the cursor into view when the keyboard moves it", () => {
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(() => undefined);
    try {
      render(<View />);
      const list = screen.getByRole("listbox", { name: "Files" });
      const [a, b] = within(list).getAllByRole("option") as [HTMLElement, HTMLElement];
      fireEvent.click(a);
      expect(scroll).not.toHaveBeenCalled();
      fireEvent.keyDown(list, { key: "ArrowDown" });
      expect(scroll).toHaveBeenCalledTimes(1);
      expect(scroll.mock.contexts[0]).toBe(b);
      expect(scroll).toHaveBeenCalledWith({ block: "nearest" });
    } finally {
      scroll.mockRestore();
    }
  });
});
