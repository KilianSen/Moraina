// @vitest-environment happy-dom
import { useState } from "react";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
  CancellablePromise: Promise,
  Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
  Events: { On: () => () => undefined },
}));

import type { AgeReport } from "../../bindings/diskvis/internal/scan/models";
import { Age } from "./Age";

afterEach(cleanup);

const folder = (id: number) => ({ id, path: `C:\\old\\f${id}`, size: 1e9, alloc: 1e9, files: 3, newest: 1 });
const REPORT = {
  buckets: [{ key: "old", label: "Older", query: "modified:>1y", files: 9, size: 3e9, alloc: 3e9 }],
  oldest: [folder(1), folder(2), folder(3)],
  staleBefore: 0,
} as unknown as AgeReport;

function View() {
  const [selectedId, setSelectedId] = useState(0);
  return (
    <Age
      report={REPORT}
      mode="size"
      rootPath="C:\old"
      selectedId={selectedId}
      staleMonths={6}
      onSearch={vi.fn()}
      onSelect={setSelectedId}
      onContextMenu={vi.fn()}
    />
  );
}

describe("Age, oldest large folders", () => {
  it("is one Tab stop; arrows, Home and End move and select", () => {
    render(<View />);
    const rows = within(screen.getByRole("listbox", { name: "Oldest large folders" })).getAllByRole("option");
    const [a, b, c] = rows as [HTMLElement, HTMLElement, HTMLElement];
    expect(rows.map((r) => r.tabIndex)).toEqual([0, -1, -1]);
    a.focus();
    // Focus alone does not select.
    expect(a.getAttribute("aria-selected")).toBe("false");
    fireEvent.keyDown(a, { key: "ArrowDown" });
    expect(document.activeElement).toBe(b);
    expect(b.getAttribute("aria-selected")).toBe("true");
    expect(rows.map((r) => r.tabIndex)).toEqual([-1, 0, -1]);
    fireEvent.keyDown(b, { key: "End" });
    expect(document.activeElement).toBe(c);
    fireEvent.keyDown(c, { key: "ArrowDown" }); // stays on the last
    expect(document.activeElement).toBe(c);
    fireEvent.keyDown(c, { key: "Home" });
    expect(document.activeElement).toBe(a);
    expect(a.getAttribute("aria-selected")).toBe("true");
  });
});
