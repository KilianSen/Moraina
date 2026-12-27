import { describe, expect, it } from "vitest";
import { HealthProtocol, SelfTestKind, SelfTestResult, type SelfTestEntry, type SelfTestStatus } from "./api";
import { durationText, formatMinutes, minutesLeft, summaryLine, testAgo, verdict } from "./selftest";

const status = (over: Partial<SelfTestStatus> = {}): SelfTestStatus => ({
  device: "/dev/sda",
  protocol: HealthProtocol.ProtocolATA,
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

describe("formatMinutes", () => {
  it("says durations the way a person would", () => {
    expect(formatMinutes(2)).toBe("2 min");
    expect(formatMinutes(0.2)).toBe("1 min");
    expect(formatMinutes(60)).toBe("1 h");
    expect(formatMinutes(92)).toBe("1 h 30 min");
    expect(formatMinutes(119)).toBe("2 h");
    expect(formatMinutes(470)).toBe("8 h");
    expect(formatMinutes(0)).toBe("");
    expect(durationText(180)).toBe("about 3 h");
    expect(durationText(0)).toBe("");
  });
});

describe("minutesLeft", () => {
  it("scales the drive's estimate by what is left", () => {
    expect(minutesLeft(status({ running: true, runningKind: SelfTestKind.SelfTestExtended, progress: 40 }))).toBe(108);
    expect(minutesLeft(status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: 99 }))).toBe(1);
    expect(minutesLeft(status({ running: true, runningKind: SelfTestKind.$zero, progress: 40 }))).toBeNull();
    expect(minutesLeft(status({ running: true, runningKind: SelfTestKind.SelfTestShort, progress: -1 }))).toBeNull();
    expect(minutesLeft(status())).toBeNull();
  });
});

describe("testAgo", () => {
  const now = 1_000_000_000;
  it("dates a test roughly", () => {
    expect(testAgo(0, now)).toBe("");
    expect(testAgo(now - 600, now)).toBe("within the last hour");
    expect(testAgo(now - 5 * 3600, now)).toBe("about 5 h ago");
    expect(testAgo(now - 3 * 86400, now)).toBe("about 3 days ago");
    expect(testAgo(now - 200 * 86400, now)).toBe("about 7 months ago");
    expect(testAgo(now - 1000 * 86400, now)).toBe("about 3 years ago");
  });
});

describe("verdict", () => {
  it("tells a failure with its sector and what to do", () => {
    const v = verdict(entry({ result: SelfTestResult.ResultFailed, failingLBA: 123456789 }));
    expect(v.tone).toBe("danger");
    expect(v.title).toMatch(/sector 123/);
    expect(v.text).toMatch(/Back up/);
    expect(verdict(entry({ result: SelfTestResult.ResultFailed, segment: 3 })).title).toMatch(/segment 3/);
  });
  it("passes and aborts plainly", () => {
    expect(verdict(entry()).tone).toBe("ok");
    expect(verdict(entry({ result: SelfTestResult.ResultAborted })).title).toBe("Aborted");
    expect(verdict(entry({ result: SelfTestResult.ResultUnknown, text: "odd" })).text).toBe("odd");
  });
});

describe("summaryLine", () => {
  it("names the last finished test, skipping one running", () => {
    const now = 1_000_000;
    const st = status({
      log: [entry({ result: SelfTestResult.ResultRunning }), entry({ at: now - 3 * 86400 })],
    });
    expect(summaryLine(st, now)).toBe("Last test: passed (short), about 3 days ago");
    expect(summaryLine(status(), now)).toBe("No self-test logged yet");
    expect(summaryLine(status({ known: false }), now)).toBe("");
    expect(summaryLine(null, now)).toBe("");
  });
});
