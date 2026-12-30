// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LiveState, type LiveStatus } from "../../bindings/moraina/internal/app/models";

vi.mock("../lib/api", async () => ({
  LiveState: (await import("../../bindings/moraina/internal/app/models")).LiveState,
}));

import { LiveIndicator } from "./LiveIndicator";

afterEach(cleanup);

const status = (state: LiveState) => ({ state }) as LiveStatus;

describe("LiveIndicator", () => {
  it("offers to turn live refresh on in Settings while it is off", () => {
    const onOpenSettings = vi.fn();
    render(<LiveIndicator live={status(LiveState.LiveOff)} onOpenSettings={onOpenSettings} />);
    const pill = screen.getByRole("button", { name: /Live refresh is off/ });
    expect(pill.getAttribute("aria-haspopup")).toBe("menu");
    fireEvent.click(pill);
    fireEvent.click(screen.getByRole("menuitem", { name: /Turn on live refresh/ }));
    expect(onOpenSettings).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("offers to rescan once watching was stopped", () => {
    const onRescan = vi.fn();
    render(<LiveIndicator live={status(LiveState.LiveStopped)} onRescan={onRescan} />);
    fireEvent.click(screen.getByRole("button", { name: /Watching was stopped/ }));
    fireEvent.click(screen.getByRole("menuitem", { name: /Rescan to resume/ }));
    expect(onRescan).toHaveBeenCalledTimes(1);
  });

  it("offers to stop watching while live, and closes its menu on Escape", () => {
    const onStopWatching = vi.fn();
    render(<LiveIndicator live={status(LiveState.LiveOn)} onStopWatching={onStopWatching} onRescan={vi.fn()} />);
    const pill = screen.getByRole("button", { name: /Live:/ });
    fireEvent.click(pill);
    const items = screen.getAllByRole("menuitem");
    expect(items.map((b) => b.textContent)).toEqual([expect.stringMatching(/^Stop watching/)]);
    fireEvent.keyDown(screen.getByRole("menuitem"), { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(pill);
    expect(onStopWatching).not.toHaveBeenCalled();
  });

  it("puts the focus back on its button once an item ran", () => {
    const onStopWatching = vi.fn();
    const view = render(
      <LiveIndicator live={status(LiveState.LiveOn)} onStopWatching={onStopWatching} onRescan={vi.fn()} />,
    );
    fireEvent.click(screen.getByRole("button", { name: /Live:/ }));
    const item = screen.getByRole("menuitem", { name: /Stop watching/ });
    item.focus();
    fireEvent.click(item);
    expect(onStopWatching).toHaveBeenCalledTimes(1);
    // Watching stopped: the pill now offers to rescan.
    view.rerender(
      <LiveIndicator live={status(LiveState.LiveStopped)} onStopWatching={onStopWatching} onRescan={vi.fn()} />,
    );
    expect(document.activeElement).toBe(screen.getByRole("button", { name: /Watching was stopped/ }));
  });

  it("is a plain status when there is nothing to do", () => {
    render(<LiveIndicator live={status(LiveState.LiveOff)} />);
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByRole("status").getAttribute("aria-label")).toMatch(/Live refresh is off/);
  });
});
