import { useEffect, useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ChevronRight, File, Folder, FolderOpen, HardDrive, Link2, TriangleAlert } from "lucide-react";
import { type Item, type Mode, type Rule, sizeOf } from "../lib/api";
import { formatBytes, formatCount, formatDate, formatPercent } from "../lib/format";
import { SAFETY } from "../lib/safety";

const ROW_HEIGHT = 26;
const HEADER_HEIGHT = 28;
const COLUMNS = "grid-cols-[minmax(180px,1fr)_84px_132px_76px_96px]";
/** The columns' minimum widths plus padding: narrower panes scroll sideways. */
const MIN_WIDTH = 180 + 84 + 132 + 76 + 96 + 16;

interface Props {
  rows: Item[];
  /** The cleanup rules; a row with tag t was matched by rules[t - 1]. */
  rules: Rule[];
  mode: Mode;
  selectedId: number;
  /** Changes whenever the selected row should be scrolled into view. */
  scrollRequest: number;
  onSelect: (item: Item) => void;
  onToggle: (item: Item) => void;
  onContextMenu: (e: React.MouseEvent, item: Item) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected row. */
  onTrash: (item: Item) => void;
}

export function TreeView({
  rows,
  rules,
  mode,
  selectedId,
  scrollRequest,
  onSelect,
  onToggle,
  onContextMenu,
  onTrash,
}: Props) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 16,
    // The sticky header sits above the rows inside the scroll container.
    paddingStart: HEADER_HEIGHT,
    scrollPaddingStart: HEADER_HEIGHT,
  });

  const selectedIndex = rows.findIndex((r) => r.id === selectedId && r.more === 0);

  // Scroll to the selection once per request (not on every refresh while a
  // scan runs); wait until the row is loaded.
  const handledRequest = useRef(scrollRequest);
  useEffect(() => {
    if (scrollRequest === handledRequest.current || selectedIndex < 0) {
      return;
    }
    handledRequest.current = scrollRequest;
    virtualizer.scrollToIndex(selectedIndex, { align: "auto" });
  }, [scrollRequest, selectedIndex, virtualizer]);

  /**
   * Selects the row at `index`, skipping "N smaller items" rows in the
   * direction of travel (or back, past the ends of the list).
   */
  const move = (index: number, direction: 1 | -1) => {
    const start = Math.max(0, Math.min(rows.length - 1, index));
    let i = start;
    while (rows[i]?.more) {
      i += direction;
    }
    if (!rows[i]) {
      i = start;
      while (rows[i]?.more) {
        i -= direction;
      }
    }
    const row = rows[i];
    if (!row || row.more) {
      return;
    }
    onSelect(row);
    virtualizer.scrollToIndex(i, { align: "auto" });
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    const row = rows[selectedIndex];
    switch (e.key) {
      case "ArrowDown":
        move(selectedIndex + 1, 1);
        break;
      case "ArrowUp":
        move(selectedIndex < 0 ? 0 : selectedIndex - 1, -1);
        break;
      case "PageDown":
        move(selectedIndex + 20, 1);
        break;
      case "PageUp":
        move(selectedIndex - 20, -1);
        break;
      case "Home":
        move(0, 1);
        break;
      case "End":
        move(rows.length - 1, -1);
        break;
      case "ArrowRight":
        if (row?.hasChildren && !row.expanded) {
          onToggle(row);
        } else if (row?.expanded) {
          move(selectedIndex + 1, 1);
        }
        break;
      case "ArrowLeft":
        if (row?.expanded && row.depth > 0) {
          onToggle(row);
        } else if (row && row.parent !== row.id) {
          move(
            rows.findIndex((r) => r.id === row.parent && !r.more),
            -1,
          );
        }
        break;
      case "Enter":
      case " ":
        if (row?.hasChildren) {
          onToggle(row);
        }
        break;
      case "Delete":
      case "Backspace":
        // Backspace alone is too easy to hit; Cmd+Backspace is Finder's shortcut.
        if (e.key === "Backspace" && !e.metaKey) {
          return;
        }
        if (row) {
          onTrash(row);
        }
        break;
      default:
        return;
    }
    e.preventDefault();
  };

  const selectedRow = rows[selectedIndex];
  return (
    <div
      ref={scrollRef}
      tabIndex={0}
      role="tree"
      aria-label="Folders and files"
      aria-activedescendant={selectedRow ? rowId(selectedRow) : undefined}
      onKeyDown={onKeyDown}
      className="group h-full overflow-auto outline-none"
    >
      <div className="relative" style={{ height: virtualizer.getTotalSize(), minWidth: MIN_WIDTH }}>
        {/* Inside the scroll container, so it scrolls sideways with the rows
            and leaves the same room for the scrollbar. */}
        <div
          aria-hidden
          className={`sticky top-0 z-10 grid ${COLUMNS} items-center border-b border-zinc-200 bg-zinc-100 px-2 text-[11px] font-medium tracking-wide text-zinc-600 uppercase group-focus-visible:border-sky-500 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400 dark:group-focus-visible:border-sky-400`}
          style={{ height: HEADER_HEIGHT }}
        >
          <div className="pl-1">Name</div>
          <div className="text-right">{mode === "alloc" ? "On disk" : "Size"}</div>
          <div className="pl-4">% of parent</div>
          <div className="text-right">Files</div>
          <div className="pr-1 text-right">Modified</div>
        </div>
        {virtualizer.getVirtualItems().map((v) => {
          const row = rows[v.index];
          if (!row) {
            return null;
          }
          return (
            <Row
              key={row.more ? `more-${row.id}` : row.id}
              row={row}
              rule={row.tag ? rules[row.tag - 1] : undefined}
              mode={mode}
              selected={row.id === selectedId && !row.more}
              top={v.start}
              onSelect={onSelect}
              onToggle={onToggle}
              onContextMenu={onContextMenu}
            />
          );
        })}
      </div>
    </div>
  );
}

