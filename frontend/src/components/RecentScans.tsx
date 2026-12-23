import { FileClock, Globe } from "lucide-react";
import type { RecentScan } from "../lib/api";
import { formatBytes, formatCount } from "../lib/format";
import { formatTaken } from "../lib/snapshots";
import { Name } from "./Name";
import { displayName } from "../lib/display";

/** One line about a saved scan: when, how big, where it was made. */
function detail(s: RecentScan) {
  const parts = [formatTaken(s.takenAt), formatBytes(s.bytes), `${formatCount(s.files)} files`];
  if (s.remote) {
    parts.push(s.host ? `on ${s.host}` : "from another computer");
  }
  if (s.cancelled) {
    parts.push("stopped early");
  }
  return parts.join(" · ");
}

function hint(s: RecentScan) {
  return `${displayName(s.path)}\nOpens instantly, without scanning again. Use Rescan to see what changed since.`;
}

/** The welcome screen's list of saved scans, which open without scanning. */
export function RecentScansSection({ scans, onOpen }: { scans: RecentScan[]; onOpen: (path: string) => void }) {
  if (scans.length === 0) {
    return null;
  }
  return (
    <>
      <h2 className="mt-8 mb-2 text-[12px] font-semibold text-fg-muted">Recent scans</h2>
      <ul className="divide-y divide-line overflow-hidden rounded-lg border border-line bg-raised">
        {scans.map((s) => (
          <li key={s.path}>
            <button
              title={hint(s)}
              onClick={() => {
                onOpen(s.path);
              }}
              className="flex w-full items-center gap-3 px-4 py-2.5 text-left focus-ring transition-colors hover:bg-sunken active:bg-pressed"
            >
              {s.remote ? (
                <Globe className="size-5 shrink-0 text-fg-subtle" strokeWidth={1.5} />
              ) : (
                <FileClock className="size-5 shrink-0 text-fg-subtle" strokeWidth={1.5} />
              )}
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium">
                  <Name text={s.rootPath} />
                </span>
                <span className="tabular block truncate text-[12px] text-fg-subtle">{detail(s)}</span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </>
  );
}

/** The saved scans in the Drives menu (menu items of the open menu). */
export function RecentScansMenuItems({ scans, onOpen }: { scans: RecentScan[]; onOpen: (path: string) => void }) {
  if (scans.length === 0) {
    return null;
  }
  return (
    <>
      <div role="separator" className="my-1 h-px bg-line" />
      <div className="px-2.5 pt-1 pb-0.5 text-[11px] font-semibold text-fg-subtle">Recent scans</div>
      {scans.map((s) => (
        <button
          key={s.path}
          role="menuitem"
          title={hint(s)}
          className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left outline-none hover:bg-hover focus-visible:bg-hover"
          onClick={() => {
            onOpen(s.path);
          }}
        >
          {s.remote ? (
            <Globe className="size-4 shrink-0 text-fg-subtle" strokeWidth={1.75} />
          ) : (
            <FileClock className="size-4 shrink-0 text-fg-subtle" strokeWidth={1.75} />
          )}
          <span className="min-w-0 flex-1">
            <span className="block truncate">
              <Name text={s.rootPath} />
            </span>
            <span className="tabular block truncate text-[11px] text-fg-subtle">{detail(s)}</span>
          </span>
        </button>
      ))}
    </>
  );
}
