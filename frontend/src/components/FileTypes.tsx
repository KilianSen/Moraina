import { useMemo, useState } from "react";
import { type ExtStat, type Mode, sizeOf } from "../lib/api";
import { categoryColor } from "../lib/colors";
import { formatBytes, formatCount, formatPercent } from "../lib/format";
import { useDarkMode } from "../lib/hooks";
import { FileQuestion, Search as SearchIcon } from "lucide-react";
import { EmptyState } from "./EmptyState";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { OTHER_SEGMENT, stackLabel, stackSegments } from "../lib/stacked";

const COLUMNS = "grid-cols-[minmax(100px,1fr)_minmax(80px,1.4fr)_76px_76px_76px_14px]";

const SHOWN = 300;

/** part as a percentage of whole; 0 for an empty whole (all files 0 bytes). */
const share = (part: number, whole: number) => (whole > 0 ? (part / whole) * 100 : 0);
const COLORED = 12;

/** The search query for an extension, or null when the search cannot express it (none, or odd characters). */
function extQuery(ext: string): string | null {
  const e = ext.replace(/^\./, "");
  return e && /^[^\s,"]+$/.test(e) ? `ext:${e}` : null;
}

const extName = (ext: string) => (ext ? displayName(ext) : "No extension");

export function FileTypes({
  stats,
  mode,
  onSearch,
}: {
  stats: ExtStat[] | undefined;
  mode: Mode;
  /** Runs a search (the type's ext: query) in the Search tab; rows are not clickable without it. */
  onSearch?: (query: string) => void;
}) {
  const dark = useDarkMode();
  const [showAll, setShowAll] = useState(false);
  // The segment under the pointer, in the bar or in the table: both highlight it.
  const [hot, setHot] = useState<string | null>(null);
  const total = useMemo(() => (stats ?? []).reduce((sum, s) => sum + sizeOf(s, mode), 0), [stats, mode]);
  const segments = useMemo(() => {
    const list = stats ?? [];
    const top = list.slice(0, COLORED).map((s) => ({ key: s.ext, size: sizeOf(s, mode) }));
    const rest = list.slice(COLORED).reduce((sum, s) => sum + sizeOf(s, mode), 0);
    return stackSegments(top, rest);
  }, [stats, mode]);

  if (!stats) {
    return null;
  }
  if (stats.length === 0) {
    return <EmptyState icon={FileQuestion} title="No files in this folder" />;
  }

  const rows = showAll ? stats : stats.slice(0, SHOWN);
  const rank = new Map(stats.map((s, i) => [s.ext, i]));
  // Which segment a type is drawn in: its own, or the grouped "other".
  const own = new Set(segments.map((seg) => seg.key));
  const segmentOf = (ext: string) => (own.has(ext) ? ext : OTHER_SEGMENT);

  return (
    <div className="flex h-full flex-col">
      {/* Share of the largest types as one stacked bar; slivers are grouped. */}
      <div className="shrink-0 px-4 pt-4 pb-4">
        <div
          role="img"
          aria-label={stackLabel("Space by file type", segments, extName)}
          className="flex h-3 gap-px overflow-hidden rounded-full"
          onMouseLeave={() => {
            setHot(null);
          }}
        >
          {segments.map((seg) => {
            const other = seg.key === OTHER_SEGMENT;
            const color = categoryColor(other ? COLORED : (rank.get(seg.key) ?? COLORED), dark);
            const dim = hot !== null && hot !== seg.key;
            return (
              <div
                key={seg.key}
                title={`${other ? "Other" : extName(seg.key)}: ${formatBytes(seg.size)} (${formatPercent(seg.size, total)})`}
                className="min-w-[3px] transition-opacity duration-100 motion-reduce:transition-none"
                style={{ width: `${share(seg.size, total)}%`, background: color, opacity: dim ? 0.35 : 1 }}
                onMouseEnter={() => {
                  setHot(seg.key);
                }}
              />
            );
          })}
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
        <span />
      </div>
      <div
        className="min-h-0 flex-1 overflow-auto"
        onMouseLeave={() => {
          setHot(null);
        }}
      >
        {rows.map((s, i) => {
          const size = sizeOf(s, mode);
          const query = onSearch ? extQuery(s.ext) : null;
          const lit = hot !== null && segmentOf(s.ext) === hot;
          const cells = (
            <>
              <span className="flex min-w-0 items-center gap-2">
                <span className="size-2.5 shrink-0 rounded-full" style={{ background: categoryColor(i, dark) }} />
                <span className={`truncate ${s.ext ? "" : "text-fg-subtle"}`}>
                  {s.ext ? <Name text={s.ext} /> : "No extension"}
                </span>
              </span>
              <span className="flex items-center gap-2">
                <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-track">
                  <span
                    className="block h-full rounded-full"
                    style={{ width: `${share(size, total)}%`, background: categoryColor(i, dark) }}
                  />
                </span>
                <span className="tabular w-10 text-right text-[12px] text-fg-muted">{formatPercent(size, total)}</span>
              </span>
              <span className="tabular text-right font-medium">{formatBytes(size)}</span>
              <span className="tabular text-right text-fg-muted">{formatCount(s.count)}</span>
              <span className="tabular text-right text-fg-muted">
                {s.count > 0 ? formatBytes(Math.round(size / s.count)) : ""}
              </span>
            </>
          );
          const rowClass = `grid w-full ${COLUMNS} h-[26px] items-center gap-3 px-4 text-left ${lit ? "bg-hover" : ""}`;
          const enter = () => {
            setHot(segmentOf(s.ext));
          };
          return query ? (
            <button
              key={s.ext}
              type="button"
              title={`Search: ${query}`}
              className={`group ${rowClass} focus-ring hover:bg-hover`}
              onMouseEnter={enter}
              onFocus={enter}
              onClick={() => {
                onSearch?.(query);
              }}
            >
              {cells}
              <SearchIcon
                aria-hidden
                className="size-3.5 text-fg-subtle opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100"
              />
            </button>
          ) : (
            <div key={s.ext} className={`${rowClass} hover:bg-hover`} onMouseEnter={enter}>
              {cells}
              <span />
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
