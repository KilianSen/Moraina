// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// Every binding call answers null; the app shows its welcome screen.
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
    Clipboard: { SetText: () => Promise.resolve() },
    Window: stub(),
    System: stub(),
    Browser: stub(),
    Application: stub(),
    Events: { On: () => () => undefined, Emit: () => Promise.resolve() },
  };
});
vi.mock("./lib/api", async (importOriginal) => {
  const real = await importOriginal<Record<string, unknown>>();
  const Disk = new Proxy({}, { get: () => () => Promise.resolve(null) });
  return { ...real, Disk };
});

import App from "./App";

beforeEach(() => {
  localStorage.clear();
});
afterEach(cleanup);

const settle = async () => {
  for (let i = 0; i < 4; i++) {
    await act(() => Promise.resolve());
  }
};

describe("App focus on tab changes", () => {
  it("leaves the focus alone when a tab opens without a close or switch asking for it", async () => {
    render(<App />);
    await settle();
    (document.activeElement as HTMLElement | null)?.blur();
    expect(document.activeElement).toBe(document.body);
    // A new tab (as a drop or a scan started from the palette opens one).
    fireEvent.keyDown(window, { key: "t", ctrlKey: true });
    await settle();
    expect(screen.getAllByRole("tabpanel", { hidden: true })).toHaveLength(2);
    expect(document.activeElement).toBe(document.body);
  });

  it("moves the focus into a new tab when it was in the tab that goes inert", async () => {
    render(<App />);
    await settle();
    const first = screen.getAllByRole("tabpanel", { hidden: true })[0];
    first?.querySelector<HTMLElement>("button:not(:disabled)")?.focus();
    expect(first?.contains(document.activeElement)).toBe(true);
    fireEvent.keyDown(window, { key: "t", ctrlKey: true });
    await settle();
    const second = screen.getAllByRole("tabpanel", { hidden: true })[1];
    expect(second?.contains(document.activeElement)).toBe(true);
  });

  it("moves the focus into the tab switched to when it was in the tab left behind", async () => {
    render(<App />);
    await settle();
    fireEvent.keyDown(window, { key: "t", ctrlKey: true });
    await settle();
    const panels = screen.getAllByRole("tabpanel", { hidden: true });
    const second = panels[1]?.querySelector<HTMLElement>("button:not(:disabled)");
    second?.focus();
    expect(document.activeElement).toBe(second);
    fireEvent.keyDown(window, { key: "Tab", ctrlKey: true });
    await settle();
    expect(panels[0]?.contains(document.activeElement)).toBe(true);
  });
});

describe("App tab shortcuts", () => {
  it("picks a tab with Ctrl+digit by the key's place, as the digit row types other characters on AZERTY", async () => {
    render(<App />);
    await settle();
    fireEvent.keyDown(window, { key: "t", ctrlKey: true });
    await settle();
    const selected = () => screen.getAllByRole("tab").findIndex((t) => t.getAttribute("aria-selected") === "true");
    expect(selected()).toBe(1);
    // Ctrl+1 on a French keyboard: the key types "&".
    fireEvent.keyDown(window, { key: "&", code: "Digit1", ctrlKey: true });
    await settle();
    expect(selected()).toBe(0);
    fireEvent.keyDown(window, { key: "_", code: "Digit8", ctrlKey: true });
    fireEvent.keyDown(window, { key: "ç", code: "Digit9", ctrlKey: true });
    await settle();
    expect(selected()).toBe(1);
  });
});

describe("App command palette", () => {
  it("opens a dialog picked in the palette with the app behind it locked and the focus in it", async () => {
    const view = render(<App />);
    await settle();
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    await settle();
    fireEvent.click(screen.getByRole("option", { name: /Keyboard shortcuts/ }));
    const dialog = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull();
    });
    await settle();
    // The app behind the new dialog stays inert, and the focus stays in the dialog.
    expect(view.container.closest("[inert]")).not.toBeNull();
    expect(dialog.contains(document.activeElement)).toBe(true);
  });
});
