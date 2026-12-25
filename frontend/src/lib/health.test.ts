import { afterEach, describe, expect, it } from "vitest";
import { type Advice, type HealthData, HealthProtocol, type HealthSample, type HealthSummary } from "./api";
import { setUnits } from "./format";
import {
  formatDays,
  formatPowerOn,
  formatReadAgo,
  formatWearRate,
  formatWriteRate,
  healthStatus,
  lifeText,
  seriesOf,
  sourceLabel,
  tempLevel,
  wearSourceLabel,
  writesPerDay,
} from "./health";

function health(over: Partial<HealthData> = {}): HealthData {
  return {
    device: "\\\\.\\PhysicalDrive0",
    id: "d0",
    protocol: HealthProtocol.ProtocolNVMe,
    model: "Disk",
    hasSerial: true,
    firmware: "1",
    capacity: 0,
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
    ...over,
  };
}

const warn: Advice = { level: "warn", title: "Hot", text: "" };
const ok: Advice = { level: "ok", title: "Fine", text: "" };

describe("healthStatus", () => {
  it("is unknown when nothing beyond the identity was read", () => {
    expect(healthStatus(health(), [])).toBe("unknown");
  });
  it("is good with data and no warnings", () => {
    expect(healthStatus(health({ temperature: 35, smartPassed: true }), [ok])).toBe("good");
  });
  it("is a warning when any advice warns", () => {
    expect(healthStatus(health({ temperature: 70 }), [ok, warn])).toBe("warning");
  });
  it("is a warning even without data if advice warns", () => {
    expect(healthStatus(health(), [warn])).toBe("warning");
  });
  it("is failing when SMART failed", () => {
    expect(healthStatus(health({ smartPassed: false }), [])).toBe("failing");
  });
  it("is not failing on the NVMe temperature bit alone", () => {
    expect(healthStatus(health({ criticalWarning: 2, percentUsed: 3, smartPassed: true }), [ok])).toBe("good");
    expect(healthStatus(health({ criticalWarning: 2, percentUsed: 3, smartPassed: true }), [warn])).toBe("warning");
    expect(healthStatus(health({ criticalWarning: 6, percentUsed: 3 }), [])).toBe("failing");
  });
  it("is failing on an NVMe critical warning", () => {
    expect(healthStatus(health({ criticalWarning: 4, percentUsed: 3 }), null)).toBe("failing");
  });
  it("is not failing on a zero critical warning", () => {
    expect(healthStatus(health({ criticalWarning: 0, percentUsed: 3 }), null)).toBe("good");
  });
  it("is failing with the spare below its threshold", () => {
    expect(healthStatus(health({ availableSpare: 5, availableSpareThreshold: 10, percentUsed: 1 }), [])).toBe(
      "failing",
    );
    expect(healthStatus(health({ availableSpare: 100, availableSpareThreshold: 10, percentUsed: 1 }), [])).toBe("good");
  });
});

describe("formatPowerOn", () => {
  it.each([
    [0, "0 h"],
    [17, "17 h"],
    [47.9, "47 h"],
    [48, "2 d"],
    [41 * 24 + 5, "41 d"],
    [365 * 24, "1 y"],
    [(3 * 365 + 41) * 24 + 3, "3 y 41 d"],
    [-1, "–"],
    [Number.NaN, "–"],
  ])("%d h → %s", (h, want) => {
    expect(formatPowerOn(h)).toBe(want);
  });
});

describe("tempLevel", () => {
  it("uses the drive's own limits", () => {
    expect(tempLevel(69, 70, 80, false)).toBe("ok");
    expect(tempLevel(70, 70, 80, false)).toBe("warn");
    expect(tempLevel(80, 70, 80, false)).toBe("critical");
  });
  it("falls back to 60 °C for SSDs and 50 °C for hard disks", () => {
    expect(tempLevel(55, null, null, false)).toBe("ok");
    expect(tempLevel(60, null, null, false)).toBe("warn");
    expect(tempLevel(50, null, null, true)).toBe("warn");
    expect(tempLevel(49, 0, 0, true)).toBe("ok");
  });
});

const H = 3600;
const GB = 1e9;

