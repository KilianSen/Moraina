// @vitest-environment happy-dom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ProgressAnnouncer } from "./ProgressAnnouncer";

afterEach(cleanup);

describe("ProgressAnnouncer milestones", () => {
  it("change only at each quarter", () => {
    const seen = new Set<string>();
    const { rerender } = render(<ProgressAnnouncer running label="Mapping" frac={0} done="" />);
    for (let i = 0; i <= 1000; i++) {
      rerender(<ProgressAnnouncer running label="Mapping" frac={i / 1000} done="" />);
      seen.add(screen.getByRole("status").textContent);
    }
    expect([...seen]).toEqual(["Mapping…", "Mapping: 25%", "Mapping: 50%", "Mapping: 75%"]);
  });

  it("have no percentage while the total is unknown", () => {
    const { rerender } = render(<ProgressAnnouncer running label="Collecting" frac={null} done="" />);
    expect(screen.getByRole("status").textContent).toBe("Collecting…");
    rerender(<ProgressAnnouncer running label="Collecting" frac={Number.NaN} done="" />);
    expect(screen.getByRole("status").textContent).toBe("Collecting…");
  });
});

describe("ProgressAnnouncer", () => {
  it("says nothing before a run and the done text after one", () => {
    const { rerender } = render(<ProgressAnnouncer running={false} label="Mapping" frac={null} done="Done." />);
    const region = screen.getByRole("status");
    expect(region.textContent).toBe("");
    rerender(<ProgressAnnouncer running label="Mapping" frac={0.3} done="Done." />);
    expect(region.textContent).toBe("Mapping: 25%");
    rerender(<ProgressAnnouncer running label="Mapping" frac={0.31} done="Done." />);
    expect(region.textContent).toBe("Mapping: 25%");
    rerender(<ProgressAnnouncer running={false} label="Mapping" frac={1} done="Done." />);
    // The same element: a live region must stay mounted to be read.
    expect(screen.getByRole("status")).toBe(region);
    expect(region.textContent).toBe("Done.");
  });
});
