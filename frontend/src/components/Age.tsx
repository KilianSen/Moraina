import { useState } from "react";
import { CalendarClock, Folder, Search as SearchIcon } from "lucide-react";
import type { AgeReport } from "../../bindings/moraina/internal/scan/models";
import { type Mode, isMac, sizeOf } from "../lib/api";
import { formatAgo, formatBytes, formatCount, formatPercent } from "../lib/format";
import { useDarkMode } from "../lib/hooks";
import { ageColor } from "../lib/treemapColors";
import { EmptyState } from "./EmptyState";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { stackLabel, stackSegments } from "../lib/stacked";
import { type Selection, arrowTo, handleSelectionKey, modsOf } from "../lib/selection";

const COLUMNS = "grid-cols-[minmax(110px,1fr)_minmax(80px,1.3fr)_76px_68px_20px]";

interface Props {
  report: AgeReport | undefined;
  mode: Mode;
  rootPath: string;
  /** The selection; its cursor is the item the keyboard is on. */
  sel: Selection;
  /** The Cleanup tab's staleness threshold, which Oldest is measured by. */
  staleMonths: number;
  /** Runs a search (the bucket's query) in the Search tab. */
  onSearch: (query: string) => void;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected item. */
  onTrash?: (id: number) => void;
  /** Double-click on a folder: shows it in the right-hand panel. */
  onOpen?: (id: number) => void;
}

/**
 * How old the files in the focused folder are: space by when it was last
 * modified, and the largest folders nothing in which changed for a long time.
 */
