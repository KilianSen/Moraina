import { FileClock, GitCompareArrows, Globe, RefreshCw, X } from "lucide-react";
import { type CompareInfo, type Mode, type Origin, sizeOf } from "../lib/api";
import { baseName, formatCountDelta, formatDelta, formatTaken } from "../lib/snapshots";
import { displayName } from "../lib/display";
import { Name } from "./Name";

/** Shown while a saved scan is open instead of a live one. */
export function SnapshotBanner({ origin, onRescan }: { origin: Origin; onRescan: () => void }) {
  const Icon = origin.remote ? Globe : FileClock;
  return (
    <div
      role="status"
      className="flex shrink-0 items-center gap-2 border-b border-line bg-sunken px-3 py-1.5 text-[12px] text-fg"
    >
      <Icon className="size-4 shrink-0 text-fg-muted" />
      <span className="min-w-0 flex-1 truncate" title={displayName(origin.file)}>
        <span className="font-medium">Saved scan from {formatTaken(origin.takenAt)}</span>
        {origin.remote ? (
          <span className="text-fg-muted">
            {" "}
            made on {displayName(origin.host || "another computer")}. Its files are not on this computer, so only
            copying paths works.
          </span>
        ) : (
          <span className="text-fg-muted">
            {" "}
            · <Name text={baseName(origin.file)} />. Files may have changed since.
          </span>
        )}
      </span>
      {!origin.remote && (
        <button
          onClick={onRescan}
          className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md bg-accent px-2.5 font-medium text-on-accent shadow-sm focus-ring hover:bg-accent-hover"
          title="Scan this folder now, then compare with this saved scan"
        >
          <RefreshCw className="size-3.5" /> Rescan and compare
        </button>
      )}
    </div>
  );
}

/** The bar shown while the scan is compared with a baseline. */
export function CompareBar({
  info,
  mode,
  treemapByChange,
  onTreemapByChange,
  onStop,
}: {
  info: CompareInfo;
  mode: Mode;
  treemapByChange: boolean;
  onTreemapByChange: (on: boolean) => void;
  onStop: () => void;
}) {
  const delta = sizeOf(info.change, mode);
  return (
    <div
      role="status"
      className="flex shrink-0 items-center gap-2 border-b border-accent/30 bg-select px-3 py-1.5 text-[12px] text-fg"
    >
      <GitCompareArrows className="size-4 shrink-0 text-accent-text" />
      <span className="min-w-0 flex-1 truncate" title={displayName(info.file)}>
        <span className="font-medium">Compared with the scan of {formatTaken(info.takenAt)}</span>
        {info.host && <span className="text-fg-muted"> on {displayName(info.host)}</span>}
        {!info.sameRoot && (
          <span className="text-fg-muted">
            {" "}
            of <Name text={info.rootPath} />
          </span>
        )}
        {": "}
        <span className={`tabular font-semibold ${delta > 0 ? "text-grow" : delta < 0 ? "text-shrink" : ""}`}>
          {formatDelta(delta)}
        </span>
        <span className="tabular text-fg-muted"> · {formatCountDelta(info.change.files)} files</span>
        {info.cancelled && <span className="text-warn-text"> · that scan was stopped early</span>}
      </span>
      <label className="flex shrink-0 cursor-pointer items-center gap-1.5 rounded px-1.5 py-0.5 hover:bg-hover">
        <input
          type="checkbox"
          className="accent-(--color-accent)"
          checked={treemapByChange}
          onChange={(e) => {
            onTreemapByChange(e.target.checked);
          }}
        />
        Color the treemap by change
      </label>
      <button
        className="flex size-5 shrink-0 items-center justify-center rounded hover:bg-hover"
        title="Stop comparing"
        aria-label="Stop comparing"
        onClick={onStop}
      >
        <X className="size-3.5" />
      </button>
    </div>
  );
}
