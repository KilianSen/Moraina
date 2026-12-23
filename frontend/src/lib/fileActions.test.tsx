// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useEffect } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../../bindings/diskvis/internal/scan/models";
import type { TrashCandidate } from "../../bindings/diskvis/models";

const Disk = vi.hoisted(() => ({
  Selection: vi.fn(),
  PrepareTrash: vi.fn(),
  Trash: vi.fn(),
  Reveal: vi.fn(),
  Open: vi.fn(),
  CopyPath: vi.fn(),
  CopyPaths: vi.fn(),
}));
vi.mock("./api", () => ({
  Disk,
  sizeOf: (x: { size: number; alloc: number }, mode: string) => (mode === "alloc" ? x.alloc : x.size),
}));

import { useFileActions, type FileActions } from "./fileActions";

function item(id: number, over: Partial<Item> = {}): Item {
  return {
    id,
    parent: 1,
    name: `item${id}`,
    isDir: false,
    size: 100,
    alloc: 100,
    files: 1,
    dirs: 0,
    mtime: 0,
    error: false,
    link: false,
    linkTarget: "",
    mount: false,
    hasChildren: false,
    depth: 1,
    expanded: false,
    parentSize: 0,
    more: 0,
    ...over,
  };
}

function candidate(id: number, over: Partial<TrashCandidate> = {}, it: Partial<Item> = {}): TrashCandidate {
  return { item: item(id, it), path: `C:\\root\\item${id}`, unscanned: false, unreadable: false, ...over };
}

/** A promise and the functions that settle it, to decide when the backend answers. */
function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

type Props = Partial<Parameters<typeof useFileActions>[0]>;
/** The hook's newest result. */
const latest: { current: FileActions | null } = { current: null };
const actions = {
  trash: (ids: number[]) => {
    latest.current?.trash(ids);
  },
};
const onTrashed = vi.fn();
const onError = vi.fn();

function Harness(p: Props) {
  const fa = useFileActions({
    confirmSingleFile: true,
    generation: 1,
    rootId: 1,
    rootPath: "C:\\root",
    scanning: false,
    mode: "size",
    onTrashed,
    onError,
    ...p,
  });
  useEffect(() => {
    latest.current = fa;
  });
  return (
    <>
      <button
        onContextMenu={(e) => {
          fa.openMenu(e, 2, { ids: [2, 3] });
        }}
      >
        row
      </button>
      {fa.element}
    </>
  );
}

/** Lets the promise callbacks run. */
const settle = () => act(() => Promise.resolve());

beforeEach(() => {
  for (const f of Object.values(Disk)) {
    f.mockReset();
  }
  onTrashed.mockReset();
  onError.mockReset();
});
afterEach(cleanup);