export function Age({
  report,
  mode,
  rootPath,
  sel,
  staleMonths,
  onSearch,
  onSelect,
  onContextMenu,
  onTrash,
  onOpen,
}: Props) {
  const dark = useDarkMode();
  // The bucket under the pointer, in the bar or in the table: both highlight it.
  const [hot, setHot] = useState<string | null>(null);
  if (!report) {
    return null;
  }
  const buckets = report.buckets ?? [];
  const total = buckets.reduce((sum, b) => sum + sizeOf(b, mode), 0);
  const files = buckets.reduce((sum, b) => sum + b.files, 0);
  if (files === 0) {
    return <EmptyState icon={CalendarClock} title="No files in this folder" />;
  }
  const oldest = report.oldest ?? [];
  const order = oldest.map((f) => f.id);
  const selectedId = sel.cursor;
  // One Tab stop for the list: the folder the cursor is on, else the first.
  // Focus alone never selects; the arrow keys move and select, Shift and Ctrl
  // with them extend the selection or move only the cursor, as in the other lists.
  const stop = oldest.some((f) => f.id === selectedId) ? selectedId : oldest[0]?.id;
  const onListKey = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const rows = [...e.currentTarget.querySelectorAll<HTMLElement>('[role="option"]')];
    const at = rows.findIndex((r) => r === document.activeElement);
    const focusedId = at >= 0 ? Number(rows[at]?.dataset.id) : undefined;
    if (handleSelectionKey(e, sel, order, focusedId)) {
      return;
    }
    const to =
      e.key === "ArrowDown"
        ? at + 1
        : e.key === "ArrowUp"
          ? at - 1
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? rows.length - 1
              : null;
    // Alt+arrows are not the list's on Windows and Linux (Alt+Up is up one
    // level); on macOS Option+arrows move only the cursor, through arrowTo.
    if (to === null || (e.altKey && !isMac)) {
      return;
    }
    e.preventDefault();
    const row = rows[Math.max(0, Math.min(rows.length - 1, to))];
    if (row) {
      row.focus();
      const id = Number(row.dataset.id);
      if (!arrowTo(e, sel, order, id)) {
        onSelect(id);
      }
    }
  };
  // Every bucket keeps its own segment (merging neighbours would blur the
  // ages); thin ones get a minimum width instead, so they can be hovered.
  const segments = stackSegments(
    buckets.map((b) => ({ key: b.key, size: sizeOf(b, mode) })),
    0,
    0,
  );
  const labelOf = (key: string) => buckets.find((b) => b.key === key)?.label ?? key;

  return (
    <div className="flex h-full flex-col overflow-auto">
      <div className="flex h-7 shrink-0 items-center border-b border-line bg-canvas px-3 text-[12px] text-fg-muted">
        <span className="truncate">
          By last modified. Last-accessed times are not read: Windows and Linux often do not keep them up to date.
        </span>
      </div>

      {/* The buckets as one stacked bar, newest to oldest. */}
      <div className="shrink-0 px-4 pt-4 pb-4">
        <div
          className="flex h-3 gap-px overflow-hidden rounded-full bg-track"
          role="img"
          aria-label={stackLabel("Space by last modified", segments, labelOf, buckets.length)}
          onMouseLeave={() => {
            setHot(null);
          }}
        >
          {buckets.map((b, i) =>
            sizeOf(b, mode) > 0 ? (
              <div
                key={b.key}
                title={`${b.label}: ${formatBytes(sizeOf(b, mode))} (${formatPercent(sizeOf(b, mode), total)})`}
                className="min-w-[3px] transition-opacity duration-100 motion-reduce:transition-none"
                style={{
                  width: `${total > 0 ? (sizeOf(b, mode) / total) * 100 : 0}%`,
                  background: ageColor(i, dark),
                  opacity: hot !== null && hot !== b.key ? 0.35 : 1,
                }}
                onMouseEnter={() => {
                  setHot(b.key);
                }}
              />
            ) : null,
          )}
        </div>
      </div>
      <div
        className={`grid shrink-0 ${COLUMNS} h-[30px] items-center gap-3 border-y border-line px-4 text-[12px] text-fg-muted`}
      >
        <span className="pl-5">Last modified</span>
        <span>Share</span>
        <span className="text-right">{mode === "alloc" ? "On disk" : "Size"}</span>
        <span className="text-right">Files</span>
        <span />
      </div>
      <div
        className="shrink-0"
        onMouseLeave={() => {
          setHot(null);
        }}
      >
        {buckets.map((b, i) => {
          const size = sizeOf(b, mode);
          const color = ageColor(i, dark);
          return (
            <button
              key={b.key}
              disabled={!b.query || b.files === 0}
              title={b.query ? `Search: ${b.query}` : "The search cannot select files without a date"}
              onClick={() => {
                onSearch(b.query);
              }}
              onMouseEnter={() => {
                setHot(b.key);
              }}
              className={`group grid w-full ${COLUMNS} h-[28px] items-center gap-3 px-4 text-left focus-ring enabled:hover:bg-hover disabled:cursor-default ${
                hot === b.key ? "bg-hover" : ""
              }`}
            >
              <span className="flex min-w-0 items-center gap-2">
                <span className="size-2.5 shrink-0 rounded-full" style={{ background: color }} />
                <span className={`truncate ${b.files === 0 ? "text-fg-subtle" : ""}`}>{b.label}</span>
              </span>
              <span className="flex items-center gap-2">
                <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-track">
                  <span
                    className="block h-full rounded-full"
                    style={{ width: `${total ? (size / total) * 100 : 0}%`, background: color }}
                  />
                </span>
                <span className="tabular w-10 text-right text-[12px] text-fg-muted">{formatPercent(size, total)}</span>
              </span>
              <span className="tabular text-right font-medium">{formatBytes(size)}</span>
              <span className="tabular text-right text-fg-muted">{formatCount(b.files)}</span>
              <SearchIcon
                aria-hidden
                className="size-3.5 text-fg-subtle opacity-0 group-focus-visible:opacity-100 group-enabled:group-hover:opacity-100"
              />
            </button>
          );
        })}
      </div>

      <div className="mt-4 flex shrink-0 items-baseline gap-2 border-y border-line px-4 py-1.5">
        <span className="font-semibold">Oldest large folders</span>
        <span className="truncate text-[12px] text-fg-muted">
          Nothing inside changed for {staleMonths} {staleMonths === 1 ? "month" : "months"} (the Cleanup setting)
        </span>
      </div>
      {oldest.length === 0 ? (
        <div className="px-4 py-3 text-fg-muted">No folder here is that old.</div>
      ) : (
        <div
          role="listbox"
          aria-label="Oldest large folders"
          aria-multiselectable="true"
          className="shrink-0 pb-2"
          onKeyDown={onListKey}
        >
          {oldest.map((f) => {
            const rel = f.path.startsWith(rootPath) ? f.path.slice(rootPath.length).replace(/^[\\/]/, "") : f.path;
            const cut = Math.max(rel.lastIndexOf("\\"), rel.lastIndexOf("/"));
            const name = cut >= 0 ? rel.slice(cut + 1) : rel;
            const parent = cut >= 0 ? rel.slice(0, cut) : "";
            const on = sel.ids.has(f.id);
            const cursor = f.id === selectedId;
            return (
              <div
                key={f.id}
                role="option"
                data-id={f.id}
                aria-selected={on}
                tabIndex={f.id === stop ? 0 : -1}
                title={`${displayName(f.path)}\nClick to show it in the tree`}
                className={`relative flex h-[40px] cursor-default items-center gap-3 px-4 focus-ring ${
                  on ? "bg-select" : "hover:bg-hover"
                }`}
                onMouseDown={(e) => {
                  if (e.button === 2 && on) {
                    return; // right-click on the selection: the menu acts on all of it
                  }
                  const mods = modsOf(e);
                  if (mods.toggle || mods.range) {
                    e.preventDefault();
                    e.currentTarget.focus();
                    sel.click(order, f.id, mods);
                  } else if (e.button === 0) {
                    onSelect(f.id);
                  }
                }}
                onDoubleClick={() => {
                  onOpen?.(f.id);
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    onSelect(f.id);
                  } else if ((e.key === "Delete" || (e.key === "Backspace" && e.metaKey)) && onTrash) {
                    e.preventDefault();
                    onTrash(f.id);
                  }
                }}
                onContextMenu={(e) => {
                  onContextMenu(e, f.id);
                }}
              >
                {cursor && (
                  <span aria-hidden className="absolute top-2 bottom-2 left-0.5 w-[3px] rounded-full bg-accent" />
                )}
                <Folder className="size-4 shrink-0 fill-folder/25 text-folder" strokeWidth={1.75} />
                <div className="min-w-0 flex-1">
                  <div className="truncate">
                    <Name text={name} />
                  </div>
                  {parent && (
                    <div className="truncate text-[12px] text-fg-muted">
                      <Name text={parent} />
                    </div>
                  )}
                </div>
                <div className="tabular shrink-0 text-right">
                  <div className="font-medium">{formatBytes(sizeOf(f, mode))}</div>
                  <div className="text-[12px] text-fg-muted">
                    {formatCount(f.files)} {f.files === 1 ? "file" : "files"} · newest {formatAgo(f.newest)}
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
