// @vitest-environment happy-dom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Settings } from "../../bindings/diskvis/internal/settings/models";

const Disk = vi.hoisted(() => ({ GetSettings: vi.fn(), SetWindowDark: vi.fn() }));
vi.mock("./api", () => ({ Disk }));
vi.mock("../../bindings/events", () => ({ SettingsChanged: "settings" }));
vi.mock("@wailsio/runtime", () => ({ Events: { On: () => () => undefined } }));

import { useSettingsState } from "./settings";

afterEach(cleanup);

describe("useSettingsState", () => {
  it("reports a failed load and loads again on reload", async () => {
    const loaded = { display: { theme: "light", units: "binary" } } as unknown as Settings;
    Disk.GetSettings.mockRejectedValueOnce(new Error("settings.json is damaged")).mockResolvedValueOnce(loaded);
    Disk.SetWindowDark.mockResolvedValue(undefined);
    const { result } = renderHook(() => useSettingsState());
    await act(() => Promise.resolve());
    expect(result.current.settings).toBeNull();
    expect(result.current.error).toBe("settings.json is damaged");

    await act(() => result.current.reload());
    expect(result.current.settings).toBe(loaded);
    expect(result.current.error).toBeNull();
  });
});
