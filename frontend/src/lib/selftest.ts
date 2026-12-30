/** Wording and arithmetic of the drive self-test panel (components/SelfTest.tsx). */
import { type SelfTestEntry, SelfTestKind, SelfTestResult, type SelfTestStatus } from "./api";
import { formatCount } from "./format";

/** How often a running test's progress is asked for. */
export const SELFTEST_POLL_MS = 15_000;

/** A duration in minutes in words: "2 min", "1 h 30 min", "8 h". */
export function formatMinutes(min: number): string {
  if (!Number.isFinite(min) || min <= 0) {
    return "";
  }
  if (min < 60) {
    return `${Math.max(1, Math.round(min))} min`;
  }
  if (min < 180) {
    const h = Math.floor(min / 60);
    const m = Math.round((min - h * 60) / 5) * 5;
    return m === 0 ? `${h} h` : m === 60 ? `${h + 1} h` : `${h} h ${m} min`;
  }
  return `${Math.round(min / 60)} h`;
}

/** What a test takes, as the button says it: "about 2 min"; "" when the drive gives no estimate. */
export function durationText(min: number): string {
  const t = formatMinutes(min);
  return t ? `about ${t}` : "";
}

/** The minutes a running test has left, from the drive's estimate and the progress; null when unknown. */
export function minutesLeft(st: SelfTestStatus): number | null {
  if (!st.running || st.progress < 0) {
    return null;
  }
  const total =
    st.runningKind === SelfTestKind.SelfTestShort
      ? st.shortMinutes
      : st.runningKind === SelfTestKind.SelfTestExtended
        ? st.extendedMinutes
        : 0;
  if (total <= 0) {
    return null;
  }
  return Math.max(1, Math.round((total * (100 - st.progress)) / 100));
}

const KIND_LABEL: Record<SelfTestKind, string> = {
  [SelfTestKind.$zero]: "",
  [SelfTestKind.SelfTestShort]: "Short",
  [SelfTestKind.SelfTestExtended]: "Extended",
  [SelfTestKind.SelfTestAbort]: "Abort",
  [SelfTestKind.SelfTestConveyance]: "Conveyance",
  [SelfTestKind.SelfTestSelective]: "Selective",
  [SelfTestKind.SelfTestOffline]: "Off-line scan",
  [SelfTestKind.SelfTestVendor]: "Vendor",
  [SelfTestKind.SelfTestOther]: "Other",
};

/** A test's kind as a word; "" for none. */
export const kindLabel = (k: SelfTestKind | "") => (k ? KIND_LABEL[k] : "");

const RESULT_LABEL: Record<SelfTestResult, string> = {
  [SelfTestResult.$zero]: "Unknown",
  [SelfTestResult.ResultPassed]: "Passed",
  [SelfTestResult.ResultFailed]: "Failed",
  [SelfTestResult.ResultAborted]: "Aborted",
  [SelfTestResult.ResultInterrupted]: "Interrupted",
  [SelfTestResult.ResultRunning]: "Running",
  [SelfTestResult.ResultUnknown]: "Unknown",
};

export const resultLabel = (r: SelfTestResult) => RESULT_LABEL[r];

/** When a logged test ran, in words; estimated from the drive's powered-on hours, so "about". */
export function testAgo(at: number, now: number): string {
  if (at <= 0) {
    return "";
  }
  const s = Math.max(0, now - at);
  const h = Math.floor(s / 3600);
  if (h < 1) {
    return "within the last hour";
  }
  if (h < 48) {
    return `about ${h} h ago`;
  }
  const d = Math.round(h / 24);
  if (d < 60) {
    return `about ${d} days ago`;
  }
  const mo = Math.round(d / 30);
  return mo < 24 ? `about ${mo} months ago` : `about ${Math.round(d / 365)} years ago`;
}

/** The most recent finished test in the log. */
export const lastFinished = (st: SelfTestStatus | null): SelfTestEntry | undefined =>
  (st?.log ?? []).find((e) => e.result !== SelfTestResult.ResultRunning);

export interface Verdict {
  tone: "ok" | "danger" | "neutral";
  title: string;
  text: string;
}

/** What the last test means, in plain words. */
export function verdict(e: SelfTestEntry): Verdict {
  const kind = kindLabel(e.kind).toLowerCase();
  switch (e.result) {
    case SelfTestResult.ResultPassed:
      return { tone: "ok", title: `Passed`, text: `The ${kind} test found no problems.` };
    case SelfTestResult.ResultFailed: {
      const where =
        e.failingLBA !== null
          ? ` at sector ${formatCount(e.failingLBA)}`
          : e.segment > 0
            ? ` in test segment ${e.segment}`
            : "";
      return {
        tone: "danger",
        title: `Failed${where}`,
        text: "The drive found a part it cannot read reliably. Back up what is on it now, and plan to replace it.",
      };
    }
    case SelfTestResult.ResultAborted:
      return { tone: "neutral", title: "Aborted", text: `The ${kind} test was stopped before it finished.` };
    case SelfTestResult.ResultInterrupted:
      return {
        tone: "neutral",
        title: "Interrupted",
        text: `The ${kind} test was cut short, by a restart or the drive being reset.`,
      };
    case SelfTestResult.ResultRunning:
    case SelfTestResult.ResultUnknown:
    case SelfTestResult.$zero:
  }
  return { tone: "neutral", title: "Unknown result", text: e.text };
}

/** The summary line: "Last test: passed (short), about 3 days ago". */
export function summaryLine(st: SelfTestStatus | null, now: number): string {
  const e = lastFinished(st);
  if (!e) {
    return st?.known ? "No self-test logged yet" : "";
  }
  const when = testAgo(e.at, now);
  return `Last test: ${resultLabel(e.result).toLowerCase()} (${kindLabel(e.kind).toLowerCase()})${when ? `, ${when}` : ""}`;
}
