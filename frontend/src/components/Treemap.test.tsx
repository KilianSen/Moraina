// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TMNode } from "../lib/api";

// No backend: every binding call answers null.
vi.mock("@wailsio/runtime", () => {
  const stub = (): unknown =>
    new Proxy(() => Promise.resolve(null), {
      get: (_t, k) => (k === "then" ? undefined : stub()),
      apply: () => Promise.resolve(null),
    });
  return {
    Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
    CancellablePromise: Promise,
    Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
    Window: stub(),
    System: stub(),
    Browser: stub(),
    Events: { On: () => () => undefined, Emit: () => Promise.resolve() },
  };
});
// A map of 400 × 300 (happy-dom lays nothing out).
vi.mock("../lib/hooks", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useSize: () => [() => undefined, { width: 400, height: 300 }],
  useThrottled: <T,>(v: T) => v,
}));

import { Treemap } from "./Treemap";

afterEach(cleanup);

/** A folder of two files: the bigger one fills the left of the map. */
const folder = (big: number, small: number): TMNode => ({
  id: 1,
  name: "C:\\",
  v: 300,
  dir: true,
  c: [
    { id: big, name: `file${big}`, v: 200 },
    { id: small, name: `file${small}`, v: 100 },
  ],
});

const props = {
  selectedId: 1,
  onSelect: vi.fn(),
  onOpen: vi.fn(),
  onContextMenu: vi.fn(),
  units: "binary" as const,
};

describe("Treemap", () => {
  it("moves the selected tile to the trash on Delete and Cmd+Backspace, not on Backspace", () => {
    const onTrash = vi.fn();
    render(<Treemap {...props} data={folder(2, 3)} selectedId={2} onTrash={onTrash} />);
    const map = screen.getByRole("application", { name: /Selected: file2/ });
    expect(map.getAttribute("aria-roledescription")).toBe("treemap");
    fireEvent.keyDown(map, { key: "Backspace" });
    expect(onTrash).not.toHaveBeenCalled();
    fireEvent.keyDown(map, { key: "Delete" });
    fireEvent.keyDown(map, { key: "Backspace", metaKey: true });
    expect(onTrash.mock.calls).toEqual([[2], [2]]);
  });

  it("tells the tree about the tile under a still mouse once a refresh moves the tiles", async () => {
    const onHover = vi.fn();
    const view = render(<Treemap {...props} data={folder(2, 3)} onHover={onHover} />);
    const map = screen.getByRole("application");
    fireEvent.mouseMove(map, { clientX: 20, clientY: 20 });
    expect(onHover).toHaveBeenLastCalledWith(2);
    // A live refresh: the other file is the big one now, under the mouse.
    view.rerender(<Treemap {...props} data={folder(3, 2)} onHover={onHover} />);
    await waitFor(() => {
      expect(onHover).toHaveBeenLastCalledWith(3);
    });
  });
});
