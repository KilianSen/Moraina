import { useEffect, useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ChevronRight, Ellipsis, File, Folder, FolderOpen, HardDrive, Link2, TriangleAlert } from "lucide-react";
import { type Item, type Mode, type Rule, sizeOf } from "../lib/api";
import { formatBytes, formatCount, formatDate, formatPercent } from "../lib/format";
import { SAFETY } from "../lib/safety";

/** Row heights for the comfortable and compact densities (Settings > Display). */
const ROW_HEIGHT = 26;
const ROW_HEIGHT_COMPACT = 22;
const HEADER_HEIGHT = 30;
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
  /** Compact rows (Settings > Display > Row density). */
  dense?: boolean;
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
  dense = false,
}: Props) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const rowHeight = dense ? ROW_HEIGHT_COMPACT : ROW_HEIGHT;
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => rowHeight,
    overscan: 16,
    // The sticky header sits above the rows inside the scroll container.
    paddingStart: HEADER_HEIGHT,
    scrollPaddingStart: HEADER_HEIGHT,
  });

  useEffect(() => {
    virtualizer.measure(); // the row height changed
  }, [rowHeight, virtualizer]);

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
          className={`sticky top-0 z-10 grid ${COLUMNS} items-center border-b border-line bg-surface px-2 text-[12px] text-fg-muted group-focus-visible:border-accent`}
          style={{ height: HEADER_HEIGHT }}
        >
          <div className="pl-[26px]">Name</div>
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
              height={rowHeight}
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
  height: number;
  onSelect: (item: Item) => void;
  onToggle: (item: Item) => void;
  onContextMenu: (e: React.MouseEvent, item: Item) => void;
}

function Row({ row, rule, mode, selected, top, height, onSelect, onToggle, onContextMenu }: RowProps) {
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
        className={`absolute left-0 grid w-full ${COLUMNS} items-center px-2 text-fg-subtle`}
        style={{ top, height }}
        onContextMenu={(e) => {
          e.preventDefault();
        }}
      >
        <div className="flex min-w-0 items-center gap-1.5" style={{ paddingLeft: indent + 22 }}>
          <Ellipsis className="size-4 shrink-0" strokeWidth={1.75} />
          <span className="truncate">{formatCount(row.more)} smaller items</span>
        </div>
        <div className="tabular text-right">{formatBytes(size)}</div>
        <ShareBar fraction={fraction} label={formatPercent(size, row.parentSize)} muted />
        <div className="tabular text-right">{row.files ? formatCount(row.files) : ""}</div>
        <div />
      </div>
    );
  }

  const Icon = row.depth === 0 ? HardDrive : row.link ? Link2 : row.isDir ? (row.expanded ? FolderOpen : Folder) : File;
  // No size: links not followed, mount points, excluded folders.
  const sizeless = (row.link && !row.followed) || (row.isDir && row.mount) || row.excluded;
  const iconColor =
    row.depth === 0
      ? "text-fg-muted"
      : row.link
        ? "text-fg-subtle"
        : row.isDir
          ? "fill-folder/25 text-folder"
          : "text-fg-subtle";

  return (
    <div
      id={rowId(row)}
      role="treeitem"
      aria-level={row.depth + 1}
      aria-selected={selected}
      aria-expanded={row.hasChildren ? row.expanded : undefined}
      className={`absolute left-0 grid w-full ${COLUMNS} cursor-default items-center px-2 ${
        selected
          ? "bg-select group-focus:bg-select-focus group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]"
          : "hover:bg-hover"
      }`}
      style={{ top, height }}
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
      {selected && <span aria-hidden className="absolute top-1.5 bottom-1.5 left-0.5 w-[3px] rounded-full bg-accent" />}
      <div className="flex min-w-0 items-center gap-1.5" style={{ paddingLeft: indent }}>
        <button
          aria-hidden
          className={`no-drag -mr-0.5 flex size-[18px] shrink-0 items-center justify-center rounded text-fg-subtle hover:bg-pressed hover:text-fg ${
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
        <Icon className={`size-4 shrink-0 ${iconColor} ${row.hidden ? "opacity-55" : ""}`} strokeWidth={1.75} />
        <span
          className={`truncate ${(row.link && !row.followed) || row.mount || row.excluded ? "text-fg-subtle" : ""} ${
            row.hidden ? "opacity-70" : ""
          }`}
          title={row.linkTarget ? `${row.name} → ${row.linkTarget}` : row.name}
        >
          <bdi>{row.name}</bdi>
          {row.linkTarget && (
            <span className="ml-1.5 text-[11px]">
              → <bdi>{row.linkTarget}</bdi>
            </span>
          )}
        </span>
        {row.excluded && (
          <span
            className="shrink-0 rounded bg-sunken px-1.5 text-[11px] leading-4 text-fg-muted"
            title="Excluded from scans (Settings > Scanning): not read, not counted"
          >
            excluded
          </span>
        )}
        {rule && (
          <span
            className={`shrink-0 truncate rounded px-1.5 text-[11px] leading-4 ${SAFETY[rule.safety].chip}`}
            title={`${rule.description}\n${SAFETY[rule.safety].label}: ${SAFETY[rule.safety].hint}`}
          >
            {rule.name}
          </span>
        )}
        {row.error && (
          <span title="Some contents could not be read (access denied)">
            <TriangleAlert className="size-3.5 shrink-0 text-warn" />
          </span>
        )}
      </div>
      <div className="tabular text-right font-medium">{sizeless ? "" : formatBytes(size)}</div>
      {sizeless ? <div /> : <ShareBar fraction={fraction} label={formatPercent(size, row.parentSize)} />}
      <div className="tabular text-right text-fg-muted">{row.isDir ? formatCount(row.files) : ""}</div>
      <div className="tabular pr-1 text-right text-fg-muted">{formatDate(row.mtime)}</div>
    </div>
  );
}

/** A row's share of its folder: a slim bar and the percentage. */
function ShareBar({ fraction, label, muted }: { fraction: number; label: string; muted?: boolean }) {
  return (
    <div className="flex items-center gap-2 pl-4">
      <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-track">
        <div
          className={`h-full rounded-full ${muted ? "bg-fg-subtle/50" : "bg-bar"}`}
          style={{ width: `${Math.min(100, fraction * 100)}%` }}
        />
      </div>
      <span className="tabular w-10 shrink-0 text-right text-[12px] text-fg-muted">{label}</span>
    </div>
  );
}
