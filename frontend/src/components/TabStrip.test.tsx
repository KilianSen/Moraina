// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const platform = vi.hoisted(() => ({ mac: false }));
vi.mock("../lib/api", () => ({
  get isMac() {
    return platform.mac;
  },
}));

import { type TabItem, TabStrip } from "./TabStrip";

afterEach(() => {
  cleanup();
  platform.mac = false;
});

const TABS: TabItem[] = [0, 1, 2, 3, 4, 5].map((key) => ({
  key,
  label: `Disk ${key}`,
  title: `Disk ${key}`,
  kind: "drive",
  busy: false,
}));

function strip(onClose = vi.fn(), activeKey = 0) {
  render(
    <TabStrip tabs={TABS} activeKey={activeKey} memory={0} onSelect={vi.fn()} onClose={onClose} onNew={vi.fn()} />,
  );
  return screen.getByRole("tablist", { name: "Open scans" });
}

/** Makes the strip overflow: 600 px of tabs in 300. */
function overflow(list: HTMLElement) {
  Object.defineProperty(list, "scrollWidth", { configurable: true, value: 600 });
  Object.defineProperty(list, "clientWidth", { configurable: true, value: 300 });
}

describe("TabStrip", () => {
  it("holds only tabs in the tab list; the mouse-only close buttons are hidden and never take focus", () => {
    const onClose = vi.fn();
    const list = strip(onClose);
    expect(within(list).getAllByRole("tab")).toHaveLength(TABS.length);
    expect(within(list).queryAllByRole("button")).toHaveLength(0);
    const close = list.querySelectorAll<HTMLButtonElement>("[data-close-tab]");
    expect(close).toHaveLength(TABS.length);
    const x = close[2];
    if (!x) {
      throw new Error("no close button");
    }
    expect(x.getAttribute("aria-hidden")).toBe("true");
    expect(x.tabIndex).toBe(-1);
    // mousedown's default (focusing the button) is prevented.
    expect(fireEvent.mouseDown(x)).toBe(false);
    fireEvent.click(x);
    expect(onClose).toHaveBeenCalledWith(2);
  });

  it("closes the focused tab with Delete, and on a Mac also with Backspace", () => {
    const onClose = vi.fn();
    strip(onClose, 1);
    const tab = screen.getByRole("tab", { name: /Disk 1/ });
    fireEvent.keyDown(tab, { key: "Backspace" });
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(tab, { key: "Delete" });
    expect(onClose).toHaveBeenCalledWith(1);
    cleanup();

    platform.mac = true;
    const onMacClose = vi.fn();
    strip(onMacClose, 3);
    fireEvent.keyDown(screen.getByRole("tab", { name: /Disk 3/ }), { key: "Backspace" });
    expect(onMacClose).toHaveBeenCalledWith(3);
    // ⌘⌫ and other chords are not a plain close.
    fireEvent.keyDown(screen.getByRole("tab", { name: /Disk 3/ }), { key: "Backspace", metaKey: true });
    expect(onMacClose).toHaveBeenCalledTimes(1);
  });

  it("scrolls sideways with the mouse wheel when the tabs overflow", () => {
    const list = strip();
    fireEvent.wheel(list, { deltaY: 120 });
    expect(list.scrollLeft).toBe(0); // nothing to scroll yet
    overflow(list);
    fireEvent.wheel(list, { deltaY: 120 });
    expect(list.scrollLeft).toBe(120);
  });

  it("shows scroll buttons and fades at the edges that clip tabs", () => {
    const list = strip();
    expect(screen.queryByRole("button", { name: /Scroll tabs/ })).toBeNull();
    expect(list.style.maskImage).toBe("");
    overflow(list);
    fireEvent.scroll(list);
    expect(screen.getByRole("button", { name: "Scroll tabs right" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Scroll tabs left" })).toBeNull();
    expect(list.style.maskImage).toContain("transparent 100%");

    list.scrollLeft = 150;
    fireEvent.scroll(list);
    expect(screen.getByRole("button", { name: "Scroll tabs left" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Scroll tabs right" })).toBeTruthy();
    expect(list.style.maskImage).toContain("transparent 0");
    // The scroll buttons stay out of the tab list and the Tab order.
    expect(within(list).queryAllByRole("button")).toHaveLength(0);
    expect(screen.getByRole("button", { name: "Scroll tabs left" }).tabIndex).toBe(-1);
  });
});
