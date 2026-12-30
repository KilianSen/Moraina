import { describe, expect, it } from "vitest";
import type { HealthSample, WearForecast } from "./api";
import {
  counterSeries,
  dailyTemp,
  dailyWrites,
  etaDays,
  forecastText,
  hoursPerDay,
  intRange,
  projection,
  projectionDays,
  spanText,
  tempBand,
  wearAxis,
} from "./healthTrends";

const DAY = 86400;
const T0 = 1_800_000_000 - (1_800_000_000 % DAY);

const forecast = (over: Partial<WearForecast> = {}): WearForecast => ({
  available: true,
  reason: "",
  from: T0 - 84 * DAY,
  to: T0,
  basisDays: 84,
  points: 85,
  used: 44,
  fitted: 44.3,
  ratePerDay: 0.056,
  rateLow: 0.036,
  rateHigh: 0.061,
  to90: { days: 810, early: 746, late: 1267 },
  to100: { days: 988, early: 909, late: 1544 },
  confidence: "fair",
  ...over,
});

describe("dailyWrites", () => {
  it("gives the bytes written per day, skipping resets and long gaps", () => {
    const s: HealthSample[] = [];
    for (let i = 0; i <= 12; i++) {
      s.push({ t: T0 + i * 6 * 3600, w: 1e12 + i * 10e9 });
    }
    s.push({ t: T0 + 13 * 6 * 3600, w: 5e9 }); // another counter: starts over
    s.push({ t: T0 + 14 * 6 * 3600, w: 15e9 });
    s.push({ t: T0 + 30 * DAY, w: 1e15 }); // after a month away: not a day's writes
    const got = dailyWrites(s);
    expect(got.length).toBe(4);
    for (const p of got) {
      expect(p.v).toBeCloseTo(40e9, -6);
    }
  });

  it("needs two readings", () => {
    expect(dailyWrites([{ t: T0, w: 5 }])).toEqual([]);
    expect(dailyWrites([])).toEqual([]);
  });

  it("widens the buckets to at most maxBuckets", () => {
    const s: HealthSample[] = [];
    for (let d = 0; d < 400; d++) {
      s.push({ t: T0 + d * DAY, w: d * 1e9 });
    }
    const got = dailyWrites(s, 100);
    expect(got.length).toBeLessThanOrEqual(101);
    expect(got[10]?.v).toBeCloseTo(1e9, -3);
  });
});

describe("dailyTemp and tempBand", () => {
  it("keeps the readings of a short history, with the ranges of merged days", () => {
    const s: HealthSample[] = [
      { t: T0, c: 30 },
      { t: T0 + DAY, c: 35, cn: 28, cx: 41 },
    ];
    expect(tempBand(s)).toEqual([{ t: T0 + DAY, lo: 28, hi: 41 }]);
    expect(dailyTemp(s).line).toEqual([
      { t: T0, v: 30 },
      { t: T0 + DAY, v: 35 },
    ]);
  });

  it("gives each day's median and range over a longer one", () => {
    const s: HealthSample[] = [];
    for (let d = 0; d < 20; d++) {
      [30, 40, 50, 36].forEach((c, i) => s.push({ t: T0 + d * DAY + i * 6 * 3600, c }));
    }
    s.push({ t: T0 + 20 * DAY, c: 45, cn: 20, cx: 60 });
    const { line, band } = dailyTemp(s);
    expect(line[0]).toEqual({ t: T0 + DAY / 2, v: 38 });
    expect(band[0]).toEqual({ t: T0 + DAY / 2, lo: 30, hi: 50 });
    // Today's single reading is folded into yesterday.
    expect(line.length).toBe(20);
    expect(band[19]).toEqual({ t: T0 + 19 * DAY + DAY / 2, lo: 20, hi: 60 });
  });
});

describe("counterSeries", () => {
  it("charts the counters above zero, lists those at zero", () => {
    const s: HealthSample[] = [
      { t: T0, p: 0, r: 0, crc: 2, x: 0, us: 10 },
      { t: T0 + DAY, p: 4, r: 0, crc: 2, x: 0, us: 10 },
    ];
    const { shown, zero } = counterSeries(s);
    expect(shown.map((c) => [c.key, c.last, c.rose])).toEqual([
      ["p", 4, true],
      ["crc", 2, false],
    ]);
    expect(zero).toEqual(["Uncorrectable sectors", "Reallocated sectors"]);
  });

  it("shows unsafe shutdowns only when they rose", () => {
    const s: HealthSample[] = [
      { t: T0, us: 10 },
      { t: T0 + DAY, us: 12 },
    ];
    expect(counterSeries(s).shown.map((c) => c.key)).toEqual(["us"]);
  });
});

