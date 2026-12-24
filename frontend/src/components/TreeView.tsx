import { memo, useEffect, useId, useMemo, useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ChevronRight, Ellipsis, File, Folder, FolderOpen, HardDrive, Link2, TriangleAlert } from "lucide-react";
import { type Item, type Mode, type Rule, sizeOf } from "../lib/api";
import { type Units, formatBytes, formatCount, formatDate, formatPercent } from "../lib/format";
import { SAFETY } from "../lib/safety";
import { type Selection, arrowTo, handleSelectionKey, modsOf } from "../lib/selection";
import { ChangeCell, NewChip, RemovedChip } from "./CompareCells";
import { Name } from "./Name";
import { displayName } from "../lib/display";

/** Row heights for the comfortable and compact densities (Settings > Display). */
const ROW_HEIGHT = 28;
const ROW_HEIGHT_COMPACT = 23;
const HEADER_HEIGHT = 40;
const COLUMNS =
  "grid-cols-[minmax(160px,1fr)_84px_96px] @[450px]:grid-cols-[minmax(160px,1fr)_84px_96px_72px] @[520px]:grid-cols-[minmax(180px,1fr)_84px_96px_72px_92px]";
/** While comparing scans, a Change column follows the size. */
// (Spelled out for Tailwind; the third width is CHANGE_WIDTH.)
const COLUMNS_COMPARE =
  "grid-cols-[minmax(160px,1fr)_84px_92px_96px] @[540px]:grid-cols-[minmax(160px,1fr)_84px_92px_96px_72px] @[610px]:grid-cols-[minmax(180px,1fr)_84px_92px_96px_72px_92px]";

interface Props {
  rows: Item[];
  /** The cleanup rules; a row with tag t was matched by rules[t - 1]. */
  rules: Rule[];
  mode: Mode;
  /** The row the keyboard is on (the selection's cursor). */
  selectedId: number;
  /** Item hovered in the treemap (or tree): cross-pane highlight. */
  hoveredId?: number | null;
  onHover?: (id: number | null) => void;
  /** The selection: one or more rows. */
  sel: Selection;
  /** Changes whenever the selected row should be scrolled into view. */
  scrollRequest: number;
  onSelect: (item: Item) => void;
  onToggle: (item: Item) => void;
  onContextMenu: (e: React.MouseEvent, item: Item) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected row. */
  onTrash: (item: Item) => void;
  /** The units sizes are shown in: a change renders the (memoized) tree again. */
  units: Units;
  /** Comparing with a baseline: rows carry a change, shown in a Change column. */
  comparing?: boolean;
  /** Whether rows are sorted by growth (Change column) instead of size. */
  sortByChange?: boolean;
  onSortByChange?: (byChange: boolean) => void;
  /** Compact rows (Settings > Display > Row density). */
  dense?: boolean;
  /** Rows a live refresh just changed: briefly tinted. */
  flash?: ReadonlySet<number>;
}

