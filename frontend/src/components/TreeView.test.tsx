// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../lib/api";
import type { ColumnId } from "../lib/columns";
import type { Selection } from "../lib/selection";

vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
  CancellablePromise: Promise,
  Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
  Events: { On: () => () => undefined },
}));

// Every row is rendered (happy-dom lays nothing out, so the real one shows none).
vi.mock("@tanstack/react-virtual", () => ({
  useVirtualizer: (o: { count: number; estimateSize: () => number }) => ({
    getVirtualItems: () =>
      Array.from({ length: o.count }, (_, index) => ({ index, key: index, start: index * o.estimateSize() })),
    getTotalSize: () => o.count * o.estimateSize(),
    measure: () => undefined,
    scrollToIndex: () => undefined,
  }),
}));

import { TreeView } from "./TreeView";

const base = {
  parent: 1,
  error: false,
  link: false,
  linkTarget: "",
  mount: false,
  hasChildren: false,
  expanded: false,
  more: 0,
  mtime: 0,
};
const rows = [
  { ...base, id: 1, name: "C:\\", isDir: true, size: 3000, alloc: 2000, files: 3, dirs: 1, depth: 0, parentSize: 3000 },
  {
    ...base,
    id: 2,
    name: "Packed",
    isDir: true,
    size: 2000,
    alloc: 1000,
    files: 2,
    dirs: 0,
    depth: 1,
    parentSize: 3000,
  },
  {
    ...base,
    id: 3,
    name: "secret.txt",
    isDir: false,
    size: 1000,
    alloc: 1000,
    files: 0,
    dirs: 0,
    depth: 1,
    parentSize: 3000,
    hidden: true,
  },
] as Item[];

const sel: Selection = {
  ids: new Set([1]),
  cursor: 1,
  multi: false,
  list: () => [1],
  only: () => undefined,
  click: () => undefined,
  toggle: () => undefined,
  extend: () => undefined,
  selectAll: () => undefined,
  moveCursor: () => undefined,
  clear: () => undefined,
  without: () => undefined,
  prune: () => undefined,
  remap: () => undefined,
};

function tree(props: Partial<React.ComponentProps<typeof TreeView>> = {}) {
  return (
    <TreeView
      rows={rows}
      rules={[]}
      mode="size"
      selectedId={1}
      sel={sel}
      scrollRequest={0}
      onSelect={() => undefined}
      onToggle={() => undefined}
      onContextMenu={() => undefined}
      onTrash={() => undefined}
      units="binary"
      {...props}
    />
  );
}

const headers = () =>
  [...(document.querySelector(".sticky")?.children ?? [])].map((c) => c.textContent.replace(/[\s↓]+$/, ""));

afterEach(cleanup);

describe("TreeView columns", () => {
  it("shows the default columns only, unless more are chosen", () => {
    render(tree());
    expect(headers()).toEqual(["Name", "Size", "% of parent", "Files", "Modified"]);
    cleanup();
    render(tree({ columns: ["folders", "avgSize", "saved", "attributes"] }));
    expect(headers()).toEqual([
      "Name",
      "Size",
      "% of parent",
      "Files",
      "Folders",
      "Avg. file",
      "Saved",
      "Attr.",
      "Modified",
    ]);
    const packed = screen.getByText("Packed").closest("[role=treeitem]");
    // 1000 B saved of 2000 B; 2 files of 1000 B on average.
    expect(packed?.textContent).toContain("1000 B");
    const hidden = screen.getByText("secret.txt").closest("[role=treeitem]");
    expect(hidden?.textContent).toContain("Hidden or system");
  });

  it("reads owners of the rows on screen only while the Owner column shows", async () => {
    vi.useFakeTimers();
    try {
      const fetchOwners = vi.fn((ids: number[]) =>
        Promise.resolve(Object.fromEntries(ids.filter((id) => id !== 3).map((id) => [`${id}`, "HOST\\alice"]))),
      );
      const { rerender } = render(tree({ fetchOwners, ownerKey: 1 }));
      await act(() => vi.advanceTimersByTimeAsync(500));
      expect(fetchOwners).not.toHaveBeenCalled();
      rerender(tree({ fetchOwners, ownerKey: 1, columns: ["owner"] }));
      await act(() => vi.advanceTimersByTimeAsync(500));
      expect(fetchOwners).toHaveBeenCalledTimes(1);
      expect(fetchOwners).toHaveBeenCalledWith([1, 2, 3]);
      expect(screen.getAllByText("alice")).toHaveLength(2);
      expect(screen.getByText("—")).toBeTruthy(); // could not be read
      // Asked once: the answers are kept.
      rerender(tree({ fetchOwners, ownerKey: 1, columns: ["owner"], dense: true }));
      await act(() => vi.advanceTimersByTimeAsync(500));
      expect(fetchOwners).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("chooses columns from the header's menu", () => {
    const onColumnsChange = vi.fn<(c: ColumnId[]) => void>();
    const { unmount } = render(tree({ columns: ["saved"], onColumnsChange, onSortKey: () => undefined }));
    fireEvent.keyDown(screen.getByRole("button", { name: "Saved" }), { key: "F10", shiftKey: true });
    expect(screen.getByRole("menu")).toBeTruthy();
    unmount();
    render(tree({ columns: ["owner"], onColumnsChange }));
    const header = document.querySelector(".sticky");
    if (!header) {
      throw new Error("no header");
    }
    fireEvent.contextMenu(header);
    const folders = screen.getByRole("menuitemcheckbox", { name: "Folders" });
    expect(folders.getAttribute("aria-checked")).toBe("false");
    expect(screen.getByRole("menuitemcheckbox", { name: "Owner" }).getAttribute("aria-checked")).toBe("true");
    fireEvent.click(folders);
    expect(onColumnsChange).toHaveBeenCalledWith(["folders", "owner"]);
    // The menu stays open to toggle more.
    expect(screen.getByRole("menu")).toBeTruthy();
  });

  it("sorts by a sortable column", () => {
    const onSortKey = vi.fn();
    render(tree({ columns: ["saved", "owner"], onSortKey, sortKey: "size" }));
    expect(screen.getByRole("button", { name: /Size/ }).getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "Saved" }));
    expect(onSortKey).toHaveBeenCalledWith("saved");
    // Shift+F10 on a header button opens the column chooser.
    fireEvent.keyDown(screen.getByRole("button", { name: "Saved" }), { key: "F10", shiftKey: true });
    expect(screen.queryByRole("menu")).toBeNull(); // no onColumnsChange: nothing to choose with
    // Owner does not sort.
    expect(screen.queryByRole("button", { name: "Owner" })).toBeNull();
  });
});
