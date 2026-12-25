// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
  CancellablePromise: Promise,
  Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
  Window: { SetTitle: () => Promise.resolve(), IsMaximised: () => Promise.resolve(false) },
  Events: { On: () => () => undefined },
}));

import { Toolbar } from "./Chrome";
import { TabStrip } from "./TabStrip";

afterEach(cleanup);

function bar(onNew = vi.fn(), onMode = vi.fn(), more: { tabCount?: number; onPickFolder?: () => void } = {}) {
  return render(
    <Toolbar
      tabCount={more.tabCount}
      volumes={[]}
      rootPath={null}
      mode="size"
      onMode={onMode}
      onRefreshVolumes={vi.fn()}
      onScan={vi.fn()}
      onPickFolder={more.onPickFolder ?? vi.fn()}
      onSettings={vi.fn()}
      tabs={
        <TabStrip
          tabs={[{ key: 0, label: "New tab", title: "New tab", kind: "new", busy: false }]}
          activeKey={0}
          memory={0}
          onSelect={vi.fn()}
          onClose={vi.fn()}
          onNew={onNew}
        />
      }
    />,
  );
}

describe("Toolbar", () => {
  it("is the title bar with the tabs in it, an empty start tab included", () => {
    bar();
    const header = screen.getByRole("banner");
    const tabs = within(header).getByRole("tablist", { name: "Open scans" });
    const tab = within(tabs).getByRole("tab", { name: "New tab" });
    expect(tab.getAttribute("aria-selected")).toBe("true");
    // What applies to every tab is in a group of its own; the tab shown puts
    // its own controls in the title bar itself (ScanView), none here.
    const global = within(header).getByRole("group", { name: "All tabs" });
    expect(within(global).getByRole("button", { name: /Drives/ })).toBeTruthy();
    expect(within(global).getByRole("radiogroup", { name: "Sizes" })).toBeTruthy();
    expect(within(global).getByRole("button", { name: "Settings" })).toBeTruthy();
    expect(within(header).queryByRole("button", { name: /Rescan|Scans/ })).toBeNull();
    expect(within(header).queryByRole("searchbox")).toBeNull();
  });

  it("opens a new tab and switches the size mode", () => {
    const onNew = vi.fn();
    const onMode = vi.fn();
    bar(onNew, onMode);
    fireEvent.click(screen.getByRole("button", { name: "New tab" }));
    expect(onNew).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("radio", { name: "On disk" }));
    expect(onMode).toHaveBeenCalledWith("alloc");
  });

  it("leaves room for the tab shown's location", () => {
    const onPickFolder = vi.fn();
    const view = bar(vi.fn(), vi.fn(), { onPickFolder });
    // The place ScanView puts the location in: after the tabs, before the global controls.
    const header = screen.getByRole("banner");
    const strip = header.querySelector("[data-tab-strip]");
    const global = within(header).getByRole("group", { name: "All tabs" });
    expect(strip?.nextElementSibling?.nextElementSibling).toBe(global);
    view.unmount();
  });

  it("folds the folder button into the drives menu when many tabs leave no room for it", () => {
    const width = window.innerWidth;
    Object.defineProperty(window, "innerWidth", { value: 1600, configurable: true });
    try {
      const onPickFolder = vi.fn();
      const wide = bar(vi.fn(), vi.fn(), { tabCount: 1, onPickFolder });
      expect(screen.getByRole("button", { name: /Folder…/ })).toBeTruthy();
      wide.unmount();

      bar(vi.fn(), vi.fn(), { tabCount: 8, onPickFolder });
      expect(screen.queryByRole("button", { name: /Folder…/ })).toBeNull();
      const drives = screen.getByRole("button", { name: "Drives" });
      expect(drives.getAttribute("title")).toMatch(/Scan a drive or a folder/);
      fireEvent.click(drives);
      fireEvent.click(screen.getByRole("menuitem", { name: /Choose a folder/ }), { ctrlKey: true });
      expect(onPickFolder).toHaveBeenCalledWith(true);
    } finally {
      Object.defineProperty(window, "innerWidth", { value: width, configurable: true });
    }
  });
});
