// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type * as Platform from "../lib/platform";
import { afterEach, describe, it, vi } from "vitest";

vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: () => Promise.resolve(null), ByName: () => Promise.resolve(null) },
  CancellablePromise: Promise,
  Create: new Proxy({}, { get: () => () => (x: unknown) => x }),
  Events: { On: () => () => undefined },
}));
const platform = vi.hoisted(() => ({ mac: false }));
vi.mock("../lib/platform", async (importOriginal) => ({
  ...(await importOriginal<typeof Platform>()),
  get isMac() {
    return platform.mac;
  },
}));

import type { CleanupGroup } from "../lib/api";
import { useSelection } from "../lib/selection";
import { expectArrowKeys } from "../test/arrowKeys";
import { Cleanup } from "./Cleanup";

afterEach(() => {
  cleanup();
  platform.mac = false;
});

const item = (id: number) => ({ id, path: `C:\\data\\cache${id}`, isDir: true, size: 100, alloc: 100, newest: 0 });

const GROUPS = [
  {
    rule: {
      id: "caches",
      name: "Caches",
      description: "Rebuilt when needed.",
      safety: "safe",
      command: "",
      contentsOnly: false,
      olderThanDays: 0,
      noTrash: false,
    },
    count: 3,
    size: 300,
    alloc: 300,
    stale: 0,
    staleSize: 0,
    staleAlloc: 0,
    newest: 0,
    items: [item(1), item(2), item(3)],
  },
] as unknown as CleanupGroup[];

function View() {
  const sel = useSelection(1, 99);
  return (
    <Cleanup
      groups={GROUPS}
      mode="size"
      rootPath="C:\data"
      sel={sel}
      scanning={false}
      staleMonths={6}
      onSelect={sel.only}
      onContextMenu={vi.fn()}
      onTrash={vi.fn()}
      onEmpty={vi.fn()}
      onError={vi.fn()}
      onIgnore={vi.fn()}
    />
  );
}

describe("Cleanup items", () => {
  it.each([false, true])("take arrow keys with modifiers, the platform's way (macOS: %s)", (mac) => {
    platform.mac = mac;
    render(<View />);
    fireEvent.click(screen.getByRole("button", { name: /Caches/ }));
    const rows = within(screen.getByRole("listbox", { name: "Caches" })).getAllByRole("option");
    const [a] = rows as [HTMLElement];
    fireEvent.mouseDown(a);
    a.focus();
    expectArrowKeys(mac, rows, () => document.activeElement as HTMLElement);
  });
});
