// @vitest-environment happy-dom
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
  CancellablePromise: Promise,
  Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
  Events: { On: () => () => undefined },
}));

import type { SelectionInfo } from "../../bindings/diskvis/internal/scan/models";
import { ANNOUNCE_DELAY, SelectionBar } from "./SelectionBar";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function bar(count: number, info?: SelectionInfo) {
  return (
    <SelectionBar
      count={count}
      info={info}
      mode="size"
      scanning={false}
      onTrash={vi.fn()}
      onCopyPaths={vi.fn()}
      onReveal={vi.fn()}
      onClear={vi.fn()}
    />
  );
}

const info = (count: number) => ({ count, top: count, size: 2048, alloc: 4096 }) as unknown as SelectionInfo;

describe("SelectionBar", () => {
  it("announces the selection once it settles, not at every step", () => {
    const { rerender } = render(bar(2));
    const status = screen.getByRole("status");
    // The visible totals are not a live region.
    expect(screen.getByRole("region", { name: "Selection" }).querySelectorAll("[aria-live]")).toHaveLength(0);
    expect(status.textContent).toBe("");
    for (const n of [3, 4, 5]) {
      act(() => {
        vi.advanceTimersByTime(ANNOUNCE_DELAY / 3);
      });
      rerender(bar(n));
    }
    expect(status.textContent).toBe("");
    rerender(bar(5, info(5)));
    act(() => {
      vi.advanceTimersByTime(ANNOUNCE_DELAY);
    });
    expect(status.textContent).toBe("5 items, 2.00 KiB selected");
  });
});