describe("hoursPerDay", () => {
  it("is the power-on hours gained per day", () => {
    expect(
      hoursPerDay([
        { t: T0, h: 100 },
        { t: T0 + 10 * DAY, h: 180 },
      ]),
    ).toBe(8);
    expect(hoursPerDay([{ t: T0, h: 100 }])).toBeNull();
  });
});

describe("forecastText", () => {
  it("tells when 10% is left, with the likely range and the basis", () => {
    const t = forecastText(forecast());
    expect(t?.headline).toBe(
      "At the current rate, 10% of the rated endurance is left in ≈ 2.2 years (likely between 2.0 years and 3.5 years)",
    );
    expect(t?.basis).toBe("Based on 12 weeks of readings: a fair estimate.");
  });

  it("says when the range is open-ended", () => {
    const t = forecastText(forecast({ to90: { days: 300, early: 200, late: null }, confidence: "rough" }));
    expect(t?.headline).toContain("≈ 10 months (7 months at the earliest)");
    expect(t?.basis).toContain("a rough estimate");
  });

  it("tells a drive past 90% or used up", () => {
    expect(forecastText(forecast({ used: 93, to90: { days: 0, early: 0, late: 0 } }))?.headline).toBe(
      "10% or less of the rated endurance is left: at the current rate all of it is used in ≈ 2.7 years",
    );
    expect(
      forecastText(forecast({ used: 101, to90: { days: 0, early: 0, late: 0 }, to100: { days: 0, early: 0, late: 0 } }))
        ?.headline,
    ).toBe("The rated endurance is used up (101% used)");
  });

  it("explains why there is no forecast", () => {
    expect(forecastText(forecast({ available: false, reason: "short", basisDays: 4.2 }))?.basis).toBe(
      "It needs readings over at least a week; the history covers 4 days so far.",
    );
    expect(forecastText(forecast({ available: false, reason: "no-wear", basisDays: 200 }))?.headline).toBe(
      "No measurable wear over 7 months",
    );
    expect(forecastText(forecast({ available: false, reason: "no-data" }))).toBeNull();
  });
});

describe("spans", () => {
  it("formats spans of days", () => {
    expect(spanText(1)).toBe("1 day");
    expect(spanText(20)).toBe("3 weeks");
    expect(spanText(200)).toBe("7 months");
    expect(spanText(4000)).toBe("11 years");
    expect(etaDays(30 * 365)).toBe("more than 20 years");
  });
});

describe("projection", () => {
  it("draws the fitted line and its range ahead of the last reading", () => {
    const p = projection(forecast(), 100);
    expect(p?.mid[0]).toEqual({ t: T0, v: 44.3 });
    expect(p?.mid[12]?.t).toBe(T0 + 100 * DAY);
    expect(p?.mid[12]?.v).toBeCloseTo(49.9);
    expect(p?.lo[12]?.v).toBeLessThan(p?.mid[12]?.v ?? 0);
    expect(p?.hi[12]?.v).toBeGreaterThan(p?.mid[12]?.v ?? 0);
    expect(projection(forecast({ available: false }), 100)).toBeNull();
  });

  it("projects to 10% left when it is near", () => {
    expect(projectionDays(forecast(), 240)).toBe(84);
    expect(projectionDays(forecast({ to90: { days: 200, early: 150, late: 300 } }), 240)).toBe(200);
    expect(projectionDays(forecast({ available: false }), 240)).toBe(0);
  });
});

describe("intRange", () => {
  it("keeps whole-number ticks", () => {
    expect(intRange(0, 7, 3).ticks.every((t) => Number.isInteger(t))).toBe(true);
    expect(intRange(42, 46, 3).ticks.every((t) => Number.isInteger(t))).toBe(true);
    expect(intRange(0, 40, 3).ticks).toEqual([0, 20, 40]);
  });
});

describe("wearAxis", () => {
  const fits = (a: { lo: number; hi: number }, lo: number, hi: number) => {
    expect(a.lo).toBeLessThanOrEqual(lo);
    expect(a.hi).toBeGreaterThanOrEqual(hi);
    expect(a.hi).toBeGreaterThan(a.lo);
  };
  it("cuts a far forecast off at 110%", () => {
    const a = wearAxis([40, 50], 400);
    fits(a, 40, 50);
    expect(a.hi).toBeLessThan(150); // 110, rounded up to a whole tick
  });
  it("fits readings past 108% (NVMe goes up to 255)", () => {
    fits(wearAxis([120]), 120, 120);
    fits(wearAxis([255]), 255, 255);
    fits(wearAxis([100, 130], 150), 100, 130);
  });
});