describe("useFileActions: move to trash", () => {
  it("moves a single file only once when Delete is pressed twice while it is prepared", async () => {
    const prep = deferred<TrashCandidate[]>();
    Disk.PrepareTrash.mockReturnValue(prep.promise);
    Disk.Trash.mockResolvedValue([{ id: 2, ok: true }]);
    render(<Harness confirmSingleFile={false} />);

    act(() => {
      actions.trash([2]);
      actions.trash([2]);
    });
    prep.resolve([candidate(2)]);
    await settle();

    expect(Disk.PrepareTrash).toHaveBeenCalledTimes(1);
    expect(Disk.Trash).toHaveBeenCalledTimes(1);
    expect(onTrashed).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("does not replace the confirmation a first Delete opens", async () => {
    const first = deferred<TrashCandidate[]>();
    Disk.PrepareTrash.mockReturnValueOnce(first.promise).mockResolvedValue([candidate(3)]);
    render(<Harness />);

    act(() => {
      actions.trash([2]);
    });
    act(() => {
      actions.trash([3]); // while the first is still prepared
    });
    first.resolve([candidate(2)]);
    await settle();
    act(() => {
      actions.trash([3]); // while the first one's confirmation is open
    });
    await settle();

    expect(Disk.PrepareTrash).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("dialog").getAttribute("aria-label")).toBe("Move “item2” to the Trash?");
  });

  it("can ask again once the confirmation was cancelled", async () => {
    Disk.PrepareTrash.mockResolvedValue([candidate(2)]);
    render(<Harness />);
    act(() => {
      actions.trash([2]);
    });
    await settle();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();

    act(() => {
      actions.trash([2]);
    });
    await settle();
    expect(Disk.PrepareTrash).toHaveBeenCalledTimes(2);
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("can ask again after the backend refused to prepare", async () => {
    Disk.PrepareTrash.mockRejectedValueOnce(new Error("boom")).mockResolvedValue([candidate(2)]);
    render(<Harness />);
    act(() => {
      actions.trash([2]);
    });
    await settle();
    expect(onError).toHaveBeenCalledWith("boom");
    act(() => {
      actions.trash([2]);
    });
    await settle();
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("opens no confirmation for a scan that was replaced meanwhile", async () => {
    const prep = deferred<TrashCandidate[]>();
    Disk.PrepareTrash.mockReturnValue(prep.promise);
    const { rerender } = render(<Harness generation={1} />);
    act(() => {
      actions.trash([2]);
    });
    rerender(<Harness generation={2} />);
    prep.resolve([candidate(2)]);
    await settle();

    expect(screen.queryByRole("dialog")).toBeNull();
    expect(Disk.Trash).not.toHaveBeenCalled();
  });

  it("neither opens a confirmation nor moves anything once the tab went to the background", async () => {
    const prep = deferred<TrashCandidate[]>();
    Disk.PrepareTrash.mockReturnValue(prep.promise);
    const { rerender } = render(<Harness confirmSingleFile={false} />);
    act(() => {
      actions.trash([2]);
    });
    rerender(<Harness confirmSingleFile={false} active={false} />);
    prep.resolve([candidate(2)]);
    await settle();

    expect(screen.queryByRole("dialog")).toBeNull();
    expect(Disk.Trash).not.toHaveBeenCalled();
  });

  it("lists only the top items of a selection", async () => {
    Disk.Selection.mockResolvedValue({ topIds: [2] });
    Disk.PrepareTrash.mockResolvedValue([candidate(2, {}, { isDir: true, files: 5 })]);
    render(<Harness />);
    act(() => {
      actions.trash([2, 3]);
    });
    await settle();
    expect(Disk.PrepareTrash).toHaveBeenCalledWith(1, [2]);
  });
});

describe("ConfirmDialog focus", () => {
  it("opens with Cancel focused, so a stray Enter does not confirm", async () => {
    Disk.PrepareTrash.mockResolvedValue([candidate(2, { unscanned: true }, { isDir: true, files: 10 }), candidate(3)]);
    Disk.Selection.mockResolvedValue({ topIds: [2, 3] });
    render(<Harness />);
    act(() => {
      actions.trash([2, 3]);
    });
    await settle();

    const cancel = screen.getByRole("button", { name: "Cancel" });
    expect(document.activeElement).toBe(cancel);
    // Enter on a focused button clicks it: the dialog closes, nothing is moved.
    fireEvent.click(cancel);
    expect(Disk.Trash).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("moves the items with the confirm button", async () => {
    Disk.PrepareTrash.mockResolvedValue([candidate(2)]);
    Disk.Trash.mockResolvedValue([{ id: 2, ok: true }]);
    render(<Harness />);
    act(() => {
      actions.trash([2]);
    });
    await settle();
    const confirm = screen.getByRole("button", { name: "Move to Trash" });
    fireEvent.click(confirm);
    fireEvent.click(confirm); // a double click moves them once
    await settle();
    expect(Disk.Trash).toHaveBeenCalledTimes(1);
    expect(onTrashed).toHaveBeenCalledWith([expect.objectContaining({ id: 2 })]);
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

describe("context menu of a remote saved scan", () => {
  it("disables Reveal and Move to Trash for a selection, saying why", () => {
    render(<Harness remote />);
    fireEvent.contextMenu(screen.getByRole("button", { name: "row" }));
    const reveal = screen.getByRole("menuitem", { name: /Show in/ });
    const trash = screen.getByRole("menuitem", { name: /Move 2 items/ });
    expect(reveal.hasAttribute("disabled")).toBe(true);
    expect(trash.hasAttribute("disabled")).toBe(true);
    expect(trash.getAttribute("title")).toMatch(/another computer/);
    expect(screen.getByRole("menuitem", { name: /Copy 2 paths/ }).hasAttribute("disabled")).toBe(false);
  });
});
