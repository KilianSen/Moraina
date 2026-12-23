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

function bar(onNew = vi.fn(), onMode = vi.fn()) {
  return render(
    <Toolbar
      volumes={[]}
      rootPath={null}
      mode="size"
      onMode={onMode}
      onRefreshVolumes={vi.fn()}
      onScan={vi.fn()}
      onPickFolder={vi.fn()}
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
    // The tab's controls are not in the title bar; what applies to every tab is.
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
});
