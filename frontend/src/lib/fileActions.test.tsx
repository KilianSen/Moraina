// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useEffect } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../../bindings/moraina/internal/scan/models";
import type { TrashCandidate } from "../../bindings/moraina/internal/app/models";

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

import { notCountedReasons, useFileActions, type FileActions } from "./fileActions";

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
  return {
    item: item(id, it),
    path: `C:\\root\\item${id}`,
    unscanned: false,
    unreadable: false,
    denied: false,
    cloud: false,
    excluded: false,
    ...over,
  };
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
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("shows the note of a second move as long as the first, also with the same text", async () => {
    Disk.PrepareTrash.mockResolvedValue([candidate(2)]);
    Disk.Trash.mockResolvedValue([{ id: 2, ok: true }]);
    render(<Harness confirmSingleFile={false} />);
    vi.useFakeTimers();
    try {
      act(() => {
        actions.trash([2]);
      });
      await settle();
      await settle();
      expect(screen.getByRole("group", { name: "Note" }).textContent).toContain("item2");
      act(() => {
        vi.advanceTimersByTime(3000);
      });
      act(() => {
        actions.trash([2]); // the same name and size: the same note
      });
      await settle();
      await settle();
      act(() => {
        vi.advanceTimersByTime(3000);
      });
      // 6 s after the first note, 3 s after the second: still shown.
      expect(screen.queryByRole("group", { name: "Note" })).not.toBeNull();
    } finally {
      vi.useRealTimers();
    }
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
    expect(screen.getByRole("heading").textContent).toBe("Move “item2” to the Trash?");
  });

  it("can ask again once the confirmation was cancelled", async () => {
    Disk.PrepareTrash.mockResolvedValue([candidate(2)]);
    render(<Harness />);
    act(() => {
      actions.trash([2]);
    });
    await settle();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("alertdialog")).toBeNull();

    act(() => {
      actions.trash([2]);
    });
    await settle();
    expect(Disk.PrepareTrash).toHaveBeenCalledTimes(2);
    expect(screen.getByRole("alertdialog")).toBeTruthy();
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
    expect(screen.getByRole("alertdialog")).toBeTruthy();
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

    expect(screen.queryByRole("alertdialog")).toBeNull();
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

    expect(screen.queryByRole("alertdialog")).toBeNull();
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
    expect(screen.queryByRole("alertdialog")).toBeNull();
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
    expect(screen.queryByRole("alertdialog")).toBeNull();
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

describe("what the confirmation says", () => {
  it("is an alertdialog described by what it lists", async () => {
    Disk.Selection.mockResolvedValue({ topIds: [2, 3] });
    Disk.PrepareTrash.mockResolvedValue([candidate(2, { unscanned: true }, { isDir: true }), candidate(3)]);
    render(<Harness />);
    act(() => {
      actions.trash([2, 3]);
    });
    await settle();
    const dialog = screen.getByRole("alertdialog");
    const title = document.getElementById(dialog.getAttribute("aria-labelledby") ?? "");
    const body = document.getElementById(dialog.getAttribute("aria-describedby") ?? "");
    expect(title?.textContent).toBe("Move 2 items to the Trash?");
    expect(body?.textContent).toMatch(/Size unknown/);
    expect(body?.textContent).toMatch(/item2/);
  });

  it("names folders skipped to avoid a cloud download, not a stopped scan", async () => {
    Disk.Selection.mockResolvedValue({ topIds: [2] });
    Disk.PrepareTrash.mockResolvedValue([candidate(2, { cloud: true }, { isDir: true })]);
    render(<Harness />);
    act(() => {
      actions.trash([2]);
    });
    await settle();
    const dialog = screen.getByRole("alertdialog");
    const body = document.getElementById(dialog.getAttribute("aria-describedby") ?? "");
    expect(body?.textContent).toMatch(/only in the cloud/);
    expect(body?.textContent).not.toMatch(/stopped/);
    expect(body?.textContent).toMatch(/At least/);
  });

  it("lists the first items and shows the rest on request", async () => {
    const ids = Array.from({ length: 10 }, (_, i) => i + 2);
    Disk.Selection.mockResolvedValue({ topIds: ids });
    Disk.PrepareTrash.mockResolvedValue(ids.map((id) => candidate(id)));
    render(<Harness />);
    act(() => {
      actions.trash(ids);
    });
    await settle();
    const list = screen.getByRole("list", { name: "Items to move" });
    expect(list.querySelectorAll("li")).toHaveLength(7); // 6 and "and 4 more…"
    fireEvent.click(screen.getByRole("button", { name: "and 4 more…" }));
    expect(list.querySelectorAll("li")).toHaveLength(10);
  });

  it("lists what it leaves out, with the reason, instead of an error behind it", async () => {
    Disk.Selection.mockResolvedValue({ topIds: [2, 3] });
    Disk.PrepareTrash.mockResolvedValue([candidate(2), candidate(3, { refused: "it is a system folder" })]);
    render(<Harness />);
    act(() => {
      actions.trash([2, 3]);
    });
    await settle();
    expect(onError).not.toHaveBeenCalled();
    const left = screen.getByRole("list", { name: "Items left out" });
    expect(left.textContent).toMatch(/item3/);
    expect(left.textContent).toMatch(/it is a system folder/);
    expect(screen.getByRole("alertdialog").getAttribute("aria-labelledby")).toBeTruthy();
  });

  it("still reports a refusal when nothing is left to confirm", async () => {
    Disk.PrepareTrash.mockResolvedValue([candidate(2, { refused: "protected" })]);
    render(<Harness />);
    act(() => {
      actions.trash([2]);
    });
    await settle();
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(onError).toHaveBeenCalledWith("“item2” cannot be moved to the Trash: protected");
  });
});

describe("after the move", () => {
  it("lists every item that could not be moved, to copy", async () => {
    Disk.Selection.mockResolvedValue({ topIds: [2, 3, 4] });
    Disk.PrepareTrash.mockResolvedValue([candidate(2), candidate(3), candidate(4)]);
    Disk.Trash.mockResolvedValue([
      { id: 2, ok: true },
      { id: 3, ok: false, error: "in use" },
      { id: 4, ok: false, error: "access denied" },
    ]);
    Disk.CopyPaths.mockResolvedValue(undefined);
    render(<Harness />);
    act(() => {
      actions.trash([2, 3, 4]);
    });
    await settle();
    fireEvent.click(screen.getByRole("button", { name: "Move to Trash" }));
    await settle();

    const notice = screen.getByRole("alertdialog");
    expect(notice.textContent).toMatch(/2 items could not be moved/);
    expect(notice.textContent).toMatch(/The other 1 was moved/);
    const list = screen.getByRole("list", { name: "Items not moved" });
    expect(list.textContent).toMatch(/item3.*in use/);
    expect(list.textContent).toMatch(/item4.*access denied/);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Close" }));
    fireEvent.click(screen.getByRole("button", { name: "Copy paths" }));
    expect(Disk.CopyPaths).toHaveBeenCalledWith(1, [3, 4]);
    expect(onTrashed).toHaveBeenCalledWith([expect.objectContaining({ id: 2 })]);
  });

  it("says what was moved in a note that goes by itself", async () => {
    vi.useFakeTimers();
    try {
      Disk.Selection.mockResolvedValue({ topIds: [2, 3] });
      Disk.PrepareTrash.mockResolvedValue([candidate(2), candidate(3)]);
      Disk.Trash.mockResolvedValue([
        { id: 2, ok: true },
        { id: 3, ok: true },
      ]);
      render(<Harness />);
      act(() => {
        actions.trash([2, 3]);
      });
      await settle();
      fireEvent.click(screen.getByRole("button", { name: "Move to Trash" }));
      await settle();
      expect(screen.getByRole("group", { name: "Note" }).textContent).toBe("Moved 2 items (200 B) to the Trash");
      act(() => {
        vi.advanceTimersByTime(5000);
      });
      expect(screen.queryByRole("group", { name: "Note" })).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("is busy while the confirmation is prepared", async () => {
    const prep = deferred<TrashCandidate[]>();
    Disk.PrepareTrash.mockReturnValue(prep.promise);
    render(<Harness />);
    expect(latest.current?.preparing).toBe(false);
    act(() => {
      actions.trash([2]);
    });
    expect(latest.current?.preparing).toBe(true);
    prep.resolve([candidate(2)]);
    await settle();
    expect(latest.current?.preparing).toBe(false);
  });
});

describe("notCountedReasons", () => {
  const none = { unscanned: false, unreadable: false, denied: false, cloud: false, excluded: false };
  it("names each reason once, in a fixed order", () => {
    expect(notCountedReasons([])).toEqual([]);
    expect(notCountedReasons([{ ...none }])).toEqual([]);
    expect(
      notCountedReasons([
        { ...none, excluded: true },
        { ...none, unreadable: true, denied: true },
        { ...none, cloud: true, unscanned: true },
      ]),
    ).toEqual([
      "the scan was stopped before all of it was read",
      "folders kept only in the cloud were not read, so as not to download them",
      "folders excluded from scans (Settings) were not read",
      "some folders could not be read (access denied)",
    ]);
  });
});
