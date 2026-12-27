// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { HealthReport, HealthSample, HealthTrendsData } from "../lib/api";

const healthTrends = vi.fn<(id: string, days: number, points: number) => Promise<HealthTrendsData>>();
vi.mock("../lib/api", () => ({ Health: { HealthTrends: (...a: [string, number, number]) => healthTrends(...a) } }));

import { HealthTrends } from "./HealthTrends";

afterEach(() => {
  cleanup();
  healthTrends.mockReset();
});

const DAY = 86400;
const NOW = 1_800_000_000;

function samples(days: number, f: (d: number) => Partial<HealthSample>): HealthSample[] {
  const out: HealthSample[] = [];
  for (let d = days; d >= 0; d--) {
    out.push({ t: NOW - d * DAY, ...f(days - d) });
  }
  return out;
}

const data = (over: Partial<HealthTrendsData> = {}): HealthTrendsData => ({
  samples: samples(30, (d) => ({ c: 40 + (d % 3), u: 40 + Math.floor(d / 10), w: 1e12 + d * 20e9, p: 0, r: 0 })),
  first: NOW - 240 * DAY,
  total: 900,
  warnings: [],
  tempLimit: 70,
  forecast: {
    available: true,
    reason: "",
    from: NOW - 84 * DAY,
    to: NOW,
    basisDays: 84,
    points: 85,
    used: 43,
    fitted: 43.5,
    ratePerDay: 0.1,
    rateLow: 0.08,
    rateHigh: 0.12,
    to90: { days: 465, early: 388, late: 581 },
    to100: { days: 565, early: 471, late: 706 },
    confidence: "good",
  },
  ...over,
});

const report = (over: Partial<HealthReport> = {}) =>
  ({
    id: "d1",
    readAt: NOW,
    historyOn: true,
    summary: { samples: 900, since: NOW - 240 * DAY, writeRate: 20e9, wearRate: 36, daysLeft: 565, baseline: null },
    health: { tempCritical: 80, availableSpareThreshold: null },
    ...over,
  }) as HealthReport;

function show(r = report()) {
  render(<HealthTrends report={r} now={NOW} onOpenSettings={vi.fn()} onError={vi.fn()} />);
}

describe("HealthTrends", () => {
  it("shows the forecast and the charts that have data", async () => {
    healthTrends.mockResolvedValue(data());
    show();
    expect(await screen.findByText(/10% of the rated endurance is left in ≈ 15 months/)).toBeTruthy();
    expect(screen.getByText("Based on 12 weeks of readings: a firm estimate.")).toBeTruthy();
    const charts = screen.getAllByRole("img").map((e) => e.getAttribute("aria-label") ?? "");
    expect(charts.map((l) => l.split(":")[0])).toEqual([
      "Temperature",
      "Data written per day",
      "Wear (rated endurance used)",
    ]);
    expect(charts[2]).toContain("with the forecast");
    // Counters at 0 get a line, not a chart.
    expect(
      screen.getByText("Pending sectors and reallocated sectors stayed at 0: no errors over this time."),
    ).toBeTruthy();
    expect(healthTrends).toHaveBeenCalledWith("d1", 30, 400);
  });

  it("asks again for another time range", async () => {
    healthTrends.mockResolvedValue(data());
    show();
    await screen.findByText(/10% of the rated endurance/);
    fireEvent.click(screen.getByRole("radio", { name: "1 y" }));
    await waitFor(() => {
      expect(healthTrends).toHaveBeenLastCalledWith("d1", 365, 400);
    });
    fireEvent.click(screen.getByRole("radio", { name: "All" }));
    await waitFor(() => {
      expect(healthTrends).toHaveBeenLastCalledWith("d1", 0, 400);
    });
  });

  it("shows warnings and charts rising counters", async () => {
    healthTrends.mockResolvedValue(
      data({
        samples: samples(30, (d) => ({ c: 38, p: d > 25 ? (d - 25) * 4 : 0 })),
        forecast: { ...data().forecast, available: false, reason: "no-data" },
        warnings: [
          {
            kind: "pending",
            level: "warn",
            title: "Pending sectors are rising",
            text: "Pending sectors went from 0 to 20 in the last week.",
            from: 0,
            to: 20,
            since: NOW - 7 * DAY,
          },
        ],
      }),
    );
    show();
    const list = await screen.findByRole("list", { name: "Getting worse" });
    expect(list.textContent).toContain("Pending sectors are rising.");
    const charts = screen.getAllByRole("img", { name: /^Pending sectors/ });
    expect(charts[0]?.getAttribute("aria-label")).toContain("rose to 20");
  });

  it("explains a short history and offers the readings as a table", async () => {
    healthTrends.mockResolvedValue(
      data({
        samples: samples(4, () => ({ c: 35, u: 3 })),
        total: 17,
        forecast: { ...data().forecast, available: false, reason: "short", basisDays: 4 },
      }),
    );
    show();
    expect(await screen.findByText("Not enough history for a wear forecast yet")).toBeTruthy();
    expect(screen.getByText("Readings as a table (5)")).toBeTruthy();
    expect(screen.getAllByRole("row").length).toBe(6);
  });

  it("offers to turn the history on when it is off", async () => {
    healthTrends.mockResolvedValue(data({ samples: [], total: 0 }));
    const onOpenSettings = vi.fn();
    render(
      <HealthTrends
        report={report({ historyOn: false })}
        now={NOW}
        onOpenSettings={onOpenSettings}
        onError={vi.fn()}
      />,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Turn it on in Settings" }));
    expect(onOpenSettings).toHaveBeenCalledTimes(1);
  });

  it("reports a failed fetch", async () => {
    healthTrends.mockRejectedValue(new Error("gone"));
    const onError = vi.fn();
    render(<HealthTrends report={report()} now={NOW} onOpenSettings={vi.fn()} onError={onError} />);
    await waitFor(() => {
      expect(onError).toHaveBeenCalledWith("gone");
    });
  });
});
