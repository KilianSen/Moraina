// @vitest-environment happy-dom
import { act, cleanup, render, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { type Settings, type SettingsState, Units } from "../lib/settings";
import { setUnits } from "../lib/format";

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

// Every row is rendered (happy-dom lays nothing out, so the real one shows none).
vi.mock("@tanstack/react-virtual", () => ({
  useVirtualizer: (o: { count: number; estimateSize: () => number }) => ({
    getVirtualItems: () =>
      Array.from({ length: o.count }, (_, index) => ({ index, key: index, start: index * o.estimateSize() })),
    getTotalSize: () => o.count * o.estimateSize(),
    measure: () => undefined,
    scrollToIndex: () => undefined,
  }),
}));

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
  localStorage.setItem("moraina.tab", JSON.stringify("files"));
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

/** A ScanView's props, for a tab asked to show request. */
const viewProps = (request: { seq: number; kind: "scan" | "open"; path: string } | null) => ({
  tabKey: 1,
  active: true,
  request,
  startup: null,
  prefs,
  volumes: [],
  onRefreshVolumes: vi.fn(),
  histories: new Map(),
  recentScans: [],
  tabCount: 1,
  otherTabs: [],
  onState: vi.fn(),
  onOpenInNewTab: vi.fn(),
  onHistory: vi.fn(),
  onHealth: vi.fn(),
  sameRoot: (a: string, b: string) => a === b,
});

const flush = async () => {
  for (let i = 0; i < 4; i++) {
    await act(() => Promise.resolve());
  }
};

describe("ScanView, two scans asked for in an empty tab", () => {
  // Both go out with replace 0 (nothing shown yet), so the backend opens both:
  // the one that is not shown must be closed, or it runs on unseen.
  it("closes the first scan when it answers after the second one", async () => {
    let answerSlow: (v: unknown) => void = () => undefined;
    answers.set("StartScan", (path: unknown) =>
      path === "\\\\nas\\share"
        ? new Promise((r) => {
            answerSlow = r;
          })
        : { generation: 6, rootId: 1, rootPath: "C:\\", snapshot: null },
    );
    const view = render(<ScanView {...viewProps({ seq: 1, kind: "scan", path: "\\\\nas\\share" })} />);
    await flush();
    view.rerender(<ScanView {...viewProps({ seq: 2, kind: "scan", path: "C:\\" })} />);
    await flush();
    answerSlow({ generation: 5, rootId: 1, rootPath: "\\\\nas\\share", snapshot: null });
    await flush();
    expect(calls.filter((c) => c.name === "StartScan").map((c) => c.args[1])).toEqual([0, 0]);
    expect(calls.filter((c) => c.name === "CloseScan").map((c) => c.args)).toEqual([[5]]);
  });

  it("closes the first scan when the second one answers after it", async () => {
    const answer = new Map<unknown, (v: unknown) => void>();
    answers.set(
      "StartScan",
      (path: unknown) =>
        new Promise((r) => {
          answer.set(path, r);
        }),
    );
    const view = render(<ScanView {...viewProps({ seq: 1, kind: "scan", path: "D:\\" })} />);
    await flush();
    view.rerender(<ScanView {...viewProps({ seq: 2, kind: "scan", path: "C:\\" })} />);
    await flush();
    answer.get("D:\\")?.({ generation: 5, rootId: 1, rootPath: "D:\\", snapshot: null });
    await flush();
    answer.get("C:\\")?.({ generation: 6, rootId: 1, rootPath: "C:\\", snapshot: null });
    await flush();
    expect(calls.filter((c) => c.name === "CloseScan").map((c) => c.args)).toEqual([[5]]);
  });

  it("does not close the scan a rescan replaced, which the backend closed itself", async () => {
    let next = 5;
    answers.set("StartScan", () => ({ generation: next++, rootId: 1, rootPath: "C:\\", snapshot: null }));
    const view = render(<ScanView {...viewProps({ seq: 1, kind: "scan", path: "C:\\" })} />);
    await flush();
    view.rerender(<ScanView {...viewProps({ seq: 2, kind: "scan", path: "C:\\" })} />);
    await flush();
    expect(calls.filter((c) => c.name === "StartScan").map((c) => c.args[1])).toEqual([0, 5]);
    expect(calls.filter((c) => c.name === "CloseScan")).toEqual([]);
  });
});

describe("ScanView units", () => {
  it("shows the tree's sizes in the units just chosen", async () => {
    answers.set("StartScan", () => ({ generation: 5, rootId: 1, rootPath: "C:\\", snapshot: null }));
    answers.set("Progress", () => progress(5, true));
    const row = {
      id: 1,
      parent: 1,
      name: "C:\\",
      isDir: true,
      size: 1_500_000,
      alloc: 1_500_000,
      files: 1,
      dirs: 0,
      mtime: 0,
      error: false,
      link: false,
      linkTarget: "",
      mount: false,
      hasChildren: false,
      depth: 0,
      expanded: true,
      parentSize: 1_500_000,
      more: 0,
      file: "",
    };
    answers.set("Rows", () => [row]);
    // The settings App hands down; App also sets the units formatBytes uses.
    const withUnits = (units: Units): SettingsState => ({
      ...prefs,
      settings: {
        display: { units },
        treemap: {},
        fileActions: {},
        elevation: {},
        cleanup: {},
        duplicates: {},
      } as unknown as Settings,
    });
    setUnits("binary");
    const view = render(
      <ScanView {...viewProps({ seq: 1, kind: "scan", path: "C:\\" })} prefs={withUnits(Units.UnitsBinary)} />,
    );
    await flush();
    const tree = () => document.querySelector("[role='tree']")?.textContent ?? "";
    expect(tree()).toContain("1.43 MiB");
    setUnits("decimal");
    view.rerender(
      <ScanView {...viewProps({ seq: 1, kind: "scan", path: "C:\\" })} prefs={withUnits(Units.UnitsDecimal)} />,
    );
    await flush();
    setUnits("binary");
    expect(tree()).toContain("1.50 MB");
  });
});

describe("ScanView view shortcuts and the search", () => {
  const altDigit = (n: number) => {
    act(() => {
      document.body.dispatchEvent(
        new KeyboardEvent("keydown", { key: String(n), code: `Digit${n}`, altKey: true, bubbles: true }),
      );
    });
  };
  const selected = () => document.querySelector("[role='tab'][aria-selected='true']")?.textContent ?? "";
  const searchBox = () => document.querySelector<HTMLInputElement>("input[role='searchbox']");

  it("goes back to the view Search was entered from by Alt+9, not to an older one", async () => {
    answers.set("StartScan", () => ({ generation: 5, rootId: 1, rootPath: "C:\\", snapshot: null }));
    answers.set("Progress", () => progress(5, true));
    render(<ScanView {...viewProps({ seq: 1, kind: "scan", path: "C:\\" })} />);
    await flush();
    altDigit(2);
    expect(selected()).toContain("Largest files");
    // Ctrl+F from Largest files, then Alt+1 (Treemap), then Alt+9 (Search).
    act(() => {
      document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "f", ctrlKey: true, bubbles: true }));
    });
    await flush();
    expect(selected()).toContain("Search");
    altDigit(1);
    await flush();
    expect(selected()).toContain("Treemap");
    altDigit(9);
    await flush();
    expect(selected()).toContain("Search");
    // Alt+9 puts the focus in the search box, as Ctrl+F does.
    expect(document.activeElement).toBe(searchBox());
    // Escape on the empty box: back to the Treemap, where Search was entered from.
    act(() => {
      searchBox()?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    await flush();
    expect(selected()).toContain("Treemap");
  });
});

