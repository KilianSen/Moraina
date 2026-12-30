// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { RecentScan } from "../../bindings/moraina/internal/app/models";

const Disk = vi.hoisted(() => ({ Baselines: vi.fn() }));
vi.mock("../lib/api", () => ({ Disk }));
vi.mock("@wailsio/runtime", () => ({ Events: { On: () => () => undefined } }));
vi.mock("./Chrome", () => ({
  Button: ({ label, onClick }: { label: string; onClick: () => void }) => <button onClick={onClick}>{label}</button>,
}));

import { ScanMenu } from "./ScanMenu";

afterEach(cleanup);

const scan = (path: string, takenAt: number) => ({ path, takenAt, bytes: 1, remote: false, host: "" }) as RecentScan;

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

describe("ScanMenu", () => {
  it("shows the earlier scans of the newest opening, not a late answer of an earlier one", async () => {
    const first = deferred<RecentScan[]>();
    const second = deferred<RecentScan[]>();
    Disk.Baselines.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    render(
      <ScanMenu
        generation={1}
        hasScan
        finished
        comparing={false}
        onOpenFile={vi.fn()}
        onSave={vi.fn()}
        onCompare={vi.fn()}
        onCompareFile={vi.fn()}
        onStopCompare={vi.fn()}
      />,
    );
    const toggle = screen.getByRole("button", { name: "Scans" });
    fireEvent.click(toggle); // open
    fireEvent.click(toggle); // close
    fireEvent.click(toggle); // open again
    await act(async () => {
      second.resolve([scan("C:\\new.moraina", Date.UTC(2026, 0, 2))]);
      await second.promise;
    });
    await act(async () => {
      first.resolve([]); // the answer to the first opening, late
      await first.promise;
    });
    const item = screen.getByRole("menuitem", { name: /Compare with previous scan/ });
    expect(item.hasAttribute("disabled")).toBe(false);
  });
});
