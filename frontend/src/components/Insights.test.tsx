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

import type { InsightsInfo } from "../lib/api";
import { useSelection } from "../lib/selection";
import { Patterns } from "./Insights";
import { expectArrowKeys } from "../test/arrowKeys";

afterEach(() => {
  cleanup();
  platform.mac = false;
});

const item = (id: number, role: string, isDir = false) => ({
  id,
  path: `C:\\data\\item${id}`,
  isDir,
  role,
  size: id * 100,
  alloc: id * 100,
  newest: 0,
  growth: 0,
});

const INFO = {
  pending: false,
  stale: false,
  result: {
    partial: false,
    groups: [
      {
        kind: "dup-folders",
        name: "Duplicated folders",
        description: "The same folder twice.",
        safety: 0,
        info: false,
        count: 1,
        size: 300,
        alloc: 300,
        findings: [
          {
            title: "item copies",
            note: "",
            size: 300,
            alloc: 300,
            total: 600,
            items: [item(1, "copy", true), item(2, "copy", true), item(3, "redundant")],
            commands: [],
          },
        ],
      },
    ],
  },
} as unknown as InsightsInfo;

function View({ onTrash, onOpen }: { onTrash: (ids: number[]) => void; onOpen: (id: number) => void }) {
  const sel = useSelection(1, 99);
  return (
    <Patterns
      info={INFO}
      mode="size"
      rootPath="C:\data"
      scanning={false}
      sel={sel}
      onSelect={sel.only}
      onOpen={onOpen}
      onContextMenu={vi.fn()}
      onTrash={onTrash}
      onError={vi.fn()}
      onIgnore={vi.fn()}
    />
  );
}

function open() {
  const onTrash = vi.fn();
  const onOpen = vi.fn();
  render(<View onTrash={onTrash} onOpen={onOpen} />);
  fireEvent.click(screen.getByRole("button", { name: /Duplicated folders/ }));
  fireEvent.click(screen.getByRole("button", { name: /item copies/ }));
  const list = screen.getByRole("listbox", { name: "item copies" });
  const rows = within(list).getAllByRole("option");
  return { onTrash, onOpen, list, rows };
}

const selected = (rows: HTMLElement[]) => rows.map((r) => r.getAttribute("aria-selected") === "true");

describe("Patterns items", () => {
  it.each([false, true])("take arrow keys with modifiers, the platform's way (macOS: %s)", (mac) => {
    platform.mac = mac;
    const { rows } = open();
    const [a] = rows as [HTMLElement];
    fireEvent.mouseDown(a);
    a.focus();
    expectArrowKeys(mac, rows, () => document.activeElement as HTMLElement);
  });

  it("are a multi-select list with one Tab stop and arrow keys", () => {
    const { list, rows } = open();
    expect(list.getAttribute("aria-multiselectable")).toBe("true");
    expect(rows.map((r) => r.tabIndex)).toEqual([0, -1, -1]);
    const [a, b, c] = rows as [HTMLElement, HTMLElement, HTMLElement];
    a.focus();
    fireEvent.keyDown(a, { key: "ArrowDown" });
    expect(document.activeElement).toBe(b);
    expect(selected(rows)).toEqual([false, true, false]);
    expect(b.className).toContain("bg-select");
    fireEvent.keyDown(b, { key: "ArrowDown", shiftKey: true });
    expect(selected(rows)).toEqual([false, true, true]);
    fireEvent.keyDown(c, { key: "Home" });
    expect(document.activeElement).toBe(a);
    expect(selected(rows)).toEqual([true, false, false]);
    // The Tab stop follows the cursor.
    expect(rows.map((r) => r.tabIndex)).toEqual([0, -1, -1]);
  });

  it("select several with Ctrl/Shift+click and open a folder on double-click", () => {
    const { rows, onOpen } = open();
    const [a, , c] = rows as [HTMLElement, HTMLElement, HTMLElement];
    fireEvent.mouseDown(a);
    fireEvent.mouseDown(c, { shiftKey: true });
    expect(selected(rows)).toEqual([true, true, true]);
    fireEvent.doubleClick(a);
    expect(onOpen).toHaveBeenCalledWith(1);
    fireEvent.doubleClick(c); // a file: nothing to open
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it("move the selection to the trash with Delete, never every copy", () => {
    const { rows, onTrash } = open();
    const [a, b, c] = rows as [HTMLElement, HTMLElement, HTMLElement];
    fireEvent.mouseDown(a);
    fireEvent.mouseDown(c, { shiftKey: true });
    fireEvent.keyDown(c, { key: "Delete" });
    // Both copies were selected: only the redundant item may go.
    expect(onTrash).toHaveBeenLastCalledWith([3]);
    fireEvent.mouseDown(b, { ctrlKey: true, metaKey: true }); // one copy stays
    fireEvent.keyDown(a, { key: "Delete" });
    expect(onTrash).toHaveBeenLastCalledWith([1, 3]);
  });
});
