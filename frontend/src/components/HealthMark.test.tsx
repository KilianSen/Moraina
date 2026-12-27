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

import { type DriveVerdict, type Volume, VerdictLevel } from "../lib/api";
import { Toolbar, Welcome } from "./Chrome";

afterEach(cleanup);

const GB = 1024 ** 3;
const vol = (path: string, label: string): Volume => ({
  path,
  label,
  fs: "NTFS",
  network: false,
  total: 1000 * GB,
  free: 400 * GB,
  available: true,
  reason: "",
});
const VOLUMES = [vol("C:\\", "Windows"), vol("D:\\", "Data"), vol("E:\\", "Media"), vol("G:\\", "Stick")];

const verdict = (
  id: string,
  volumes: string[],
  level: VerdictLevel,
  reason = "",
  staleAt = 0,
  asleep = false,
): DriveVerdict => ({
  id,
  device: `\\\\.\\PhysicalDrive${id}`,
  name: `Drive ${id}`,
  volumes,
  verdict: {
    level: level,
    summary: "",
    reasons: reason ? [{ level: level, text: reason }] : [],
    staleAt,
  },
  asleep,
  readAt: 1,
});

const KNOWN = [
  verdict("0", ["C:\\"], VerdictLevel.VerdictGood),
  verdict("1", ["D:\\"], VerdictLevel.VerdictReplace, "4 sectors are waiting to be remapped"),
  verdict("2", ["E:\\"], VerdictLevel.VerdictWatch, "85% of its rated endurance is used", 1000, true),
  verdict("4", ["G:\\"], VerdictLevel.VerdictUnknown),
];

function toolbar(known: DriveVerdict[], onHealth = vi.fn(), onScan = vi.fn()) {
  render(
    <Toolbar
      volumes={VOLUMES}
      rootPath={null}
      mode="size"
      onMode={vi.fn()}
      onRefreshVolumes={vi.fn()}
      onScan={onScan}
      onPickFolder={vi.fn()}
      onSettings={vi.fn()}
      knownHealth={known}
      onHealth={onHealth}
      tabs={null}
    />,
  );
  return { onHealth, onScan };
}

describe("the Drives menu's health marks", () => {
  it("badges the Drives button with the drives that need attention", () => {
    toolbar(KNOWN);
    const button = screen.getByRole("button", { name: /^Drives/ });
    expect(button.getAttribute("aria-label")).toBe("Drives — Drive health: Data (D:) Replace soon, Media (E:) Watch");
    expect(screen.getByTestId("drives-health-badge").className).toContain("bg-danger");
  });

  it("is amber with drives to watch only, and absent when all is well", () => {
    toolbar([verdict("2", ["E:\\"], VerdictLevel.VerdictWatch)]);
    expect(screen.getByTestId("drives-health-badge").className).toContain("bg-warn");
    cleanup();
    toolbar([verdict("0", ["C:\\"], VerdictLevel.VerdictGood)]);
    expect(screen.queryByTestId("drives-health-badge")).toBeNull();
    expect(screen.getByRole("button", { name: /^Drives/ }).getAttribute("aria-label") ?? "").not.toMatch(/health/i);
  });

  it("marks each drive whose health is known, and opens Drive health at it without scanning", () => {
    const { onHealth, onScan } = toolbar(KNOWN);
    fireEvent.click(screen.getByRole("button", { name: /^Drives/ }));
    const menu = screen.getByRole("menu");
    const marks = within(menu)
      .getAllByRole("menuitem", { name: /Health:/ })
      .map((m) => m.getAttribute("aria-label"));
    expect(marks).toEqual([
      "Windows (C:) — Health: Good. Show the drive’s health",
      "Data (D:) — Health: Replace soon — 4 sectors are waiting to be remapped. Show the drive’s health",
      expect.stringMatching(/^Media \(E:\) — Health: Watch — 85% .* \(last known, read .* ago, the disk was asleep\)/),
    ]);
    // The verdict's word is in the row of a drive that needs attention.
    expect(within(menu).getByRole("menuitem", { name: /^Data \(D:\) · Replace soon/ })).toBeTruthy();
    fireEvent.click(within(menu).getByRole("menuitem", { name: /^Data \(D:\) — Health/ }));
    expect(onHealth).toHaveBeenCalledWith("1");
    expect(onScan).not.toHaveBeenCalled();
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("moves through the rows and their marks with the arrow keys", () => {
    toolbar(KNOWN);
    fireEvent.click(screen.getByRole("button", { name: /^Drives/ }));
    const first = screen.getByRole("menuitem", { name: /^Windows \(C:\) [^—]/ });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(first, { key: "ArrowDown" });
    expect(document.activeElement?.getAttribute("aria-label")).toMatch(/^Windows \(C:\) — Health: Good/);
  });

  it("shows nothing without known verdicts", () => {
    toolbar([]);
    fireEvent.click(screen.getByRole("button", { name: /^Drives/ }));
    expect(screen.queryAllByRole("menuitem", { name: /Health:/ })).toHaveLength(0);
  });
});

describe("the start screen's health marks", () => {
  it("shows the verdict on each card, as a button of its own beside scanning", () => {
    const onScan = vi.fn();
    const onHealth = vi.fn();
    render(
      <Welcome
        volumes={VOLUMES}
        onScan={onScan}
        onRefresh={vi.fn()}
        onPickFolder={vi.fn()}
        knownHealth={KNOWN}
        onHealth={onHealth}
      />,
    );
    const mark = screen.getByRole("button", { name: /^Data \(D:\) — Health: Replace soon/ });
    expect(mark.textContent).toBe("Replace soon");
    // A good drive gets a quiet check without a word; an unknown one nothing.
    expect(screen.getByRole("button", { name: /^Windows \(C:\) — Health: Good/ }).textContent).toBe("");
    expect(screen.queryByRole("button", { name: /^Stick \(G:\) — Health/ })).toBeNull();
    fireEvent.click(mark);
    expect(onHealth).toHaveBeenCalledWith("1");
    expect(onScan).not.toHaveBeenCalled();
    // The card's own button scans, described by its size line.
    const card = screen.getByRole("button", { name: "Data (D:)" });
    expect(card.getAttribute("aria-describedby")).toBeTruthy();
    fireEvent.click(card);
    expect(onScan).toHaveBeenCalledWith("D:\\");
  });
});
