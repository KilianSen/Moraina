// @vitest-environment happy-dom
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ExtStat } from "../../bindings/diskvis/internal/scan/models";

vi.mock("../lib/api", () => ({
  sizeOf: (x: { size: number; alloc: number }, mode: string) => (mode === "alloc" ? x.alloc : x.size),
}));

import { FileTypes } from "./FileTypes";

afterEach(cleanup);

const stat = (ext: string, size: number, count: number): ExtStat => ({ ext, size, alloc: size, count });

describe("FileTypes", () => {
  it("shows no NaN for a folder of empty files", () => {
    const { container } = render(<FileTypes stats={[stat(".log", 0, 3), stat("", 0, 1)]} mode="size" />);
    expect(container.innerHTML).not.toMatch(/NaN/);
    expect(container.textContent).toMatch(/\.log/);
  });

  it("marks hidden characters in an extension", () => {
    const { container } = render(<FileTypes stats={[stat(".txt\u202e", 10, 1)]} mode="size" />);
    expect(container.querySelector("bdi")).toBeTruthy();
    expect(container.textContent).not.toMatch(/\u202e/);
  });
});
