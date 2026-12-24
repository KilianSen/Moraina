// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const Disk = vi.hoisted(() => ({ ExportReport: vi.fn(), CopyTreeText: vi.fn() }));
vi.mock("../lib/api", () => ({ Disk }));

import { ExportDialog } from "./ExportDialog";

const settle = () => act(() => Promise.resolve());

beforeEach(() => {
  localStorage.clear();
  Disk.ExportReport.mockReset();
  Disk.CopyTreeText.mockReset();
});
afterEach(cleanup);

function dialog() {
  render(<ExportDialog generation={1} id={2} name="C:\\Data" mode="size" initialFormat="html" onClose={vi.fn()} />);
}

describe("ExportDialog", () => {
  it("disables its controls while saving, then focuses Done", async () => {
    let finish: (path: string) => void = () => undefined;
    Disk.ExportReport.mockReturnValue(
      new Promise<string>((resolve) => {
        finish = resolve;
      }),
    );
    dialog();
    fireEvent.click(screen.getByRole("button", { name: "Save…" }));
    expect(screen.getByLabelText<HTMLSelectElement>("Folder depth").disabled).toBe(true);
    expect(screen.getByRole<HTMLButtonElement>("radio", { name: "CSV" }).disabled).toBe(true);
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "Cancel" }).disabled).toBe(true);

    finish("C:\\report.html");
    await settle();
    expect(screen.getByRole("status").textContent).toMatch(/Saved to C:\\report\.html/);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Done" }));
  });

  it("puts focus back on the button to try again after an error", async () => {
    Disk.ExportReport.mockRejectedValue(new Error("Access is denied."));
    dialog();
    fireEvent.click(screen.getByRole("button", { name: "Save…" }));
    await settle();
    await settle();
    expect(screen.getByRole("alert").textContent).toBe("Access is denied.");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Save…" }));
  });
});
