// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ShortcutsDialog } from "./ShortcutsDialog";
import { shortcutGroups } from "../lib/shortcuts";

afterEach(cleanup);

describe("ShortcutsDialog", () => {
  it("lists the shortcuts and closes on Escape", () => {
    const onClose = vi.fn();
    render(<ShortcutsDialog onClose={onClose} />);
    const dialog = screen.getByRole("dialog", { name: "Keyboard shortcuts" });
    expect(dialog.textContent).toMatch(/New tab/);
    expect(dialog.textContent).toMatch(/Up one level/);
    expect(screen.getByRole("region", { name: "The selected item" })).toBeTruthy();
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("writes the command key the platform's way", () => {
    const keys = (mac: boolean) => shortcutGroups(mac).flatMap((g) => g.items.flatMap((i) => i.keys));
    expect(keys(true)).toContain("⌘T");
    expect(keys(true)).toContain("⌘↑");
    expect(keys(false)).toContain("Ctrl+T");
    expect(keys(false)).toContain("Alt+↑");
    // The view shortcuts: Option on macOS.
    expect(keys(true)).toContain("⌥1 … ⌥9");
    expect(keys(false)).toContain("Alt+1 … Alt+9");
    // Switching tabs takes Ctrl on macOS too, as in browsers.
    expect(keys(true)).toContain("Ctrl+Tab");
    // Undo of the note's action (Toast): Cmd+Z on macOS, Ctrl+Z elsewhere.
    expect(keys(true)).toContain("⌘Z");
    expect(keys(false)).toContain("Ctrl+Z");
  });
});
