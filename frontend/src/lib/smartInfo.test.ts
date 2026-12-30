import { afterEach, describe, expect, it } from "vitest";
import { type HealthData, HealthProtocol, type SmartAttribute } from "./api";
import { formatCount, setUnits } from "./format";
import { formatHours, formatRaw, nvmeFields, rawWarns, warningBits } from "./smartInfo";

function health(over: Partial<HealthData> = {}): HealthData {
  return {
    device: "\\\\.\\PhysicalDrive0",
    id: "d0",
    protocol: HealthProtocol.ProtocolNVMe,
    model: "Disk",
    driveModel: "",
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

const attr = (id: number, raw: number, over: Partial<SmartAttribute> = {}): SmartAttribute => ({
  id,
  name: "",
  value: 100,
  worst: 100,
  thresh: 0,
  raw,
  ...over,
});

afterEach(() => {
  setUnits("binary");
});

describe("formatHours", () => {
  it("adds days or years", () => {
    expect(formatHours(20)).toBe("20 h");
    expect(formatHours(72)).toBe("72 h · 3 days");
    expect(formatHours(26280)).toBe(`${formatCount(26280)} h · 3.0 years`);
  });
});

describe("formatRaw", () => {
  const none = { dataWritten: null, dataRead: null };
  it("formats hours, temperatures and counters", () => {
    expect(formatRaw(attr(9, 26280), none)).toBe(`${formatCount(26280)} h · 3.0 years`);
    // The current temperature is the lowest byte; smartctl's min/max is kept.
    expect(formatRaw(attr(194, 0x1e00000024, { rawString: "36 (Min/Max 20/51)" }), none)).toBe("36 °C (Min/Max 20/51)");
    expect(formatRaw(attr(5, 2 ** 32 + 4), none)).toBe("4");
  });
  it("converts data written only where the unit is known", () => {
    expect(formatRaw(attr(241, 1000), none)).toBe(formatCount(1000));
    expect(formatRaw(attr(241, 1000), { dataWritten: 1024 ** 4, dataRead: null })).toBe(
      `${formatCount(1000)} · 1.00 TiB`,
    );
  });
  it("keeps vendor-specific raw values as smartctl shows them", () => {
    expect(formatRaw(attr(1, 123456789, { rawString: "0/123456789" }), none)).toBe("0/123456789");
    expect(formatRaw(attr(250, 7), none)).toBe("7");
  });
});

describe("rawWarns", () => {
  it("warns about bad-sector counts, not about informational ones", () => {
    expect(rawWarns(attr(197, 4))).toBe(true);
    expect(rawWarns(attr(197, 0))).toBe(false);
    expect(rawWarns(attr(9, 4000))).toBe(false);
    expect(rawWarns(attr(1, 4000))).toBe(false);
  });
});

describe("nvmeFields", () => {
  it("is empty for other drives", () => {
    expect(nvmeFields(health({ protocol: HealthProtocol.ProtocolATA, temperature: 30 }))).toEqual([]);
  });
  it("lists the fields the drive told, the bad ones marked", () => {
    const f = nvmeFields(
      health({ criticalWarning: 4, availableSpare: 5, availableSpareThreshold: 10, mediaErrors: 0, percentUsed: 3 }),
    );
    expect(f.map((x) => x.key)).toEqual(["cw", "spare", "used", "media"]);
    expect(f.filter((x) => x.bad).map((x) => x.key)).toEqual(["cw", "spare"]);
  });
  it("does not count the temperature bit as bad", () => {
    expect(nvmeFields(health({ criticalWarning: 2 }))[0]?.bad).toBe(false);
  });
});

describe("warningBits", () => {
  it("names the bits", () => {
    expect(warningBits(0)).toBe("None");
    expect(warningBits(0b1001)).toBe("spare below threshold, read-only");
    expect(warningBits(0x80)).toBe("0x80");
  });
});