describe("ScanView in the title bar", () => {
  it("puts its location and actions in the title bar while it is the tab shown, and takes them away in the background", async () => {
    answers.set("StartScan", () => ({ generation: 5, rootId: 1, rootPath: "C:\\", snapshot: null }));
    answers.set("Progress", () => progress(5, true));
    answers.set("Breadcrumbs", () => [{ id: 1, name: "C:\\" }]);
    const slot = document.createElement("div");
    document.body.append(slot);
    const props = { ...viewProps({ seq: 1, kind: "scan", path: "C:\\" }), barSlot: slot, openTabs: 2 };
    const view = render(<ScanView {...props} />);
    await flush();
    const group = within(slot).getByRole("group", { name: "This tab" });
    expect(within(group).getByRole("button", { name: "Up one level" })).toBeTruthy();
    expect(within(group).getByRole("navigation", { name: "Folder path" })).toBeTruthy();
    expect(within(group).getByRole("button", { name: /Rescan/ })).toBeTruthy();
    expect(within(group).getByRole("button", { name: /Scans/ })).toBeTruthy();
    expect(within(group).getByRole("button", { name: /Search/ })).toBeTruthy();
    // Not in the view itself: there is one bar, the title bar.
    expect(within(view.container).queryByRole("group", { name: "This tab" })).toBeNull();

    view.rerender(<ScanView {...props} active={false} />);
    expect(slot.childElementCount).toBe(0);
    view.rerender(<ScanView {...props} />);
    expect(within(slot).getByRole("group", { name: "This tab" })).toBeTruthy();
    view.unmount();
    expect(slot.childElementCount).toBe(0);
    slot.remove();
  });

  it("shows only the actions' icons, named, when many tabs share the title bar", async () => {
    answers.set("StartScan", () => ({ generation: 5, rootId: 1, rootPath: "C:\\", snapshot: null }));
    answers.set("Progress", () => progress(5, true));
    const slot = document.createElement("div");
    document.body.append(slot);
    render(<ScanView {...viewProps({ seq: 1, kind: "scan", path: "C:\\" })} barSlot={slot} openTabs={8} />);
    await flush();
    const search = within(slot).getByRole("button", { name: "Search" });
    expect(search.textContent).toBe("");
    expect(search.getAttribute("title")).toMatch(/Search this scan/);
    const rescan = within(slot).getByRole("button", { name: "Rescan" });
    expect(rescan.textContent).toBe("");
    slot.remove();
  });
});