export const TreeView = memo(function TreeView({
  rows,
  rules,
  mode,
  selectedId,
  hoveredId,
  onHover,
  sel,
  scrollRequest,
  onSelect,
  onToggle,
  onContextMenu,
  onTrash,
  comparing = false,
  sortByChange = false,
  onSortByChange,
  dense = false,
  flash,
}: Props) {
  const columns = comparing ? COLUMNS_COMPARE : COLUMNS;
  const uid = useId();
  const scrollRef = useRef<HTMLDivElement>(null);
  const treeRef = useRef<HTMLDivElement>(null);
  const rowHeight = dense ? ROW_HEIGHT_COMPACT : ROW_HEIGHT;
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => rowHeight,
    overscan: 16,
    // The sticky header sits above the rows inside the scroll container
    // (outside the tree, which may only hold rows).
    scrollMargin: HEADER_HEIGHT,
    scrollPaddingStart: HEADER_HEIGHT,
  });

  useEffect(() => {
    virtualizer.measure(); // the row height changed
  }, [rowHeight, virtualizer]);

  const selectedIndex = rows.findIndex((r) => r.id === selectedId && r.more === 0);
  // The selectable rows in order, for range selection: once per list of rows, not per render.
  const order = useMemo(() => rows.filter((r) => !r.more).map((r) => r.id), [rows]);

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
  const move = (index: number, direction: 1 | -1, key?: React.KeyboardEvent) => {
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
    if (!key || !arrowTo(key, sel, order, row.id)) {
      onSelect(row);
    }
    virtualizer.scrollToIndex(i, { align: "auto" });
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    const row = rows[selectedIndex];
    if (handleSelectionKey(e, sel, order, row?.id)) {
      return;
    }
    switch (e.key) {
      case "ArrowDown":
        move(selectedIndex + 1, 1, e);
        break;
      case "ArrowUp":
        move(selectedIndex < 0 ? 0 : selectedIndex - 1, -1, e);
        break;
      case "PageDown":
        move(selectedIndex + 20, 1, e);
        break;
      case "PageUp":
        move(selectedIndex - 20, -1, e);
        break;
      case "Home":
        move(0, 1, e);
        break;
      case "End":
        move(rows.length - 1, -1, e);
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
  const items = virtualizer.getVirtualItems();
  // Only a row that is rendered can be the active descendant.
  const activeRendered = items.some((v) => v.index === selectedIndex);
  return (
    <div ref={scrollRef} className="group/scroll @container h-full overflow-auto">
      <div>
        {/* Inside the scroll container, so it scrolls sideways with the rows
            and leaves the same room for the scrollbar. */}
        <div
          aria-hidden={!comparing}
          className={`sticky top-0 z-10 grid ${columns} items-center border-b border-line/70 bg-surface px-2 text-[11px] font-medium text-fg-subtle group-has-[[role=tree]:focus-visible]/scroll:border-accent`}
          style={{ height: HEADER_HEIGHT }}
        >
          <div className="pl-[26px]">Name</div>
          {comparing ? (
            <>
              <SortHeader
                label={mode === "alloc" ? "On disk" : "Size"}
                active={!sortByChange}
                title="Sort by size"
                onClick={() => onSortByChange?.(false)}
              />
              <SortHeader
                label="Change"
                active={sortByChange}
                title="Sort by growth: what grew most first, what shrank or went last"
                onClick={() => onSortByChange?.(true)}
              />
            </>
          ) : (
            <div className="text-right">{mode === "alloc" ? "On disk" : "Size"}</div>
          )}
          <div className="pl-3">% of parent</div>
          <div className={`text-right ${comparing ? "hidden @[540px]:block" : "hidden @[450px]:block"}`}>Files</div>
          <div className={`pr-1 text-right ${comparing ? "hidden @[610px]:block" : "hidden @[520px]:block"}`}>
            Modified
          </div>
        </div>
        <div
          ref={treeRef}
          tabIndex={0}
          role="tree"
          aria-label="Folders and files"
          aria-multiselectable="true"
          aria-activedescendant={selectedRow && activeRendered ? rowId(uid, selectedRow) : undefined}
          onKeyDown={onKeyDown}
          onMouseLeave={() => {
            onHover?.(null);
          }}
          className="group relative outline-none"
          style={{ height: virtualizer.getTotalSize() }}
        >
          {items.map((v) => {
            const row = rows[v.index];
            if (!row) {
              return null;
            }
            return (
              <Row
                key={row.more ? `more-${row.id}` : row.id}
                uid={uid}
                row={row}
                rule={row.tag ? rules[row.tag - 1] : undefined}
                mode={mode}
                columns={columns}
                comparing={comparing}
                selected={sel.ids.has(row.id) && !row.more}
                hovered={!row.more && hoveredId === row.id}
                onHover={onHover}
                cursor={row.id === selectedId && !row.more}
                flash={!row.more && !!flash?.has(row.id)}
                top={v.start - HEADER_HEIGHT}
                onSelect={(item, e) => {
                  if (e.button === 2 && sel.ids.has(item.id)) {
                    return; // right-click on the selection: the menu acts on all of it
                  }
                  const mods = modsOf(e);
                  if (mods.toggle || mods.range) {
                    e.preventDefault();
                    treeRef.current?.focus();
                    sel.click(order, item.id, mods);
                  } else {
                    onSelect(item);
                  }
                }}
                height={rowHeight}
                onToggle={onToggle}
                onContextMenu={onContextMenu}
              />
            );
          })}
        </div>
      </div>
    </div>
  );
});

