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

import type { AgeReport } from "../../bindings/moraina/internal/scan/models";
import { Age } from "./Age";
import { useSelection } from "../lib/selection";
import { expectArrowKeys } from "../test/arrowKeys";

afterEach(() => {
  cleanup();
  platform.mac = false;
});

const folder = (id: number) => ({ id, path: `C:\\old\\f${id}`, size: 1e9, alloc: 1e9, files: 3, newest: 1 });
const REPORT = {
  buckets: [{ key: "old", label: "Older", query: "modified:>1y", files: 9, size: 3e9, alloc: 3e9 }],
  oldest: [folder(1), folder(2), folder(3)],
  staleBefore: 0,
} as unknown as AgeReport;

function View() {
  const sel = useSelection(1, 0);
  return (
    <Age
      report={REPORT}
      mode="size"
      rootPath="C:\old"
      sel={sel}
      staleMonths={6}
      onSearch={vi.fn()}
      onSelect={sel.only}
      onContextMenu={vi.fn()}
    />
  );
}

describe("Age, oldest large folders", () => {
  it("is one Tab stop; arrows, Home and End move and select", () => {
    render(<View />);
    const rows = within(screen.getByRole("listbox", { name: "Oldest large folders" })).getAllByRole("option");
    const [a, b, c] = rows as [HTMLElement, HTMLElement, HTMLElement];
    expect(rows.map((r) => r.tabIndex)).toEqual([0, -1, -1]);
    a.focus();
    // Focus alone does not select.
    expect(a.getAttribute("aria-selected")).toBe("false");
    fireEvent.keyDown(a, { key: "ArrowDown" });
    expect(document.activeElement).toBe(b);
    expect(b.getAttribute("aria-selected")).toBe("true");
    expect(rows.map((r) => r.tabIndex)).toEqual([-1, 0, -1]);
    fireEvent.keyDown(b, { key: "End" });
    expect(document.activeElement).toBe(c);
    fireEvent.keyDown(c, { key: "ArrowDown" }); // stays on the last
    expect(document.activeElement).toBe(c);
    fireEvent.keyDown(c, { key: "Home" });
    expect(document.activeElement).toBe(a);
    expect(a.getAttribute("aria-selected")).toBe("true");
  });

  it("selects several folders as the other lists do", () => {
    render(<View />);
    const list = screen.getByRole("listbox", { name: "Oldest large folders" });
    expect(list.getAttribute("aria-multiselectable")).toBe("true");
    const rows = within(list).getAllByRole("option");
    const [a, b, c] = rows as [HTMLElement, HTMLElement, HTMLElement];
    const selected = () => rows.map((r) => r.getAttribute("aria-selected") === "true");
    fireEvent.mouseDown(a);
    expect(selected()).toEqual([true, false, false]);
    // Shift+arrow extends the range…
    a.focus();
    fireEvent.keyDown(a, { key: "ArrowDown", shiftKey: true });
    expect(selected()).toEqual([true, true, false]);
    expect(document.activeElement).toBe(b);
    // …Ctrl+arrow moves only the cursor, Space adds the item there.
    fireEvent.keyDown(b, { key: "ArrowDown", ctrlKey: true });
    expect(document.activeElement).toBe(c);
    expect(selected()).toEqual([true, true, false]);
    fireEvent.keyDown(c, { key: " " });
    expect(selected()).toEqual([true, true, true]);
    // Ctrl+click takes one out; a plain click keeps only that one.
    fireEvent.mouseDown(b, { ctrlKey: true });
    expect(selected()).toEqual([true, false, true]);
    fireEvent.mouseDown(b);
    expect(selected()).toEqual([false, true, false]);
    // Ctrl+A selects them all.
    fireEvent.keyDown(b, { key: "a", ctrlKey: true });
    expect(selected()).toEqual([true, true, true]);
  });

  it.each([false, true])("arrow keys with modifiers, the platform's way (macOS: %s)", (mac) => {
    platform.mac = mac;
    render(<View />);
    const rows = within(screen.getByRole("listbox", { name: "Oldest large folders" })).getAllByRole("option");
    const [a] = rows as [HTMLElement];
    fireEvent.mouseDown(a);
    a.focus();
    expectArrowKeys(mac, rows, () => document.activeElement as HTMLElement);
  });
});
