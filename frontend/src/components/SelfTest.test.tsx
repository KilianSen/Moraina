// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Protocol, SelfTestKind, SelfTestResult } from "../../bindings/moraina/internal/health/models";
import type { SelfTestEntry, SelfTestStatus } from "../../bindings/moraina/internal/health/models";
import type { HealthReport } from "../../bindings/moraina/internal/app/models";

const api = vi.hoisted(() => ({
  SelfTestStatus: vi.fn(),
  StartSelfTest: vi.fn(),
}));

vi.mock("../lib/api", async () => {
  const models = await import("../../bindings/moraina/internal/health/models");
  return {
    Health: api,
    HealthProtocol: models.Protocol,
    SelfTestKind: models.SelfTestKind,
    SelfTestResult: models.SelfTestResult,
  };
});
vi.mock("../lib/platform", () => ({ isWindows: true }));

import { SelfTest } from "./SelfTest";

const report = { device: "\\\\.\\PhysicalDrive0", volumes: ["C:\\"] } as unknown as HealthReport;

const status = (over: Partial<SelfTestStatus> = {}): SelfTestStatus => ({
  device: report.device,
  protocol: Protocol.ProtocolATA,
  supported: true,
  known: true,
  running: false,
  runningKind: SelfTestKind.$zero,
  progress: -1,
  shortMinutes: 2,
  extendedMinutes: 180,
  log: [],
  powerOnHours: 1000,
  elevated: true,
  needsAdmin: false,
  asleep: false,
  via: "native",
  canStart: true,
  startVia: "native",
  sudoCommand: "",
  notes: [],
  readAt: 0,
  powerUnknown: false,
  ...over,
});

const entry = (over: Partial<SelfTestEntry> = {}): SelfTestEntry => ({
  kind: SelfTestKind.SelfTestShort,
  result: SelfTestResult.ResultPassed,
  text: "Completed without error",
  powerOnHours: 990,
  at: 0,
  failingLBA: null,
  segment: 0,
  remaining: 0,
  ...over,
});

const flush = () =>
  act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });

