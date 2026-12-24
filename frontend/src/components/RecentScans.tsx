import { FileClock, FolderOpen, Globe } from "lucide-react";
import type { RecentScan } from "../lib/api";
import { formatTaken } from "../lib/snapshots";
import { savedDetail, savedHint } from "../lib/savedScans";
import { Name } from "./Name";

/** The icon of a saved scan: a snapshot (a clock on a file), or one made on another computer. */
export function SavedIcon({ scan, className }: { scan: RecentScan; className: string }) {
  return scan.remote ? (
    <Globe className={className} strokeWidth={1.5} />
  ) : (
    <FileClock className={className} strokeWidth={1.5} />
  );
}

/**
 * The start screen's saved scans: snapshots that open without scanning,
 * with when they were made. "Open saved scan…" is there even before any was
 * saved.
 */
export function RecentScansSection({
  scans,
  onOpen,
  onOpenFile,
}: {
  scans: RecentScan[];
  onOpen: (path: string) => void;
  /** Picks a saved scan (.diskvis) to open. */
  onOpenFile: () => void;
}) {
  return (
    <section aria-labelledby="saved-scans-heading">
      <div className="mt-8 mb-2 flex items-center gap-2">
        <h2 id="saved-scans-heading" className="text-[12px] font-semibold text-fg-muted">
          Saved scans
        </h2>
        <div className="flex-1" />
        <button
          onClick={onOpenFile}
          className="inline-flex h-6 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
        >
          <FolderOpen className="size-3.5" /> Open saved scan…
        </button>
      </div>
      {scans.length === 0 ? (
        <p className="rounded-xl border border-dashed border-line-strong/80 px-4 py-3 text-[12px] text-fg-muted">
          Scans you save (Scans › Save scan…) are listed here. They open instantly, as they were then, and can be
          compared with a new scan to see what changed.
        </p>
      ) : (
        <ul className="divide-y divide-line/80 overflow-hidden rounded-xl border border-line/80 bg-raised hig-card">
          {scans.map((s) => (
            <li key={s.path}>
              <button
                title={savedHint(s)}
                onClick={() => {
                  onOpen(s.path);
                }}
                className="flex w-full items-center gap-3 px-4 py-2.5 text-left focus-ring transition-colors hover:bg-hover active:bg-pressed"
              >
                <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-sunken text-fg-muted">
                  <SavedIcon scan={s} className="size-4" />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">
                    <Name text={s.rootPath} />
                  </span>
                  <span className="tabular block truncate text-[12px] text-fg-subtle">{savedDetail(s)}</span>
                </span>
                <span className="tabular shrink-0 rounded-full bg-sunken px-2.5 py-0.5 text-[11px] text-fg-muted">
                  Saved {formatTaken(s.takenAt)}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
