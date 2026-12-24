// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Progress, StartupInfo } from "../lib/api";
import { Kind } from "../../bindings/moraina/internal/elevate/models";

const Disk = vi.hoisted(() => ({ Denied: vi.fn(), RescanElevatedTabs: vi.fn(), OpenFullDiskAccess: vi.fn() }));
const Clipboard = vi.hoisted(() => ({ SetText: vi.fn() }));
vi.mock("../lib/api", async () => ({
  Disk,
  Elevation: (await import("../../bindings/moraina/internal/elevate/models")).Kind,
}));
vi.mock("@wailsio/runtime", () => ({ Clipboard }));

import { ElevationBanner } from "./ElevationBanner";

const startup = (over: Partial<StartupInfo>) =>
  ({ elevation: Kind.KindAdmin, elevated: false, adminUser: true, ...over }) as StartupInfo;
const progress = (over: Partial<Progress> = {}) => ({ generation: 3, done: true, denied: 2, ...over }) as Progress;

function banner(s: StartupInfo, p: Progress, offer = true) {
  return <ElevationBanner startup={s} progress={p} rootPath="C:\" onRescan={vi.fn()} offer={offer} otherTabs={1} />;
}

const settle = () => act(() => Promise.resolve());

beforeEach(() => {
  for (const f of [...Object.values(Disk), Clipboard.SetText]) {
    f.mockReset();
  }
  Disk.Denied.mockResolvedValue({ count: 2, paths: ["C:\\System Volume Information", "C:\\Secret"] });
});
afterEach(cleanup);

describe("ElevationBanner", () => {
  it("offers to rescan as administrator, with the other tabs, and lists the folders", async () => {
    Disk.RescanElevatedTabs.mockResolvedValue(undefined);
    render(banner(startup({}), progress()));
    await settle();
    expect(screen.getByRole("status").textContent).toMatch(/2 folders could not be read: access denied/);
    expect(screen.getByRole("status").textContent).toMatch(/Your other tab reopens there too/);
    fireEvent.click(screen.getByRole("button", { name: "Which?" }));
    expect(screen.getByText("C:\\Secret")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Rescan as administrator/ }));
    expect(Disk.RescanElevatedTabs).toHaveBeenCalledWith(3);
  });

  it("shows why the rescan failed", async () => {
    Disk.RescanElevatedTabs.mockRejectedValue(new Error("The operation was canceled by the user."));
    render(banner(startup({}), progress()));
    await settle();
    fireEvent.click(screen.getByRole("button", { name: /Rescan as administrator/ }));
    await settle();
    expect(screen.getByRole("status").textContent).toMatch(/canceled by the user/);
  });

  it("offers nothing while the scan runs, without denied folders, or when turned off", async () => {
    const { rerender } = render(banner(startup({}), progress({ done: false })));
    await settle();
    expect(screen.queryByRole("status")).toBeNull();
    expect(Disk.Denied).not.toHaveBeenCalled();
    rerender(banner(startup({}), progress({ denied: 0 })));
    await settle();
    expect(screen.queryByRole("status")).toBeNull();
    rerender(banner(startup({}), progress(), false));
    await settle();
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("only states the count once already elevated", async () => {
    render(banner(startup({ elevated: true }), progress()));
    await settle();
    expect(screen.getByRole("status").textContent).toMatch(/even as administrator/);
    expect(screen.queryByRole("button", { name: /Rescan as administrator/ })).toBeNull();
  });

  it("copies the sudo command on Linux", async () => {
    Disk.Denied.mockResolvedValue({ count: 1, paths: ["/root"], command: "sudo moraina-cli scan /" });
    Clipboard.SetText.mockResolvedValue(undefined);
    render(banner(startup({ elevation: Kind.KindSudo }), progress({ denied: 1 })));
    await settle();
    fireEvent.click(screen.getByRole("button", { name: /Copy command/ }));
    await settle();
    expect(Clipboard.SetText).toHaveBeenCalledWith("sudo moraina-cli scan /");
    expect(screen.getByRole("status").textContent).toMatch(/Command copied/);
  });

  it("drops the denied list of a scan that is no longer shown", async () => {
    let answer!: (d: unknown) => void;
    Disk.Denied.mockReturnValueOnce(
      new Promise((res) => {
        answer = res;
      }),
    );
    const { rerender } = render(banner(startup({}), progress({ generation: 3 })));
    rerender(banner(startup({}), progress({ generation: 4, done: false })));
    answer({ count: 5, paths: [] });
    await settle();
    expect(screen.queryByRole("status")).toBeNull();
  });
});