/** A row's element id; uid keeps the trees of several tabs apart. */
const rowId = (uid: string, row: Item) => `${uid}tree-row-${row.id}`;

interface RowProps {
  row: Item;
  rule: Rule | undefined;
  mode: Mode;
  columns: string;
  comparing: boolean;
  selected: boolean;
  hovered: boolean;
  onHover?: (id: number | null) => void;
  /** The row the keyboard is on. */
  cursor: boolean;
  /** A live refresh just changed it. */
  flash: boolean;
  top: number;
  height: number;
  onSelect: (item: Item, e: React.MouseEvent) => void;
  onToggle: (item: Item) => void;
  onContextMenu: (e: React.MouseEvent, item: Item) => void;
  uid: string;
}

function Row({
  uid,
  row,
  rule,
  mode,
  columns,
  comparing,
  selected,
  hovered,
  onHover,
  cursor,
  flash,
  top,
  height,
  onSelect,
  onToggle,
  onContextMenu,
}: RowProps) {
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
        className={`absolute inset-x-1.5 grid ${columns} items-center rounded-md px-1.5 text-fg-subtle`}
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
        {comparing && <ChangeCell change={row.change} mode={mode} />}
        <ShareBar fraction={fraction} label={formatPercent(size, row.parentSize)} muted />
        <div className={`tabular text-right ${comparing ? "hidden @[540px]:block" : "hidden @[450px]:block"}`}>
          {row.files ? formatCount(row.files) : ""}
        </div>
        <div className={comparing ? "hidden @[610px]:block" : "hidden @[520px]:block"} />
      </div>
    );
  }

  const removed = !!row.change?.removed;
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
      id={rowId(uid, row)}
      role="treeitem"
      aria-level={row.depth + 1}
      aria-selected={selected}
      aria-expanded={row.hasChildren ? row.expanded : undefined}
      className={`group/row absolute inset-x-1.5 grid ${columns} cursor-default items-center rounded-md px-1.5 transition-colors ${
        selected ? "bg-select group-focus:bg-select-focus" : hovered ? "bg-hover" : "hover:bg-hover"
      } ${cursor ? "group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]" : ""} ${flash ? "live-flash" : ""}`}
      style={{ top, height }}
      onMouseEnter={() => {
        onHover?.(row.id);
      }}
      onMouseDown={(e) => {
        onSelect(row, e);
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
      <div className="flex min-w-0 items-center gap-1.5" style={{ paddingLeft: indent }}>
        <button
          aria-hidden
          className={`no-drag -mr-0.5 flex size-[18px] shrink-0 items-center justify-center rounded text-fg-subtle hover:bg-pressed hover:text-fg ${
            row.hasChildren ? "" : "invisible"
          }`}
          onMouseDown={(e) => {
            e.stopPropagation();
            e.preventDefault(); // never focused: it is hidden from assistive tech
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
          className={`min-w-12 truncate ${row.isDir ? "font-medium" : ""} ${(row.link && !row.followed) || row.mount || row.excluded || removed || row.hidden ? "text-fg-subtle" : ""} ${
            removed ? "line-through decoration-fg-subtle/60" : ""
          }`}
          title={displayName(row.linkTarget ? `${row.name} → ${row.linkTarget}` : row.name)}
        >
          <Name text={row.name} />
          {row.linkTarget && (
            <span className="ml-1.5 text-[11px]">
              → <Name text={row.linkTarget} />
            </span>
          )}
        </span>
        {row.change?.new && row.depth > 0 && <NewChip />}
        {removed && <RemovedChip />}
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
            className={`max-w-[40%] min-w-0 truncate rounded px-1.5 text-[11px] leading-4 ${SAFETY[rule.safety].chip}`}
            title={`${rule.description}\n${SAFETY[rule.safety].label}: ${SAFETY[rule.safety].hint}`}
          >
            {rule.name}
          </span>
        )}
        {row.error && (
          <span
            role="img"
            aria-label="Some contents could not be read"
            title="Some contents could not be read (access denied)"
          >
            <TriangleAlert className="size-3.5 shrink-0 text-warn" aria-hidden />
          </span>
        )}
        <button
          type="button"
          tabIndex={-1}
          title="Actions"
          aria-label={`Actions for ${displayName(row.name)}`}
          className="ml-auto flex size-5 shrink-0 items-center justify-center rounded text-fg-subtle opacity-0 transition-opacity group-hover/row:opacity-100 hover:bg-pressed hover:text-fg"
          onMouseDown={(e) => {
            e.stopPropagation();
          }}
          onClick={(e) => {
            e.stopPropagation();
            onContextMenu(e, row);
          }}
        >
          <Ellipsis className="size-3.5" />
        </button>
      </div>
      <div
        className={`tabular text-right ${
          removed ? "text-fg-subtle" : row.isDir || fraction >= 0.01 ? "font-medium text-fg" : "text-fg-muted"
        }`}
      >
        {sizeless ? (
          ""
        ) : (
          <>
            {/* The row is read as one line: say what each number is. */}
            <span className="sr-only">{mode === "alloc" ? ", on disk " : ", "}</span>
            {formatBytes(size)}
          </>
        )}
      </div>
      {comparing && <ChangeCell change={row.change} mode={mode} />}
      {sizeless ? <div /> : <ShareBar fraction={fraction} label={formatPercent(size, row.parentSize)} />}
      <div
        className={`tabular text-right text-fg-subtle ${comparing ? "hidden @[540px]:block" : "hidden @[450px]:block"}`}
      >
        {row.isDir ? (
          <>
            <span className="sr-only">, </span>
            {formatCount(row.files)}
            <span className="sr-only"> {row.files === 1 ? "file" : "files"}</span>
          </>
        ) : (
          ""
        )}
      </div>
      <div
        className={`tabular pr-1 text-right text-fg-subtle ${
          comparing ? "hidden @[610px]:block" : "hidden @[520px]:block"
        }`}
      >
        {row.mtime > 0 && <span className="sr-only">, modified </span>}
        {formatDate(row.mtime)}
      </div>
    </div>
  );
}

