import { afterEach, describe, expect, it } from "vitest";
import { type DriveVerdict, type HealthSample, type HealthSummary, VerdictLevel } from "./api";
import { setUnits } from "./format";
import {
  formatDays,
  formatPowerOn,
  formatReadAgo,
  formatWearRate,
  formatWriteRate,
  healthAlerts,
  lifeText,
  seriesOf,
  sourceLabel,
  tempLevel,
  wearSourceLabel,
  verdictKey,
  volumeHealth,
  volumeHealthId,
  volumeHealthText,
  volumeKey,
  writesPerDay,
} from "./health";

describe("verdictKey", () => {
  it("keeps the verdicts it knows", () => {
    expect(verdictKey("good")).toBe("good");
    expect(verdictKey("watch")).toBe("watch");
    expect(verdictKey("replace")).toBe("replace");
  });
  it("treats anything else as unknown", () => {
    expect(verdictKey("unknown")).toBe("unknown");
    expect(verdictKey("")).toBe("unknown");
    expect(verdictKey(undefined)).toBe("unknown");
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

const known = (id: string, volumes: string[], level: VerdictLevel, reason = "", staleAt = 0): DriveVerdict => ({
  id,
  device: `dev${id}`,
  name: `Disk ${id}`,
  volumes,
  verdict: {
    level: level,
    summary: "",
    reasons: reason
      ? [
          { level: VerdictLevel.ReasonInfo, text: "fine" },
          { level: level, text: reason },
        ]
      : [],
    staleAt,
  },
  asleep: staleAt > 0,
  readAt: 1,
});

describe("volumeKey", () => {
  it("compares drive letters without case or trailing separators", () => {
    expect(volumeKey("C:\\")).toBe(volumeKey("c:"));
    expect(volumeKey("/home/")).toBe("/home");
    expect(volumeKey("/")).toBe("/");
    expect(volumeKey("/Home")).not.toBe(volumeKey("/home"));
  });
});

describe("volumeHealth", () => {
  it("is the worst verdict of the drives a volume lies on, with each of them", () => {
    const list = [
      known("a", ["D:\\"], VerdictLevel.VerdictGood),
      known("b", ["d:"], VerdictLevel.VerdictReplace, "Bad sectors"),
      known("c", ["E:\\"], VerdictLevel.VerdictWatch),
    ];
    const h = volumeHealth("D:\\", list);
    expect(h?.level).toBe("replace");
    expect(h?.drives.map((d) => d.id)).toEqual(["b", "a"]);
    expect(h && volumeHealthId(h)).toBe("b");
    expect(h && volumeHealthText(h, 10)).toBe(
      "Health: Replace soon — Bad sectors. On 2 drives: Disk b: Replace soon; Disk a: Good",
    );
  });
  it("is null for a volume on no drive known, or of unknown health", () => {
    expect(volumeHealth("F:\\", [known("a", ["D:\\"], VerdictLevel.VerdictGood)])).toBeNull();
    expect(volumeHealth("D:\\", [known("a", ["D:\\"], VerdictLevel.VerdictUnknown)])).toBeNull();
  });
  it("says when the verdict is of an earlier reading", () => {
    const h = volumeHealth("/", [known("a", ["/"], VerdictLevel.VerdictWatch, "Hot", 1000)]);
    expect(h && volumeHealthText(h, 1000 + 3 * 86400)).toBe(
      "Health: Watch — Hot (last known, read 3 days ago, the disk was asleep)",
    );
  });
  it("opens Drive health at the device of a drive without an ID", () => {
    const h = volumeHealth("/", [{ ...known("", ["/"], VerdictLevel.VerdictGood), device: "/dev/sda" }]);
    expect(h && volumeHealthId(h)).toBe("/dev/sda");
  });
});

describe("healthAlerts", () => {
  it("lists the volumes to watch or replace, the most serious first", () => {
    const vols = [{ path: "C:\\" }, { path: "D:\\" }, { path: "E:\\" }];
    const list = [
      known("a", ["C:\\"], VerdictLevel.VerdictWatch),
      known("b", ["D:\\"], VerdictLevel.VerdictGood),
      known("c", ["E:\\"], VerdictLevel.VerdictReplace),
    ];
    const a = healthAlerts(vols, list);
    expect(a?.level).toBe("replace");
    expect(a?.volumes.map((x) => x.volume.path)).toEqual(["E:\\", "C:\\"]);
    expect(healthAlerts(vols, [known("b", ["D:\\"], VerdictLevel.VerdictGood)])).toBeNull();
  });

  it("leaves out unavailable volumes, as the menu's marks do", () => {
    const list = [known("a", ["C:\\"], VerdictLevel.VerdictWatch), known("c", ["E:\\"], VerdictLevel.VerdictReplace)];
    const a = healthAlerts(
      [
        { path: "C:\\", available: true },
        { path: "E:\\", available: false },
      ],
      list,
    );
    expect(a?.level).toBe("watch");
    expect(a?.volumes.map((x) => x.volume.path)).toEqual(["C:\\"]);
    expect(healthAlerts([{ path: "E:\\", available: false }], list)).toBeNull();
  });
});
