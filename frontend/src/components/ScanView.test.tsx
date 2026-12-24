// @vitest-environment happy-dom
import { act, cleanup, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SettingsState } from "../lib/settings";

// Every binding call answers null unless a test says otherwise; events are
// delivered by hand.
const answers = vi.hoisted(() => new Map<string, (...args: unknown[]) => unknown>());
const calls = vi.hoisted(() => [] as { name: string; args: unknown[] }[]);
const listeners = vi.hoisted(() => new Map<string, Set<(ev: { data: unknown }) => void>>());
vi.mock("@wailsio/runtime", () => {
  const stub = (): unknown =>
    new Proxy(() => Promise.resolve(null), {
      get: (_t, k) => (k === "then" ? undefined : stub()),
      apply: () => Promise.resolve(null),
    });
  return {
    Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
    CancellablePromise: Promise,
    Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
    Clipboard: { SetText: () => Promise.resolve() },
    Window: stub(),
    System: stub(),
    Browser: stub(),
    Events: {
      On: (name: string, cb: (ev: { data: unknown }) => void) => {
        const set = listeners.get(name) ?? new Set();
        set.add(cb);
        listeners.set(name, set);
        return () => set.delete(cb);
      },
      Emit: () => Promise.resolve(),
    },
  };
});
vi.mock("../lib/api", async (importOriginal) => {
  const real = await importOriginal<Record<string, unknown>>();
  const Disk = new Proxy(
    {},
    {
      get:
        (_t, name: string) =>
        (...args: unknown[]) => {
          calls.push({ name, args });
          const answer = answers.get(name);
          return Promise.resolve(answer ? answer(...args) : null);
        },
    },
  );
  return { ...real, Disk };
});

import { ScanView, type TabState } from "./ScanView";
import { type Progress, ScanProgress } from "../lib/api";

const prefs: SettingsState = {
  settings: null,
  stored: null,
  update: () => Promise.resolve(null),
  reset: () => Promise.resolve(null),
  error: null,
  reload: () => Promise.resolve(),
};

function emit(name: unknown, data: unknown) {
  for (const cb of listeners.get(String(name)) ?? []) {
    cb({ data });
  }
}

const progress = (generation: number, done: boolean): Progress => ({
  generation,
  rootPath: "C:\\",
  done,
  cancelled: false,
  files: 10,
  dirs: 2,
  bytes: 1000,
  alloc: 1000,
  errors: 0,
  denied: 0,
  elapsedMs: 5,
  current: "C:\\Windows",
  method: "walk",
  memory: 0,
});

beforeEach(() => {
  answers.clear();
  calls.length = 0;
  listeners.clear();
  localStorage.clear();
  localStorage.setItem("diskvis.tab", JSON.stringify("files"));
});
afterEach(cleanup);

describe("ScanView", () => {
  it("goes from starting to scanning to done, and closes its scan with the tab", async () => {
    answers.set("StartScan", () => ({ generation: 5, rootId: 1, rootPath: "C:\\", snapshot: null }));
    answers.set("Progress", () => progress(5, false));
    const states: (TabState | null)[] = [];
    const onState = vi.fn((_key: number, s: TabState | null) => {
      states.push(s);
    });
    const view = render(
      <ScanView
        tabKey={1}
        active
        request={{ seq: 1, kind: "scan", path: "C:\\" }}
        startup={null}
        prefs={prefs}
        volumes={[]}
        onRefreshVolumes={vi.fn()}
        histories={new Map()}
        recentScans={[]}
        tabCount={1}
        otherTabs={[]}
        onState={onState}
        onOpenInNewTab={vi.fn()}
        onHistory={vi.fn()}
        onHealth={vi.fn()}
        sameRoot={(a, b) => a === b}
      />,
    );
    expect(states.some((s) => s?.starting === "C:\\")).toBe(true);
    for (let i = 0; i < 4; i++) {
      await act(() => Promise.resolve());
    }
    expect(calls.find((c) => c.name === "StartScan")?.args).toEqual(["C:\\", 0]);
    expect(states.at(-1)).toMatchObject({ generation: 5, starting: null, scanning: true, done: false });

    // A progress event of another scan changes nothing; this scan's "done" ends it.
    act(() => {
      emit(ScanProgress, progress(4, true));
    });
    expect(states.at(-1)).toMatchObject({ scanning: true });
    act(() => {
      emit(ScanProgress, progress(5, true));
    });
    expect(states.at(-1)).toMatchObject({ generation: 5, scanning: false, done: true });

    view.unmount();
    expect(calls.some((c) => c.name === "CloseScan" && c.args[0] === 5)).toBe(true);
  });

  it("switches the view with Alt+1 to Alt+9 by the key's place, as Option+digit types other characters on macOS", async () => {
    answers.set("StartScan", () => ({ generation: 5, rootId: 1, rootPath: "C:\\", snapshot: null }));
    answers.set("Progress", () => progress(5, true));
    render(
      <ScanView
        tabKey={1}
        active
        request={{ seq: 1, kind: "scan", path: "C:\\" }}
        startup={null}
        prefs={prefs}
        volumes={[]}
        onRefreshVolumes={vi.fn()}
        histories={new Map()}
        recentScans={[]}
        tabCount={1}
        otherTabs={[]}
        onState={vi.fn()}
        onOpenInNewTab={vi.fn()}
        onHistory={vi.fn()}
        onHealth={vi.fn()}
        sameRoot={(a, b) => a === b}
      />,
    );
    for (let i = 0; i < 4; i++) {
      await act(() => Promise.resolve());
    }
    const selected = () => document.querySelector("[role='tab'][aria-selected='true']")?.textContent;
    // Option+2, then Option+1 on a US Mac keyboard: "™" and "¡", codes Digit2 and Digit1.
    act(() => {
      document.body.dispatchEvent(
        new KeyboardEvent("keydown", { key: "™", code: "Digit2", altKey: true, bubbles: true }),
      );
    });
    expect(selected()).toContain("Largest files");
    act(() => {
      document.body.dispatchEvent(
        new KeyboardEvent("keydown", { key: "¡", code: "Digit1", altKey: true, bubbles: true }),
      );
    });
    expect(selected()).toContain("Treemap");
    act(() => {
      document.body.dispatchEvent(
        new KeyboardEvent("keydown", { key: "3", code: "Digit3", altKey: true, bubbles: true }),
      );
    });
    expect(selected()).toContain("File types");
    expect(document.querySelector("[role='tab'][aria-selected='true']")?.getAttribute("title")).toBe(
      "File types (Alt+3)",
    );
  });
});
