import type { Change, Mode } from "../lib/api";
import { sizeOf } from "../lib/api";
import { formatCountDelta, formatDelta } from "../lib/snapshots";

/** The width of the tree's Change column while comparing. */
export const CHANGE_WIDTH = 92;

export function NewChip() {
  return (
    <span
      className="shrink-0 rounded bg-grow/12 px-1.5 text-[11px] leading-4 font-medium text-grow"
      title="Not in the scan it is compared with"
    >
      new
    </span>
  );
}

export function RemovedChip() {
  return (
    <span
      className="shrink-0 rounded bg-shrink/12 px-1.5 text-[11px] leading-4 font-medium text-shrink"
      title="Only in the scan it is compared with: gone since"
    >
      removed
    </span>
  );
}

/** A row's change in the tree: how much it grew (red) or shrank (green). */
export function ChangeCell({ change, mode }: { change: Change | null | undefined; mode: Mode }) {
  if (!change) {
    return <div />;
  }
  const delta = sizeOf(change, mode);
  const color = delta > 0 ? "text-grow" : delta < 0 ? "text-shrink" : "text-fg-subtle";
  return (
    <div
      className={`tabular truncate pr-1 text-right ${color}`}
      title={`${formatDelta(delta)} · ${formatCountDelta(change.files)} files`}
    >
      {/* Screen readers hear what the number is (the row is read as one line). */}
      <span className="sr-only">{delta === 0 ? ", unchanged" : ", changed by "}</span>
      {delta === 0 ? <span aria-hidden>–</span> : formatDelta(delta)}
    </div>
  );
}
