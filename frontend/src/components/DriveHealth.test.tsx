// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HealthReport } from "../lib/api";

const Health = vi.hoisted(() => ({
  DrivesHealth: vi.fn(),
  RefreshHealth: vi.fn(),
  HealthHistory: vi.fn(),
  DriveSerial: vi.fn(),
  DriveHealth: vi.fn(),
  HealthTrends: vi.fn(),
  SelfTestStatus: vi.fn(),
}));
vi.mock("../lib/api", async () => {
  const models = await import("../../bindings/moraina/internal/health/models");
  return {
    Health,
    DriveKind: (await import("../../bindings/moraina/internal/drive/models")).Kind,
    HealthProtocol: models.Protocol,
    VerdictLevel: models.VerdictLevel,
    SelfTestKind: models.SelfTestKind,
    SelfTestResult: models.SelfTestResult,
    Safety: (await import("../../bindings/moraina/internal/patterns/models")).Safety,
  };
});

import { DriveHealthBadge, HealthSheet } from "./DriveHealth";

const empty = {
  temperature: null,
  tempWarning: null,
  tempCritical: null,
  powerOnHours: null,
  powerCycles: null,
  unsafeShutdowns: null,
  dataRead: null,
  dataWritten: null,
  percentUsed: null,
  wearSource: "",
  availableSpare: null,
  availableSpareThreshold: null,
  criticalWarning: null,
  mediaErrors: null,
  errorLogEntries: null,
  reallocated: null,
  pending: null,
  uncorrectable: null,
  crcErrors: null,
  reportedUncorrectable: null,
  smartPassed: null,
  source: "",
  attributes: null,
  virtual: false,
  needsAdmin: false,
  smartctl: "",
  smartctlRefused: "",
  asleep: false,
  notWoken: false,
  staleAt: 0,
  notes: null,
  methods: null,
  hasSerial: false,
  firmware: "",
  capacity: 0,
};

function report(
  id: string,
  volume: string,
  over: Record<string, unknown>,
  verdict: HealthReport["verdict"],
): HealthReport {
  return {
    id,
    device: `/dev/${id}`,
    volumes: [volume],
    drive: {
      kind: "hdd",
      bus: "SATA",
      model: id,
      removable: false,
      trimSupported: null,
      trimLayer: "",
      trimEnabled: null,
      device: "",
    },
    health: { ...empty, device: `/dev/${id}`, id, protocol: "ata", model: `Model ${id}`, ...over },
    advice: [],
    verdict,
    summary: { samples: 0, since: 0, writeRate: null, wearRate: null, daysLeft: null, baseline: null },
    recent: [],
    elevated: false,
    historyOn: true,
    readAt: 1_800_000_000,
  } as unknown as HealthReport;
}

const drives = [
  report("a", "C:\\", { temperature: 40, smartPassed: true, pending: 0 }, {
    level: "good",
    summary: "No signs of trouble.",
    staleAt: 0,
    reasons: [],
  } as unknown as HealthReport["verdict"]),
  report(
    "b",
    "D:\\",
    {
      pending: 4,
      smartPassed: true,
      attributes: [{ id: 197, name: "Current_Pending_Sector", value: 200, worst: 200, thresh: 0, raw: 4 }],
    },
    {
      level: "replace",
      summary: "Back up what is on it now and plan to replace it.",
      staleAt: 0,
      reasons: [
        { level: "replace", text: "4 sectors could not be read and are waiting to be remapped: back up this drive." },
      ],
    } as unknown as HealthReport["verdict"],
  ),
];

beforeEach(() => {
  Health.DrivesHealth.mockResolvedValue(drives);
  Health.HealthHistory.mockResolvedValue([]);
  Health.HealthTrends.mockReturnValue(new Promise(() => undefined));
  Health.SelfTestStatus.mockResolvedValue({
    device: "/dev/b",
    protocol: "ata",
    supported: true,
    known: true,
    running: false,
    runningKind: "",
    progress: 0,
    shortMinutes: 2,
    extendedMinutes: 300,
    log: [{ kind: "short", result: "failed", text: "", powerOnHours: 10, at: 0, failingLBA: 1234, segment: 0 }],
    powerOnHours: 10,
  });
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

/** The drive tab at i. */
function tab(i: number): HTMLElement {
  const t = screen.getAllByRole("tab")[i];
  if (!t) {
    throw new Error(`no tab ${String(i)}`);
  }
  return t;
}

const sheet = (initialId?: string) =>
  render(<HealthSheet initialId={initialId} elevate={null} onOpenSettings={vi.fn()} onClose={vi.fn()} />);

describe("DriveHealthBadge", () => {
  it("opens a drive with no ID by its device", async () => {
    const first = drives[0];
    if (!first) {
      throw new Error("no drive");
    }
    Health.DriveHealth.mockResolvedValue({ ...first, id: "" });
    const onOpen = vi.fn();
    render(<DriveHealthBadge path="C:\\" active onOpen={onOpen} />);
    fireEvent.click(await screen.findByRole("button", { name: /Health:/ }));
    expect(onOpen).toHaveBeenCalledWith("/dev/a");
  });
});

describe("HealthSheet", () => {
  it("lists every drive with its verdict and shows the first in detail", async () => {
    sheet();
    const tabs = await screen.findAllByRole("tab");
    expect(tabs).toHaveLength(2);
    expect(tabs[0]?.getAttribute("aria-selected")).toBe("true");
    expect(within(tab(1)).getByText("Replace soon")).toBeTruthy();
    expect(screen.getByText("1 replace soon")).toBeTruthy();
    expect(within(screen.getByRole("tabpanel")).getByText("No signs of trouble.")).toBeTruthy();
  });

  it("opens at the drive asked for", async () => {
    sheet("b");
    const panel = await screen.findByRole("tabpanel");
    expect(within(panel).getByText(/waiting to be remapped/)).toBeTruthy();
  });

  it("moves between drives with the arrow keys", async () => {
    sheet();
    await screen.findAllByRole("tab");
    fireEvent.keyDown(tab(0), { key: "ArrowRight" });
    expect(screen.getAllByRole("tab")[1]?.getAttribute("aria-selected")).toBe("true");
    expect(document.activeElement).toBe(screen.getAllByRole("tab")[1]);
    fireEvent.keyDown(tab(1), { key: "ArrowRight" });
    expect(screen.getAllByRole("tab")[0]?.getAttribute("aria-selected")).toBe("true");
    fireEvent.keyDown(tab(0), { key: "End" });
    expect(screen.getAllByRole("tab")[1]?.getAttribute("aria-selected")).toBe("true");
  });

  it("shows the last self-test on the card of the drive shown", async () => {
    sheet("b");
    const card = await screen.findByRole("tab", { name: /Last test: failed/ });
    expect(card.getAttribute("aria-selected")).toBe("true");
    expect(Health.SelfTestStatus).toHaveBeenCalledTimes(1);
  });

  it("explains an attribute when its row is opened", async () => {
    sheet("b");
    const row = await screen.findByRole("button", { name: /Pending sectors/ });
    expect(row.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(row);
    expect(row.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText(/wait to be remapped when they are next written/)).toBeTruthy();
    expect(screen.getByText("Lower is better")).toBeTruthy();
  });
});