const rowId = (row: Item) => `tree-row-${row.id}`;

interface RowProps {
  row: Item;
  rule: Rule | undefined;
  mode: Mode;
  selected: boolean;
  top: number;
  onSelect: (item: Item) => void;
  onToggle: (item: Item) => void;
  onContextMenu: (e: React.MouseEvent, item: Item) => void;
}

function Row({ row, rule, mode, selected, top, onSelect, onToggle, onContextMenu }: RowProps) {
  const size = sizeOf(row, mode);
  const fraction = row.parentSize > 0 ? size / row.parentSize : 0;
  const indent = row.depth * 16;

  if (row.more) {
    return (
      <div
        role="treeitem"
        aria-level={row.depth + 1}
        aria-disabled
        aria-selected={false}
        className={`absolute left-0 grid w-full ${COLUMNS} items-center px-2 text-zinc-500 italic`}
        style={{ top, height: ROW_HEIGHT }}
        onContextMenu={(e) => {
          e.preventDefault();
        }}
      >
        <div className="truncate" style={{ paddingLeft: indent + 22 }}>
          {formatCount(row.more)} smaller items
        </div>
        <div className="tabular text-right">{formatBytes(size)}</div>
        <div className="tabular pl-4 text-[11px]">{formatPercent(size, row.parentSize)}</div>
        <div className="tabular text-right">{row.files ? formatCount(row.files) : ""}</div>
        <div />
      </div>
    );
  }

  const Icon = row.depth === 0 ? HardDrive : row.link ? Link2 : row.isDir ? (row.expanded ? FolderOpen : Folder) : File;
  const iconColor =
    row.isDir || row.depth === 0 ? "text-amber-500 dark:text-amber-400" : "text-zinc-400 dark:text-zinc-500";

  return (
    <div
      id={rowId(row)}
      role="treeitem"
      aria-level={row.depth + 1}
      aria-selected={selected}
      aria-expanded={row.hasChildren ? row.expanded : undefined}
      className={`absolute left-0 grid w-full ${COLUMNS} cursor-default items-center px-2 ${
        selected
          ? "bg-sky-500/15 group-focus:bg-sky-500/25 group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-sky-500)] dark:bg-sky-400/15 dark:group-focus:bg-sky-400/25"
          : "hover:bg-zinc-200/50 dark:hover:bg-zinc-800/60"
      }`}
      style={{ top, height: ROW_HEIGHT }}
      onMouseDown={() => {
        onSelect(row);
      }}
      onDoubleClick={() => {
        if (row.hasChildren) {
          onToggle(row);
        }
      }}
      onContextMenu={(e) => {
        onContextMenu(e, row);
      }}
    >
      <div className="flex min-w-0 items-center gap-1" style={{ paddingLeft: indent }}>
        <button
          aria-hidden
          className={`no-drag flex size-[18px] shrink-0 items-center justify-center rounded text-zinc-500 hover:bg-zinc-300/60 hover:text-zinc-700 dark:hover:bg-zinc-700 dark:hover:text-zinc-200 ${
            row.hasChildren ? "" : "invisible"
          }`}
          onMouseDown={(e) => {
            e.stopPropagation();
          }}
          onClick={() => {
            onToggle(row);
          }}
          tabIndex={-1}
        >
          <ChevronRight className={`size-3.5 transition-transform duration-100 ${row.expanded ? "rotate-90" : ""}`} />
        </button>
        <Icon className={`size-4 shrink-0 ${iconColor}`} strokeWidth={1.75} />
        <span
          className={`truncate ${row.link || row.mount ? "text-zinc-500" : ""}`}
          title={row.linkTarget ? `${row.name} → ${row.linkTarget}` : row.name}
        >
          <bdi>{row.name}</bdi>
          {row.linkTarget && (
            <span className="ml-1.5 text-[11px] opacity-75">
              → <bdi>{row.linkTarget}</bdi>
            </span>
          )}
        </span>
        {rule && (
          <span
            className={`shrink-0 truncate rounded px-1 text-[10px] leading-4 font-medium ${SAFETY[rule.safety].chip}`}
            title={`${rule.description}\n${SAFETY[rule.safety].label}: ${SAFETY[rule.safety].hint}`}
          >
            {rule.name}
          </span>
        )}
        {row.error && (
          <span title="Some contents could not be read (access denied)">
            <TriangleAlert className="size-3.5 shrink-0 text-amber-500" />
          </span>
        )}
      </div>
      <div className="tabular text-right font-medium">
        {row.link || (row.isDir && row.mount) ? "" : formatBytes(size)}
      </div>
      <div className="flex items-center gap-2 pl-4">
        <div className="h-2.5 flex-1 overflow-hidden rounded-sm bg-zinc-200 dark:bg-zinc-800">
          <div
            className="h-full rounded-sm bg-gradient-to-r from-sky-500 to-sky-400 dark:from-sky-600 dark:to-sky-500"
            style={{ width: `${Math.min(100, fraction * 100)}%` }}
          />
        </div>
        <span className="tabular w-10 shrink-0 text-right text-[11px] text-zinc-600 dark:text-zinc-400">
          {formatPercent(size, row.parentSize)}
        </span>
      </div>
      <div className="tabular text-right text-zinc-600 dark:text-zinc-400">
        {row.isDir ? formatCount(row.files) : ""}
      </div>
      <div className="tabular pr-1 text-right text-zinc-600 dark:text-zinc-400">{formatDate(row.mtime)}</div>
    </div>
  );
}
