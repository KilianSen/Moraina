import { describe, expect, it } from "vitest";
import { percent, UpdateState, updateNotice, whenText } from "./updates";
import type { UpdateInfo } from "./updates";

describe("whenText", () => {
  const now = Date.UTC(2026, 11, 23, 12, 0, 0);
  it("is relative for the last day", () => {
    expect(whenText(0, now)).toBe("never");
    expect(whenText(now - 10_000, now)).toBe("just now");
    expect(whenText(now - 60_000, now)).toBe("1 minute ago");
    expect(whenText(now - 5 * 60_000, now)).toBe("5 minutes ago");
    expect(whenText(now - 3 * 3600_000, now)).toBe("3 hours ago");
  });
  it("is a date after that", () => {
    expect(whenText(now - 3 * 86400_000, now)).toMatch(/2026/);
  });
});

describe("percent", () => {
  it("rounds and caps", () => {
    expect(percent({ downloaded: 50, total: 200 } as UpdateInfo)).toBe("25%");
    expect(percent({ downloaded: 300, total: 200 } as UpdateInfo)).toBe("100%");
    expect(percent({ downloaded: 5, total: 0 } as UpdateInfo)).toBe("");
  });
});

describe("updateNotice", () => {
  const st = (over: Partial<UpdateInfo>) => ({ latest: "1.2.0", skipped: false, ...over }) as UpdateInfo;
  it("badges an available or ready version", () => {
    expect(updateNotice(st({ state: UpdateState.StateAvailable }))).toEqual({
      text: "Moraina 1.2.0 is available",
      ready: false,
    });
    expect(updateNotice(st({ state: UpdateState.StateReady }))?.ready).toBe(true);
  });
  it("is null for a skipped version, other states, or no status", () => {
    expect(updateNotice(st({ state: UpdateState.StateAvailable, skipped: true }))).toBeNull();
    expect(updateNotice(st({ state: UpdateState.StateDownloading }))).toBeNull();
    expect(updateNotice(st({ state: UpdateState.StateUpToDate, latest: "" }))).toBeNull();
    expect(updateNotice(null)).toBeNull();
  });
});
