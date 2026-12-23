import { useMemo, useState } from "react";
import { type ExtStat, type Mode, sizeOf } from "../lib/api";
import { categoryColor } from "../lib/colors";
import { formatBytes, formatCount, formatPercent } from "../lib/format";
import { useDarkMode } from "../lib/hooks";
import { FileQuestion } from "lucide-react";
import { EmptyState } from "./EmptyState";
import { Name } from "./Name";
import { displayName } from "../lib/display";

const COLUMNS = "grid-cols-[minmax(100px,1fr)_minmax(80px,1.4fr)_76px_68px_76px]";

const SHOWN = 300;

/** part as a percentage of whole; 0 for an empty whole (all files 0 bytes). */
const share = (part: number, whole: number) => (whole > 0 ? (part / whole) * 100 : 0);
const COLORED = 12;

export function FileTypes({ stats, mode }: { stats: ExtStat[] | undefined; mode: Mode }) {
  const dark = useDarkMode();
  const [showAll, setShowAll] = useState(false);
  const total = useMemo(() => (stats ?? []).reduce((sum, s) => sum + sizeOf(s, mode), 0), [stats, mode]);

  if (!stats) {
    return null;
  }
  if (stats.length === 0) {
    return <EmptyState icon={FileQuestion} title="No files in this folder" />;
  }

  const rows = showAll ? stats : stats.slice(0, SHOWN);
  const top = stats.slice(0, COLORED);
  const restSize = total - top.reduce((sum, s) => sum + sizeOf(s, mode), 0);

  return (
    <div className="flex h-full flex-col">
      {/* Share of the largest types as one stacked bar. */}
      <div className="shrink-0 px-4 pt-4 pb-4">
        <div className="flex h-3 gap-px overflow-hidden rounded-full">
          {top.map((s, i) => (
            <div
              key={s.ext}
              title={`${displayName(s.ext) || "No extension"}: ${formatBytes(sizeOf(s, mode))}`}
              style={{ width: `${share(sizeOf(s, mode), total)}%`, background: categoryColor(i, dark) }}
            />
          ))}
          {restSize > 0 && (
            <div
              title={`Other: ${formatBytes(restSize)}`}
              style={{ flex: 1, background: categoryColor(COLORED, dark) }}
            />
          )}
        </div>
      </div>
      <div
        className={`grid shrink-0 ${COLUMNS} h-[30px] items-center gap-3 border-y border-line px-4 text-[12px] text-fg-muted`}
      >
        <span className="pl-5">Type</span>
        <span>Share</span>
        <span className="text-right">{mode === "alloc" ? "On disk" : "Size"}</span>
        <span className="text-right">Files</span>
        <span className="text-right">Average</span>
      </div>
      <div className="min-h-0 flex-1 overflow-auto">
        {rows.map((s, i) => {
          const size = sizeOf(s, mode);
          return (
            <div key={s.ext} className={`grid ${COLUMNS} h-[26px] items-center gap-3 px-4 hover:bg-hover`}>
              <span className="flex min-w-0 items-center gap-2">
                <span className="size-2.5 shrink-0 rounded-full" style={{ background: categoryColor(i, dark) }} />
                <span className={`truncate ${s.ext ? "" : "text-fg-subtle"}`}>
                  {s.ext ? <Name text={s.ext} /> : "No extension"}
                </span>
              </span>
              <div className="flex items-center gap-2">
                <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-track">
                  <div
                    className="h-full rounded-full"
                    style={{ width: `${share(size, total)}%`, background: categoryColor(i, dark) }}
                  />
                </div>
                <span className="tabular w-10 text-right text-[12px] text-fg-muted">{formatPercent(size, total)}</span>
              </div>
              <span className="tabular text-right font-medium">{formatBytes(size)}</span>
              <span className="tabular text-right text-fg-muted">{formatCount(s.count)}</span>
              <span className="tabular text-right text-fg-muted">
                {s.count > 0 ? formatBytes(Math.round(size / s.count)) : ""}
              </span>
            </div>
          );
        })}
        {!showAll && stats.length > SHOWN && (
          <button
            className="w-full py-2 text-accent-text focus-ring hover:underline"
            onClick={() => {
              setShowAll(true);
            }}
          >
            Show all {formatCount(stats.length)} types
          </button>
        )}
      </div>
    </div>
  );
}
