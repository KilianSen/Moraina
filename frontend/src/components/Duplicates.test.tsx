// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DupGroup, DupPage } from "../../bindings/diskvis/models";
import type { Selection } from "../lib/selection";

const Disk = vi.hoisted(() => ({
  DuplicateGroups: vi.fn(),
  FindDuplicates: vi.fn(),
  CancelDuplicates: vi.fn(),
  Node: vi.fn(),
}));
const listeners = vi.hoisted(() => new Set<(ev: { data: unknown }) => void>());
vi.mock("../lib/api", () => ({ Disk }));
vi.mock("../../bindings/events", () => ({ DupesProgress: "dupes" }));
vi.mock("@wailsio/runtime", () => ({
  Events: {
    On: (_name: string, cb: (ev: { data: unknown }) => void) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
  },
}));

import { Duplicates } from "./Duplicates";

function group(key: number): DupGroup {
  return {
    key,
    size: 10,
    count: 2,
    wasted: 10,
    files: [
      { id: key * 10, path: `C:\\root\\a\\f${key}`, mtime: 1, links: 0 },
      { id: key * 10 + 1, path: `C:\\root\\b\\f${key}`, mtime: 2, links: 0 },
    ],
  } as DupGroup;
}

/** The page DuplicateGroups answers for offset and limit, of total groups. */
function pageOf(total: number, offset: number, limit: number): DupPage {
  const groups = Array.from({ length: Math.max(0, Math.min(limit, total - offset)) }, (_, i) => group(offset + i + 1));
  return { groups, total, files: total * 2, wasted: total * 10, summary: null } as unknown as DupPage;
}

const sel = { ids: new Set<number>(), multi: false, selectAll: vi.fn() } as unknown as Selection & {
  selectAll: ReturnType<typeof vi.fn>;
};

function view(generation = 1, focusId = 1, inFolder = false) {
  return (
    <Duplicates
      generation={generation}
      rootId={1}
      rootPath="C:\root"
      focusId={focusId}
      focusName="sub"
      inFolder={inFolder}
      mode="size"
      scanning={false}
      remote={false}
      tick={0}
      defaultMinSize={1}
      sel={sel}
      onSelect={vi.fn()}
      onContextMenu={vi.fn()}
      onTrash={vi.fn()}
      onError={vi.fn()}
    />
  );
}

const settle = () => act(() => Promise.resolve());

// happy-dom lays nothing out: give every element a size, so the
// virtualized list has a viewport (600 px high) to fill.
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
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(800);
});
afterEach(() => {
  vi.restoreAllMocks();
});

beforeEach(() => {
  for (const f of Object.values(Disk)) {
    f.mockReset();
  }
  sel.selectAll.mockReset();
  listeners.clear();
});
afterEach(cleanup);

describe("Duplicates", () => {
  it("selects across every group without drawing them all", async () => {
    const total = 2500;
    Disk.DuplicateGroups.mockImplementation((_g: number, offset: number, limit: number) =>
      Promise.resolve(pageOf(total, offset, limit)),
    );
    render(view());
    await settle();
    await settle();

    // The first is the one for all groups; open groups have their own.
    const all = screen.getAllByRole("button", { name: "the newest" })[0];
    if (!all) {
      throw new Error("no helper");
    }
    fireEvent.click(all);
    for (let i = 0; i < 5; i++) {
      await settle();
    }
    // All the groups were fetched for it, and one copy of each selected…
    expect(sel.selectAll).toHaveBeenCalledTimes(1);
    const chosen: unknown = sel.selectAll.mock.calls[0]?.[0];
    expect(chosen).toHaveLength(total);
    // …but no more than a page of them is listed, and only those in view are drawn.
    // (the list is as high as the groups shown, far fewer than all of them).
    const sizer = document.querySelector<HTMLElement>("[style*='height']");
    expect(Number.parseFloat(sizer?.style.height ?? "0")).toBeLessThan(total * 48);
    const drawn = document.querySelectorAll("[aria-expanded]").length;
    expect(drawn).toBeGreaterThan(5);
    expect(drawn).toBeLessThan(50);
  });

  it("picks up a search that runs on after the view was left", async () => {
    let finish!: () => void;
    Disk.FindDuplicates.mockReturnValue(
      new Promise<void>((res) => {
        finish = res;
      }),
    );
    Disk.DuplicateGroups.mockRejectedValue(new Error("no duplicates were looked for in this scan yet"));
    const first = render(view(7));
    await settle();
    fireEvent.click(screen.getByRole("button", { name: "Find duplicates" }));
    expect(screen.getByRole("button", { name: "Stop" })).toBeTruthy();
    act(() => {
      for (const l of listeners) {
        l({ data: { generation: 7, filesHashed: 5, filesQueued: 10, done: false } });
      }
    });
    first.unmount(); // another tab of the panel is shown

    render(view(7));
    // Still searching, with the progress it had.
    expect(screen.getByRole("button", { name: "Stop" })).toBeTruthy();
    expect(screen.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("50");

    Disk.DuplicateGroups.mockImplementation((_g: number, offset: number, limit: number) =>
      Promise.resolve(pageOf(3, offset, limit)),
    );
    finish();
    for (let i = 0; i < 4; i++) {
      await settle();
    }
    expect(screen.getByRole("button", { name: "Search again" })).toBeTruthy();
    expect(screen.getByText(/3 groups/)).toBeTruthy();
  });

  it("searches in the folder the scope switch says, and flags results of another scope", async () => {
    const summary = {
      rootId: 1,
      minSize: 1,
      candidates: 4,
      elapsedMs: 3,
      bytesRead: 40,
      links: 0,
      changed: 0,
      unreadable: 0,
      offline: 0,
      cancelled: false,
    };
    Disk.DuplicateGroups.mockImplementation((_g: number, offset: number, limit: number) =>
      Promise.resolve({ ...pageOf(2, offset, limit), summary }),
    );
    Disk.FindDuplicates.mockResolvedValue(undefined);
    const { rerender } = render(view(1, 5, false));
    await settle();
    await settle();
    // The shown result is for the whole scan, as asked: nothing to update.
    expect(screen.getByRole("button", { name: "Search again" })).toBeTruthy();
    expect(screen.getByText(/compared in the whole scan/)).toBeTruthy();

    // "In sub": the result shown no longer matches; updating searches the folder.
    rerender(view(1, 5, true));
    const update = screen.getByRole("button", { name: "Update results" });
    expect(screen.getAllByRole("status").some((el) => el.textContent.includes("for the whole scan"))).toBe(true);
    fireEvent.click(update);
    expect(Disk.FindDuplicates).toHaveBeenCalledWith(1, 5, { minSize: 1 });
  });
});
