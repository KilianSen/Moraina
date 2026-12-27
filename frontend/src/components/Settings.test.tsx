// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Settings } from "../../bindings/moraina/internal/settings/models";
import type { SettingsState } from "../lib/settings";

const Disk = vi.hoisted(() => ({
  CleanupRules: vi.fn(),
  OpenRulesFile: vi.fn(),
  Volumes: vi.fn(),
  PickFolder: vi.fn(),
}));
const Integration = vi.hoisted(() => ({ Status: vi.fn() }));
const Updates = vi.hoisted(() => ({ Status: vi.fn() }));
vi.mock("../lib/api", async () => ({
  Disk,
  Integration,
  Updates,
  UpdateStatus: "update",
  Safety: (await import("../../bindings/moraina/internal/patterns/models")).Safety,
}));
vi.mock("@wailsio/runtime", () => ({ Events: { On: () => () => undefined } }));
vi.mock("../../bindings/events", () => ({ SettingsChanged: "settings" }));

import { type SectionId, SettingsSheet } from "./Settings";

const settings = (): Settings =>
  ({
    version: 1,
    scan: {
      exclude: [],
      crossFilesystems: false,
      followLinks: false,
      skipCloud: true,
      workers: 0,
      reopenLast: false,
      lastPath: "",
      live: true,
    },
    display: { theme: "system", sizeMode: "size", units: "binary", showHidden: false, density: "comfortable" },
    cleanup: { disabledRules: [], staleMonths: 6, ignored: [] },
    fileActions: { confirmSingleFile: true, protected: [] },
    elevation: { offer: "ask" },
    snapshots: { autosave: true, autosaveKeep: 10, restoreTabs: true },
    treemap: { coloring: "folder" },
    integration: {
      tray: false,
      closeToTray: false,
      historyMinutes: 60,
      alerts: true,
      alertPercent: 10,
      alertGB: 20,
      drives: [],
      healthAlerts: true,
      health: { tempHDD: 0, tempSSD: 0, wearPercent: 80, newSectors: true, verdictChange: false },
    },
    duplicates: { minSize: 1024 },
    updates: { mode: "notify" },
  }) as unknown as Settings;

function sheet(over: Partial<SettingsState> = {}, initialSection: SectionId = "scan") {
  const s = settings();
  const state = {
    settings: s,
    stored: s,
    error: null,
    update: vi.fn((change: (v: Settings) => Settings) => Promise.resolve(change(s))),
    reset: vi.fn(() => Promise.resolve(s)),
    reload: vi.fn(),
    ...over,
  } as unknown as SettingsState & { settings: Settings };
  const onClose = vi.fn();
  render(<SettingsSheet state={state} platform="windows" onClose={onClose} initialSection={initialSection} />);
  return { state, onClose };
}

const settle = () => act(() => Promise.resolve());

beforeEach(() => {
  Disk.CleanupRules.mockResolvedValue({ rules: [], errors: [], path: "", userRules: 0 });
  Disk.Volumes.mockResolvedValue([]);
  Disk.PickFolder.mockReset();
  Integration.Status.mockResolvedValue(null);
  Updates.Status.mockResolvedValue(null);
});
afterEach(cleanup);

describe("SettingsSheet", () => {
  it("asks before resetting every setting, with Cancel focused", async () => {
    const { state } = sheet();
    fireEvent.click(screen.getByRole("button", { name: /Reset to defaults/ }));
    const dialog = screen.getByRole("alertdialog");
    expect(dialog.textContent).toMatch(/cannot be undone/);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Cancel" }));
    expect(state.reset).not.toHaveBeenCalled();

    // Escape cancels the confirmation only, not the sheet.
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Escape" });
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(screen.getByRole("dialog", { name: "Settings" })).toBeTruthy();
    expect(state.reset).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: /Reset to defaults/ }));
    fireEvent.click(screen.getByRole("button", { name: "Reset" }));
    expect(state.reset).toHaveBeenCalledTimes(1);
    await settle();
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("shows an out-of-range number as an error instead of correcting it", () => {
    const { state } = sheet({}, "cleanup");
    const input = screen.getByRole("spinbutton", { name: "Months" });
    fireEvent.change(input, { target: { value: "500" } });
    expect(input.getAttribute("aria-invalid")).toBe("true");
    const error = document.getElementById(input.getAttribute("aria-describedby") ?? "");
    expect(error?.textContent).toMatch(/from 1 to 120; 6 is used meanwhile/);
    fireEvent.blur(input);
    expect((input as HTMLInputElement).value).toBe("500"); // not silently put back
    expect(state.update).not.toHaveBeenCalled();

    fireEvent.change(input, { target: { value: "12" } });
    expect(input.getAttribute("aria-invalid")).toBe("false");
    expect(input.getAttribute("aria-describedby")).toBeNull();
    expect(state.update).toHaveBeenCalledTimes(1);
  });

  it("describes switches by their description", () => {
    sheet();
    const sw = screen.getByRole("switch", { name: "Skip cloud-only folders" });
    expect(document.getElementById(sw.getAttribute("aria-describedby") ?? "")?.textContent).toMatch(/OneDrive/);
    const group = screen.getByRole("group", { name: "Folders read in parallel" });
    expect(document.getElementById(group.getAttribute("aria-describedby") ?? "")?.textContent).toMatch(/Automatic/);
  });

  it("adds a folder chosen with Browse… to the exclusions", async () => {
    Disk.PickFolder.mockResolvedValue("C:\\Temp");
    const { state } = sheet();
    fireEvent.click(screen.getByRole("button", { name: /Browse/ }));
    await settle();
    expect(state.update).toHaveBeenCalledTimes(1);
    const change = vi.mocked(state.update).mock.calls[0]?.[0] as (v: Settings) => Settings;
    expect(change(settings()).scan.exclude).toEqual(["C:\\Temp"]);
  });

  it("has disk history and alerts in a section of their own", async () => {
    sheet({}, "history");
    await settle();
    expect(screen.getByRole("tab", { name: /Disk history & alerts/, selected: true })).toBeTruthy();
    expect(screen.getByRole("radiogroup", { name: "Record the free space" })).toBeTruthy();
    expect(screen.getByRole("switch", { name: "Notify me when a drive runs low on space" })).toBeTruthy();
  });

  it("keeps the integration section for the tray, startup and context menu", async () => {
    sheet({}, "integration");
    await settle();
    expect(screen.getByRole("tab", { name: /Integration/, selected: true })).toBeTruthy();
    expect(screen.queryByRole("radiogroup", { name: "Record the free space" })).toBeNull();
  });

  it("opens the keyboard shortcuts over the sheet", () => {
    sheet();
    fireEvent.click(screen.getByRole("button", { name: /Keyboard shortcuts/ }));
    expect(screen.getByRole("dialog", { name: "Keyboard shortcuts" })).toBeTruthy();
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "Keyboard shortcuts" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "Settings" })).toBeTruthy();
  });
});