beforeEach(() => {
  api.SelfTestStatus.mockReset();
  api.StartSelfTest.mockReset();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("SelfTest", () => {
  it("offers both tests with the drive's times", async () => {
    api.SelfTestStatus.mockResolvedValue(status());
    render(<SelfTest report={report} />);
    await flush();
    expect(screen.getByRole("button", { name: /Short test · about 2 min/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /Extended test · about 3 h/ })).toBeTruthy();
    expect(screen.getByTestId("selftest-summary").textContent).toBe("No self-test logged yet");
  });

  it("starts a test and polls its progress until it is done", async () => {
    vi.useFakeTimers();
    api.SelfTestStatus.mockResolvedValueOnce(status());
    api.StartSelfTest.mockResolvedValue(
      status({ running: true, runningKind: SelfTestKind.SelfTestExtended, progress: 0 }),
    );
    render(<SelfTest report={report} />);
    await flush();
    fireEvent.click(screen.getByRole("button", { name: /Extended test/ }));
    await flush();
    expect(api.StartSelfTest).toHaveBeenCalledWith(report.device, "extended", false);
    expect(screen.getByRole("button", { name: /Abort test/ })).toBeTruthy();

    api.SelfTestStatus.mockResolvedValueOnce(
      status({ running: true, runningKind: SelfTestKind.SelfTestExtended, progress: 40 }),
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(15_000);
    });
    expect(screen.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("40");
    expect(screen.getByText(/40% done/)).toBeTruthy();
    expect(screen.getByText(/about 1 h 50 min left/)).toBeTruthy();

    api.SelfTestStatus.mockResolvedValueOnce(status({ log: [entry({ kind: SelfTestKind.SelfTestExtended })] }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(15_000);
    });
    expect(screen.getByRole("status").textContent).toMatch(/Passed\. The extended test found no problems/);
    const calls = api.SelfTestStatus.mock.calls.length;
    // Done: no more polling.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
    });
    expect(api.SelfTestStatus.mock.calls.length).toBe(calls);
  });

  it("keeps polling after a failed status read", async () => {
    vi.useFakeTimers();
    const run = status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: 10 });
    api.SelfTestStatus.mockResolvedValueOnce(run);
    render(<SelfTest report={report} />);
    await flush();
    api.SelfTestStatus.mockRejectedValueOnce(new Error("busy"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(15_000);
    });
    expect(api.SelfTestStatus).toHaveBeenCalledTimes(2);
    api.SelfTestStatus.mockResolvedValueOnce({ ...run, progress: 60 });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(15_000);
    });
    expect(api.SelfTestStatus).toHaveBeenCalledTimes(3);
    expect(screen.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("60");
  });

  it("tells the overview what starting a test returned", async () => {
    api.SelfTestStatus.mockResolvedValue(status());
    const started = status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: 0 });
    api.StartSelfTest.mockResolvedValue(started);
    const onStatus = vi.fn();
    render(<SelfTest report={report} onStatus={onStatus} />);
    await flush();
    fireEvent.click(screen.getByRole("button", { name: /Short test/ }));
    await flush();
    expect(onStatus).toHaveBeenLastCalledWith(started);
  });

  it("drops a start answer that arrives after another drive was opened", async () => {
    api.SelfTestStatus.mockResolvedValue(status());
    let resolve: (s: SelfTestStatus) => void = () => undefined;
    api.StartSelfTest.mockReturnValue(
      new Promise<SelfTestStatus>((r) => {
        resolve = r;
      }),
    );
    const onStatus = vi.fn();
    const { rerender } = render(<SelfTest report={report} onStatus={onStatus} />);
    await flush();
    fireEvent.click(screen.getByRole("button", { name: /Short test/ }));
    const other = { device: "\\\\.\\PhysicalDrive1", volumes: ["D:\\"] } as unknown as HealthReport;
    rerender(<SelfTest report={other} onStatus={onStatus} />);
    await flush();
    onStatus.mockClear();
    resolve(status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: 0 }));
    await flush();
    expect(onStatus).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: /Abort test/ })).toBeNull();
  });

  it("aborts a running test", async () => {
    api.SelfTestStatus.mockResolvedValue(
      status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: 50 }),
    );
    api.StartSelfTest.mockResolvedValue(status({ log: [entry({ result: SelfTestResult.ResultAborted })] }));
    render(<SelfTest report={report} />);
    await flush();
    fireEvent.click(screen.getByRole("button", { name: /Abort test/ }));
    await flush();
    expect(api.StartSelfTest).toHaveBeenCalledWith(report.device, "abort", false);
    expect(screen.getByRole("status").textContent).toMatch(/Aborted/);
  });

  it("explains a failure with the sector and what to do", async () => {
    api.SelfTestStatus.mockResolvedValue(
      status({ log: [entry({ result: SelfTestResult.ResultFailed, failingLBA: 123456789 })] }),
    );
    render(<SelfTest report={report} />);
    await flush();
    const s = screen.getByRole("status").textContent;
    expect(s).toMatch(/Failed at sector 123/);
    expect(s).toMatch(/Back up/);
    expect(screen.getByText(/Self-test log \(1\)/)).toBeTruthy();
  });

  it("asks before waking a sleeping drive", async () => {
    api.SelfTestStatus.mockResolvedValue(status({ known: false, asleep: true }));
    api.StartSelfTest.mockResolvedValue(
      status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: 0 }),
    );
    render(<SelfTest report={report} />);
    await flush();
    expect(screen.getByText(/asleep/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Short test/ }));
    expect(api.StartSelfTest).not.toHaveBeenCalled();
    expect(screen.getByText(/wakes it up \(a hard disk spins up\)/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Wake and start" }));
    await flush();
    expect(api.StartSelfTest).toHaveBeenCalledWith(report.device, "short", true);
  });

  it("says up front that a drive of unknown power mode may be woken, and asks first", async () => {
    api.SelfTestStatus.mockResolvedValue(
      status({
        known: false,
        powerUnknown: true,
        notes: ["The drive's power mode could not be read, so its self-test status was not asked."],
      }),
    );
    api.StartSelfTest.mockResolvedValue(
      status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: 0 }),
    );
    render(<SelfTest report={report} />);
    await flush();
    expect(screen.getByText(/power mode could not be read; starting a test may wake it/)).toBeTruthy();
    expect(screen.queryByText(/is asleep/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Short test/ }));
    expect(api.StartSelfTest).not.toHaveBeenCalled();
    expect(screen.getByText(/starting the short test may wake it/)).toBeTruthy();
    expect(screen.queryByText(/was not asked about its tests/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Start anyway" }));
    await flush();
    expect(api.StartSelfTest).toHaveBeenCalledWith(report.device, "short", true);
  });

  it("asks on a may-be-asleep error without calling the drive asleep", async () => {
    api.SelfTestStatus.mockResolvedValue(status({ known: false }));
    api.StartSelfTest.mockRejectedValueOnce(
      new Error("the drive may be asleep: starting a self-test would wake it up, confirm to go ahead"),
    );
    render(<SelfTest report={report} />);
    await flush();
    fireEvent.click(screen.getByRole("button", { name: /Short test/ }));
    await flush();
    expect(api.StartSelfTest).toHaveBeenCalledWith(report.device, "short", false);
    expect(screen.getByText(/starting the short test may wake it/)).toBeTruthy();
    expect(screen.queryByText(/The drive is asleep/)).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("button", { name: "Start anyway" })).toBeTruthy();
  });

  it("offers to restart as administrator when not elevated", async () => {
    api.SelfTestStatus.mockResolvedValue(status({ elevated: false, needsAdmin: true, canStart: false }));
    const run = vi.fn().mockResolvedValue(undefined);
    const elevate = vi.fn(() => ({ label: "Scan C: as administrator", hint: "Windows will ask.", run }));
    render(<SelfTest report={report} elevate={elevate} />);
    await flush();
    expect(screen.getByText(/needs administrator rights/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Short test/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Scan C: as administrator" }));
    expect(run).toHaveBeenCalled();
    expect(elevate).toHaveBeenCalledWith("C:\\");
  });

  it("shows a sudo command where there is no restart", async () => {
    api.SelfTestStatus.mockResolvedValue(
      status({ elevated: false, needsAdmin: true, canStart: false, sudoCommand: "sudo smartctl -t short /dev/sda" }),
    );
    render(<SelfTest report={report} elevate={null} />);
    await flush();
    expect(screen.getByText("sudo smartctl -t short /dev/sda")).toBeTruthy();
  });

  it("says when the drive does no self-tests", async () => {
    api.SelfTestStatus.mockResolvedValue(status({ supported: false }));
    render(<SelfTest report={report} />);
    await flush();
    expect(screen.getByText(/does not do self-tests/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Short test/ })).toBeNull();
  });

  it("shows an error from starting", async () => {
    api.SelfTestStatus.mockResolvedValue(status());
    api.StartSelfTest.mockRejectedValue(new Error("the drive rejected the command"));
    const onError = vi.fn();
    render(<SelfTest report={report} onError={onError} />);
    await flush();
    fireEvent.click(screen.getByRole("button", { name: /Short test/ }));
    await flush();
    expect(screen.getByRole("alert").textContent).toMatch(/rejected/);
    expect(onError).toHaveBeenCalled();
  });
});
