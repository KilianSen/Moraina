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
function Host({ onCommand }: { onCommand: (cmd: string) => void }) {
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
            canRescan
            mode="size"
            theme={Theme.ThemeSystem}
            onScan={vi.fn()}
            onPickFolder={vi.fn()}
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
});
