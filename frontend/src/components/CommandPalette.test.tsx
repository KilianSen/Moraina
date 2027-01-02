// @vitest-environment happy-dom
import { useState } from "react";
import { AnimatePresence } from "motion/react";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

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

import { CommandPalette } from "./CommandPalette";
import { Theme } from "../lib/settings";

afterEach(cleanup);

/** The app around the palette: a search box a command focuses, as ScanView's does. */
function Host({
  onCommand,
  canRescan = true,
  onOpenFile = vi.fn(),
}: {
  onCommand: (cmd: string) => void;
  canRescan?: boolean;
  onOpenFile?: (newTab: boolean) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <main>
        <button
          onClick={() => {
            setOpen(true);
          }}
        >
          open palette
        </button>
        <input aria-label="Search this scan" />
      </main>
      <AnimatePresence>
        {open && (
          <CommandPalette
            key="palette"
            volumes={[]}
            recentScans={[]}
            hasScan
            canRescan={canRescan}
            mode="size"
            theme={Theme.ThemeSystem}
            onScan={vi.fn()}
            onPickFolder={vi.fn()}
            onOpenFile={onOpenFile}
            onOpenRecent={vi.fn()}
            onNewTab={vi.fn()}
            onScanCommand={onCommand}
            onMode={vi.fn()}
            onTheme={vi.fn()}
            onHistory={vi.fn()}
            onHealth={vi.fn()}
            onSettings={vi.fn()}
            onShortcuts={vi.fn()}
            onClose={() => {
              setOpen(false);
            }}
          />
        )}
      </AnimatePresence>
    </>
  );
}

describe("CommandPalette", () => {
  it("runs a command once it is gone, so the focus the command moves stays put", async () => {
    let appUsable: boolean | null = null;
    const onCommand = vi.fn((cmd: string) => {
      if (cmd === "view:search") {
        appUsable = screen.getByRole("main", { hidden: true }).closest("[inert]") === null;
        screen.getByRole("textbox", { name: "Search this scan", hidden: true }).focus();
      }
    });
    render(<Host onCommand={onCommand} />);
    const opener = screen.getByRole("button", { name: "open palette" });
    opener.focus();
    fireEvent.click(opener);
    fireEvent.click(screen.getByRole("option", { name: /Search this scan/ }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull();
    });
    expect(onCommand).toHaveBeenCalledWith("view:search");
    expect(appUsable).toBe(true);
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "Search this scan" }));
  });

  it("writes the view shortcuts for the platform", () => {
    render(<Host onCommand={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: "open palette" }));
    // Not macOS here: Alt+1 (⌥1 on macOS, from lib/platform).
    expect(screen.getByRole("option", { name: /View: Treemap/ }).textContent).toContain("Alt+1");
  });

  it("keeps the focus in the search field and runs the highlighted command, which it names", () => {
    const onCommand = vi.fn();
    render(<Host onCommand={onCommand} />);
    fireEvent.click(screen.getByRole("button", { name: "open palette" }));
    const input = screen.getByRole("combobox", { name: "Command palette search" });
    expect(document.activeElement).toBe(input);
    expect(input.getAttribute("aria-expanded")).toBe("true");
    const list = screen.getByRole("listbox", { name: "Commands" });
    expect(input.getAttribute("aria-controls")).toBe(list.id);
    // The options are no Tab stops: Tab cannot move the focus off the field
    // onto an option that Enter would then not run.
    for (const option of screen.getAllByRole("option")) {
      expect(option.tabIndex).toBe(-1);
      expect(option.id).not.toBe("");
    }
    const highlighted = () => document.getElementById(input.getAttribute("aria-activedescendant") ?? "");
    expect(highlighted()?.textContent).toContain("Rescan current folder");
    expect(highlighted()?.getAttribute("aria-selected")).toBe("true");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(highlighted()?.textContent).toContain("Search this scan");
    // The group headings name groups of options, outside the options themselves.
    expect(screen.getByRole("group", { name: "Active scan" }).contains(highlighted())).toBe(true);
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onCommand).not.toHaveBeenCalled(); // runs once the palette is gone
  });

  it("keeps the highlighted command when the list changes under it", async () => {
    const onCommand = vi.fn();
    const view = render(<Host onCommand={onCommand} canRescan={false} />);
    fireEvent.click(screen.getByRole("button", { name: "open palette" }));
    const input = screen.getByRole("combobox", { name: "Command palette search" });
    // Search this scan, Up one level, View: Treemap.
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "ArrowDown" });
    // The scan finishes: "Rescan current folder" comes first.
    view.rerender(<Host onCommand={onCommand} canRescan />);
    expect(screen.getByRole("option", { selected: true }).textContent).toContain("View: Treemap");
    fireEvent.keyDown(input, { key: "Enter" });
    await waitFor(() => {
      expect(onCommand).toHaveBeenCalledWith("view:map");
    });
  });

  it("closes on Ctrl+K, the key that opened it", async () => {
    render(<Host onCommand={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: "open palette" }));
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "k", ctrlKey: true });
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull();
    });
  });

  it("opens a saved scan once the palette is gone", async () => {
    const onOpenFile = vi.fn();
    render(<Host onCommand={vi.fn()} onOpenFile={onOpenFile} />);
    fireEvent.click(screen.getByRole("button", { name: "open palette" }));
    fireEvent.click(screen.getByRole("option", { name: /Open saved scan/ }));
    await waitFor(() => {
      expect(onOpenFile).toHaveBeenCalledWith(false);
    });
  });
});