describe("writesPerDay", () => {
  it("turns counter growth into a rate per day", () => {
    const s: HealthSample[] = [
      { t: 0, w: 100 * GB },
      { t: 6 * H, w: 103 * GB },
      { t: 12 * H, w: 109 * GB },
    ];
    expect(writesPerDay(s)).toEqual([
      { t: 6 * H, v: 12 * GB },
      { t: 12 * H, v: 24 * GB },
    ]);
  });
  it("skips samples without the counter and merges short intervals", () => {
    const s: HealthSample[] = [
      { t: 0, w: 0 },
      { t: H, c: 40 },
      { t: 2 * H, w: 1 * GB },
      { t: 4 * H, w: 2 * GB },
    ];
    expect(writesPerDay(s)).toEqual([{ t: 4 * H, v: 12 * GB }]);
  });
  it("starts over when the counter goes backwards", () => {
    const s: HealthSample[] = [
      { t: 0, w: 50 * GB },
      { t: 6 * H, w: 1 * GB },
      { t: 12 * H, w: 4 * GB },
    ];
    expect(writesPerDay(s)).toEqual([{ t: 12 * H, v: 12 * GB }]);
  });
  it("is empty for fewer than two samples", () => {
    expect(writesPerDay([])).toEqual([]);
    expect(writesPerDay([{ t: 0, w: 1 }])).toEqual([]);
  });
});

describe("seriesOf", () => {
  it("keeps the samples that have the field", () => {
    expect(seriesOf([{ t: 1, u: 2 }, { t: 2 }, { t: 3, u: null }, { t: 4, u: 3 }], "u")).toEqual([
      { t: 1, v: 2 },
      { t: 4, v: 3 },
    ]);
  });
});

describe("rates", () => {
  afterEach(() => {
    setUnits("binary");
  });
  it("formats write and wear rates", () => {
    setUnits("decimal");
    expect(formatWriteRate(12 * GB)).toBe("≈ 12.0 GB/day");
    expect(formatWearRate(1.54)).toBe("≈ 1.5% per year");
    expect(formatWearRate(12.4)).toBe("≈ 12% per year");
  });
  it.each([
    [1, "1 day"],
    [12, "12 days"],
    [90, "3 months"],
    [9 * 365 + 20, "9 years"],
  ])("formatDays(%d) → %s", (d, want) => {
    expect(formatDays(d)).toBe(want);
  });
});

function summary(over: Partial<HealthSummary> = {}): HealthSummary {
  return { samples: 0, since: 0, writeRate: null, wearRate: null, daysLeft: null, baseline: null, ...over };
}

describe("lifeText", () => {
  const now = 100 * 86400;
  it("reports an estimate", () => {
    expect(lifeText(summary({ daysLeft: 9 * 365 + 10 }), 10, now)).toBe("≈ 9 years left at the current rate");
    expect(lifeText(summary({ daysLeft: 30 * 365 }), 1, now)).toBe("More than 20 years left at the current rate");
  });
  it("reports a worn-out drive", () => {
    expect(lifeText(summary({ daysLeft: 0 }), 100, now)).toBe("Rated endurance used up");
    expect(lifeText(summary(), 104, now)).toBe("Rated endurance used up");
  });
  it("asks for more history", () => {
    expect(lifeText(summary(), 3, now)).toBe("Not enough history yet for an estimate: needs 14 days");
    expect(lifeText(summary({ samples: 4, since: now - 3 * 86400 }), 3, now)).toBe(
      "Not enough history yet for an estimate: needs 14 days, has 3 days",
    );
  });
  it("says when no wear shows yet", () => {
    expect(lifeText(summary({ samples: 80, since: now - 40 * 86400 }), 3, now)).toBe(
      "No measurable wear yet: the drive counts whole percents",
    );
  });
  it("says nothing without a wear figure", () => {
    expect(lifeText(summary({ samples: 80, since: 1 }), null, now)).toBeNull();
  });
});

describe("labels", () => {
  it("names the source", () => {
    expect(sourceLabel("native")).toBe("Read natively");
    expect(sourceLabel("smartctl")).toBe("Read via smartctl");
    expect(sourceLabel("native+smartctl")).toBe("Read natively and via smartctl");
    expect(sourceLabel("")).toBe("Only the identity could be read");
  });
  it("names the wear source", () => {
    expect(wearSourceLabel("nvme")).toBe("NVMe Percentage Used");
    expect(wearSourceLabel("ata:231")).toBe("SMART attribute 231");
    expect(wearSourceLabel("other")).toBe("other");
  });
  it("says how long ago the drives were read", () => {
    expect(formatReadAgo(0, 100)).toBe("");
    expect(formatReadAgo(1000, 1030)).toBe("read just now");
    expect(formatReadAgo(1000, 1000 + 5 * 60)).toBe("read 5 min ago");
    expect(formatReadAgo(1000, 1000 + 3 * H)).toBe("read 3 h ago");
    expect(formatReadAgo(1000, 1000 + 72 * H)).toBe("read 3 days ago");
  });
});