/** A row's share of its folder: a slim bar (aligned with formatPercent >= 0.5%) and the percentage. */
function ShareBar({ fraction, label, muted }: { fraction: number; label: string; muted?: boolean }) {
  const showBar = fraction >= 0.005;
  return (
    <div className="flex items-center gap-2 pl-3">
      <div className={`h-1 flex-1 overflow-hidden rounded-full ${showBar ? "bg-track" : ""}`}>
        {showBar && (
          <div
            className={`h-full min-w-[2px] rounded-full ${muted ? "bg-fg-subtle/50" : "bg-bar"}`}
            style={{ width: `${Math.min(100, fraction * 100)}%` }}
          />
        )}
      </div>
      <span className={`tabular w-9 shrink-0 text-right text-[12px] ${showBar ? "text-fg-muted" : "text-fg-subtle"}`}>
        <span className="sr-only">, </span>
        {label}
        <span className="sr-only"> of the folder</span>
      </span>
    </div>
  );
}

/** A column header that sorts the tree while comparing. */
function SortHeader({
  label,
  active,
  title,
  onClick,
}: {
  label: string;
  active: boolean;
  title: string;
  onClick: () => void;
}) {
  return (
    <button
      className={`no-drag -mr-1 truncate rounded px-1 text-right focus-ring hover:bg-hover hover:text-fg ${
        active ? "font-semibold text-fg" : ""
      }`}
      title={title}
      aria-pressed={active}
      onMouseDown={(e) => {
        // Keep the tree's keyboard focus where it is.
        e.preventDefault();
      }}
      onClick={onClick}
    >
      {label}
      {active && " ↓"}
    </button>
  );
}
