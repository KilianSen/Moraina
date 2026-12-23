import { useMemo, useState } from "react";
import { type ExtStat, type Mode, sizeOf } from "../lib/api";
import { categoryColor } from "../lib/colors";
import { formatBytes, formatCount, formatPercent } from "../lib/format";
import { useDarkMode } from "../lib/hooks";

const SHOWN = 300;
const COLORED = 12;

export function FileTypes({ stats, mode }: { stats: ExtStat[] | undefined; mode: Mode }) {
  const dark = useDarkMode();
  const [showAll, setShowAll] = useState(false);
  const total = useMemo(() => (stats ?? []).reduce((sum, s) => sum + sizeOf(s, mode), 0), [stats, mode]);

  if (!stats) {
    return null;
  }
  if (stats.length === 0) {
    return <div className="flex h-full items-center justify-center text-zinc-400">No files here.</div>;
  }

  const rows = showAll ? stats : stats.slice(0, SHOWN);
  const top = stats.slice(0, COLORED);
  const restSize = total - top.reduce((sum, s) => sum + sizeOf(s, mode), 0);

  return (
    <div className="flex h-full flex-col">
      {/* Share of the largest types as one stacked bar. */}
      <div className="shrink-0 px-4 pt-4 pb-3">
        <div className="flex h-5 overflow-hidden rounded-md">
          {top.map((s, i) => (
            <div
              key={s.ext}
              title={`${s.ext || "(no extension)"}: ${formatBytes(sizeOf(s, mode))}`}
              style={{ width: `${(sizeOf(s, mode) / total) * 100}%`, background: categoryColor(i, dark) }}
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
      <div className="grid shrink-0 grid-cols-[20px_minmax(100px,1fr)_minmax(80px,1.4fr)_84px_84px_84px] items-center gap-3 border-y border-zinc-200 bg-zinc-100/80 px-4 py-1.5 text-[11px] font-medium tracking-wide text-zinc-500 uppercase dark:border-zinc-800 dark:bg-zinc-900/80 dark:text-zinc-400">
        <span />
        <span>Type</span>
        <span>Share</span>
        <span className="text-right">{mode === "alloc" ? "On disk" : "Size"}</span>
        <span className="text-right">Files</span>
        <span className="text-right">Average</span>
      </div>
      <div className="min-h-0 flex-1 overflow-auto">
        {rows.map((s, i) => {
          const size = sizeOf(s, mode);
          return (
            <div
              key={s.ext}
              className="grid grid-cols-[20px_minmax(100px,1fr)_minmax(80px,1.4fr)_84px_84px_84px] items-center gap-3 px-4 py-1 hover:bg-zinc-200/50 dark:hover:bg-zinc-800/60"
            >
              <span className="size-3 rounded-sm" style={{ background: categoryColor(i, dark) }} />
              <span className={`truncate font-mono text-[12px] ${s.ext ? "" : "text-zinc-400 italic"}`}>
                {s.ext || "(no extension)"}
              </span>
              <div className="flex items-center gap-2">
                <div className="h-2 flex-1 overflow-hidden rounded-sm bg-zinc-200 dark:bg-zinc-800">
                  <div
                    className="h-full rounded-sm"
                    style={{ width: `${total ? (size / total) * 100 : 0}%`, background: categoryColor(i, dark) }}
                  />
                </div>
                <span className="tabular w-10 text-right text-[11px] text-zinc-500 dark:text-zinc-400">
                  {formatPercent(size, total)}
                </span>
              </div>
              <span className="tabular text-right font-medium">{formatBytes(size)}</span>
              <span className="tabular text-right text-zinc-500 dark:text-zinc-400">{formatCount(s.count)}</span>
              <span className="tabular text-right text-zinc-500 dark:text-zinc-400">
                {formatBytes(Math.round(size / s.count))}
              </span>
            </div>
          );
        })}
        {!showAll && stats.length > SHOWN && (
          <button
            className="w-full py-2 text-sky-600 hover:underline dark:text-sky-400"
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
