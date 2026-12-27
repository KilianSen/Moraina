// @vitest-environment happy-dom
import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { DriveVerdict } from "./api";

const mocks = vi.hoisted(() => ({
  KnownHealth: vi.fn(),
  handler: null as ((ev: { data: unknown }) => void) | null,
}));
vi.mock("@wailsio/runtime", () => ({
  Events: {
    On: (_name: string, cb: (ev: { data: unknown }) => void) => {
      mocks.handler = cb;
      return () => undefined;
    },
  },
}));
vi.mock("./api", () => ({ Health: { KnownHealth: mocks.KnownHealth }, HealthChanged: "health" }));

import { useKnownHealth } from "./knownHealth";

const verdict = (id: string) => ({ id }) as unknown as DriveVerdict;

describe("useKnownHealth", () => {
  it("keeps a newer event over a slower ask", async () => {
    let answer: (v: DriveVerdict[]) => void = () => undefined;
    mocks.KnownHealth.mockReturnValue(
      new Promise<DriveVerdict[]>((r) => {
        answer = r;
      }),
    );
    const { result } = renderHook(() => useKnownHealth(null));
    act(() => {
      mocks.handler?.({ data: [verdict("new")] });
    });
    await act(async () => {
      answer([verdict("old")]);
      await Promise.resolve();
    });
    expect(result.current.known.map((v) => v.id)).toEqual(["new"]);
  });
});
