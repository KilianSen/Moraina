// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Selection } from "../lib/selection";

const Disk = vi.hoisted(() => ({ Search: vi.fn() }));
vi.mock("../lib/api", async () => ({
  Disk,
  isMac: false,
  sizeOf: (x: { size: number; alloc: number }, mode: string) => (mode === "alloc" ? x.alloc : x.size),
  Safety: (await import("../../bindings/moraina/internal/patterns/models")).Safety,
}));

import { Search } from "./Search";

const sel = { ids: new Set<number>(), multi: false, cursor: 0 } as unknown as Selection;

function view(paused: boolean, tick = 0, inFolder = false) {
  return (
    <Search
      generation={1}
      rootId={1}
      rootPath="C:\root"
      focusId={7}
      inFolder={inFolder}
      mode="size"
      showHidden={false}
      tick={tick}
      query="*.iso"
      onQuery={vi.fn()}
      onLeave={vi.fn()}
      inputId="search-input"
      rules={[]}
      sel={sel}
      onOpen={vi.fn()}
      onContextMenu={vi.fn()}
      onTrash={vi.fn()}
      resultsId="results"
      paused={paused}
    />
  );
}

const settle = () => act(() => Promise.resolve());

beforeEach(() => {
  Disk.Search.mockReset();
});
afterEach(cleanup);

describe("Search", () => {
  it("searches nothing while its tab is in the background, and catches up when shown", async () => {
    Disk.Search.mockResolvedValue({
      items: [],
      terms: [],
      total: 0,
      size: 0,
      alloc: 0,
      skippedHidden: 0,
      elapsedMs: 1,
    });
    const { rerender } = render(view(true));
    await settle();
    rerender(view(true, 1)); // the scan refreshed meanwhile
    await settle();
    expect(Disk.Search).not.toHaveBeenCalled();

    rerender(view(false, 1));
    await settle();
    expect(Disk.Search).toHaveBeenCalledTimes(1);
  });

  it("says why a search failed", async () => {
    Disk.Search.mockRejectedValue(new Error("the scan was closed"));
    render(view(false));
    await settle();
    await settle();
    expect(screen.getByRole("alert").textContent).toBe("Could not search: the scan was closed");
  });

  it("does not report a search a newer one cancelled", async () => {
    Disk.Search.mockRejectedValue(new Error("context canceled"));
    render(view(false));
    await settle();
    await settle();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("searches the whole scan, or only the folder of the breadcrumbs", async () => {
    Disk.Search.mockResolvedValue({
      items: [],
      terms: [],
      total: 0,
      size: 0,
      alloc: 0,
      skippedHidden: 0,
      elapsedMs: 1,
    });
    const { rerender } = render(view(false));
    await settle();
    await act(() => new Promise((r) => setTimeout(r, 200)));
    expect(Disk.Search).toHaveBeenLastCalledWith(1, expect.objectContaining({ scope: 1 }));
    rerender(view(false, 0, true));
    await settle();
    expect(Disk.Search).toHaveBeenLastCalledWith(1, expect.objectContaining({ scope: 7 }));
  });

  it("has its search field in the view; × goes back to where the search came from", async () => {
    Disk.Search.mockResolvedValue({
      items: [],
      terms: [],
      total: 0,
      size: 0,
      alloc: 0,
      skippedHidden: 0,
      elapsedMs: 1,
    });
    const onLeave = vi.fn();
    render(
      <Search
        generation={1}
        rootId={1}
        rootPath="C:\root"
        focusId={1}
        inFolder={false}
        mode="size"
        showHidden={false}
        tick={0}
        query="*.iso"
        onQuery={vi.fn()}
        onLeave={onLeave}
        inputId="the-input"
        rules={[]}
        sel={sel}
        onOpen={vi.fn()}
        onContextMenu={vi.fn()}
        onTrash={vi.fn()}
        resultsId="results"
      />,
    );
    await settle();
    expect(screen.getByRole("searchbox").id).toBe("the-input");
    fireEvent.click(screen.getByRole("button", { name: "Clear the search" }));
    expect(onLeave).toHaveBeenCalledTimes(1);
  });
});
