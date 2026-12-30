import { memo, useEffect, useId, useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ChevronRight, Ellipsis, File, Folder, FolderOpen, HardDrive, Link2, TriangleAlert } from "lucide-react";
import { type Item, type Mode, type Rule, sizeOf } from "../lib/api";
import { type Units, formatBytes, formatCount, formatDate, formatPercent } from "../lib/format";
import { SAFETY } from "../lib/safety";
import { type Selection, arrowTo, handleSelectionKey, modsOf } from "../lib/selection";
import {
  type ColumnId,
  type SortKey,
  OPTIONAL_COLUMNS,
  type Measure,
  NAME_MIN,
  attributesOf,
  avgFileSize,
  canvasMeasure,
  dateSamples,
  fitColumns,
  fitWidth,
  roughMeasure,
  savedOf,
  savedTitle,
  shortOwner,
  showSaved,
} from "../lib/columns";
import { type OwnerFetcher, useOwners } from "../lib/owners";
import { CHANGE_WIDTH, ChangeCell, NewChip, RemovedChip } from "./CompareCells";
import { ContextMenu, type MenuItem } from "./ContextMenu";
import { Name } from "./Name";
import { displayName } from "../lib/display";

/** Row heights for the comfortable and compact densities (Settings > Display). */
const ROW_HEIGHT = 28;
const ROW_HEIGHT_COMPACT = 23;
const HEADER_HEIGHT = 40;
/** A column after the name: the fixed ones and the optional ones (lib/columns). */
type TrackId = "size" | "change" | "share" | "files" | "modified" | ColumnId;
interface Track {
  id: TrackId;
  width: number;
}
const OPTIONAL_BY_ID = new Map(OPTIONAL_COLUMNS.map((c) => [c.id, c]));
/**
 * The columns that go first when the pane is narrow: the optional ones (the
 * last first), then Modified, then Files.
 */
const EXTRAS: ReadonlySet<string> = new Set(OPTIONAL_COLUMNS.map((c) => c.id));
const DROP_ORDER: readonly string[] = [...OPTIONAL_COLUMNS.map((c) => c.id).reverse(), "modified", "files"];

/**
 * The widths of the columns that hold counts and dates: wide enough for the
 * largest count in the tree and the longest date in this locale
 * ("9.871.915", "28. Sept. 2026"), never less than the defaults.
 */
interface Widths {
  files: number;
  folders: number;
  modified: number;
}

/** The columns to show, in order, for these choices (before fitting them to the width). */
function wantedTracks(comparing: boolean, optional: readonly ColumnId[], widths: Widths): Track[] {
  const tracks: Track[] = [{ id: "size", width: 84 }];
  if (comparing) {
    tracks.push({ id: "change", width: CHANGE_WIDTH });
  }
  tracks.push({ id: "share", width: 96 }, { id: "files", width: widths.files });
  for (const id of optional) {
    tracks.push({ id, width: id === "folders" ? widths.folders : (OPTIONAL_BY_ID.get(id)?.width ?? 72) });
  }
  tracks.push({ id: "modified", width: widths.modified });
  return tracks;
}

/**
 * Measures text in the font of an element (the tree's rows), measured again
 * once web fonts have loaded; a rough estimate where nothing can be drawn.
 */
function useMeasure(ref: React.RefObject<HTMLElement | null>): Measure {
  const [font, setFont] = useState("");
  useEffect(() => {
    const read = () => {
      const el = ref.current;
      if (el) {
        const cs = getComputedStyle(el);
        setFont(`${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`);
      }
    };
    read();
    let live = true;
    // Not in every DOM (tests).
    const fonts = (document as { fonts?: FontFaceSet }).fonts;
    void fonts?.ready.then(() => {
      if (live) {
        read();
      }
    });
    return () => {
      live = false;
    };
  }, [ref]);
  return useMemo(() => canvasMeasure(font) ?? roughMeasure(), [font]);
}

/** The width of an element, kept up to date (0 until measured). */
function useWidth(ref: React.RefObject<HTMLElement | null>): number {
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") {
      return;
    }
    const ro = new ResizeObserver(() => {
      setWidth(el.clientWidth);
    });
    ro.observe(el);
    return () => {
      ro.disconnect();
    };
  }, [ref]);
  return width;
}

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
  /** The optional columns shown (Settings > Display), in display order. */
  columns?: readonly ColumnId[];
  /** Shows or hides the optional columns (the header's right-click menu). */
  onColumnsChange?: (columns: ColumnId[]) => void;
  /** What each folder's children are sorted by (not while comparing). */
  sortKey?: SortKey;
  onSortKey?: (key: SortKey) => void;
  /** Reads the owners of rows for the Owner column; ownerKey changes with the scan. */
  fetchOwners?: OwnerFetcher;
  ownerKey?: unknown;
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
  columns: optional = NO_COLUMNS,
  onColumnsChange,
  sortKey = "size",
  onSortKey,
  fetchOwners,
  ownerKey,
}: Props) {
  const uid = useId();
  const scrollRef = useRef<HTMLDivElement>(null);
  const width = useWidth(scrollRef);
  const measure = useMeasure(scrollRef);
  // The root row comes first and holds the most; the others are cheap to check.
  const [maxFiles, maxDirs] = useMemo(() => {
    let files = 0;
    let dirs = 0;
    for (const r of rows) {
      files = Math.max(files, r.files);
      dirs = Math.max(dirs, r.dirs);
    }
    return [files, dirs];
  }, [rows]);
  const widths = useMemo<Widths>(
    () => ({
      files: fitWidth([formatCount(maxFiles)], 72, measure),
      folders: fitWidth([formatCount(maxDirs)], OPTIONAL_BY_ID.get("folders")?.width ?? 60, measure),
      modified: Math.max(92, fitWidth(dateSamples(formatDate), 0, measure) + 4), // and its pr-1
    }),
    [maxFiles, maxDirs, measure],
  );
  const wanted = useMemo(() => wantedTracks(comparing, optional, widths), [comparing, optional, widths]);
  const tracks = useMemo(() => fitColumns(width, wanted, DROP_ORDER, EXTRAS), [width, wanted]);
  const trackIds = useMemo(() => tracks.map((t) => t.id), [tracks]);
  const template = `minmax(${NAME_MIN}px,1fr) ${tracks.map((t) => `${t.width}px`).join(" ")}`;
  const [columnMenu, setColumnMenu] = useState<{ x: number; y: number } | null>(null);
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
  const showOwner = trackIds.includes("owner");
  const onScreen = showOwner
    ? items.flatMap((v) => {
        const r = rows[v.index];
        return r && !r.more ? [r.id] : [];
      })
    : [];
  const owners = useOwners(showOwner ? fetchOwners : undefined, ownerKey, onScreen);
  // Sorting by a column needs it on screen; while comparing, rows sort by size or change.
  const sortable = !comparing && !!onSortKey;
  const sortHeaders = sortable && tracks.some((t) => OPTIONAL_BY_ID.get(t.id as ColumnId)?.sort);
  const sortBy = (key: SortKey) => {
    onSortKey?.(key);
  };
  // Columns chosen but left out for lack of room.
  const squeezed = OPTIONAL_COLUMNS.filter((c) => optional.includes(c.id) && !trackIds.includes(c.id)).map(
    (c) => c.title,
  );
  const columnItems: MenuItem[] = OPTIONAL_COLUMNS.map((c) => {
    const on = optional.includes(c.id);
    const squeezed = on && !trackIds.includes(c.id);
    return {
      label: squeezed ? `${c.title} (pane too narrow)` : c.title,
      hint: c.description,
      checked: on,
      keepOpen: true,
      onSelect: () => {
        const next = new Set(optional);
        if (on) {
          next.delete(c.id);
        } else {
          next.add(c.id);
        }
        onColumnsChange?.(OPTIONAL_COLUMNS.filter((x) => next.has(x.id)).map((x) => x.id));
      },
    };
  });
  // Only a row that is rendered can be the active descendant.
  const activeRendered = items.some((v) => v.index === selectedIndex);
  return (
    <div ref={scrollRef} className="group/scroll @container h-full overflow-auto">
      <div>
        {/* Inside the scroll container, so it scrolls sideways with the rows
            and leaves the same room for the scrollbar. */}
        <div
          aria-hidden={!comparing && !sortHeaders && squeezed.length === 0}
          className="sticky top-0 z-10 grid items-center border-b border-line/70 bg-surface px-2 text-[11px] font-medium text-fg-subtle group-has-[[role=tree]:focus-visible]/scroll:border-accent"
          style={{ height: HEADER_HEIGHT, gridTemplateColumns: template }}
          title={onColumnsChange ? "Right-click to choose columns" : undefined}
          onContextMenu={(e) => {
            if (!onColumnsChange) {
              return;
            }
            e.preventDefault();
            setColumnMenu({ x: e.clientX, y: e.clientY });
          }}
          onKeyDown={(e) => {
            // On a header button: the Menu key or Shift+F10 opens the column chooser.
            if (onColumnsChange && (e.key === "ContextMenu" || (e.shiftKey && e.key === "F10"))) {
              e.preventDefault();
              const r = (e.target as HTMLElement).getBoundingClientRect();
              setColumnMenu({ x: r.left, y: r.bottom + 2 });
            }
          }}
        >
          <div className="flex min-w-0 items-center gap-2 pl-[26px]">
            Name
            {squeezed.length > 0 && onColumnsChange && (
              <button
                type="button"
                className="no-drag mr-1 ml-auto shrink-0 rounded px-1.5 py-0.5 font-normal text-fg-subtle focus-ring hover:bg-hover hover:text-fg"
                title={`Too narrow for ${squeezed.join(", ")}: widen the pane, or choose fewer columns`}
                aria-haspopup="menu"
                onMouseDown={(e) => {
                  e.preventDefault();
                }}
                onClick={(e) => {
                  const r = e.currentTarget.getBoundingClientRect();
                  setColumnMenu({ x: r.left, y: r.bottom + 2 });
                }}
              >
                +{squeezed.length} hidden
              </button>
            )}
          </div>
          {tracks.map((t) => {
            const label = mode === "alloc" ? "On disk" : "Size";
            switch (t.id) {
              case "size":
                return comparing ? (
                  <SortHeader
                    key={t.id}
                    label={label}
                    active={!sortByChange}
                    title="Sort by size"
                    onClick={() => onSortByChange?.(false)}
                  />
                ) : sortHeaders ? (
                  <SortHeader
                    key={t.id}
                    label={label}
                    active={sortKey === "size"}
                    title="Sort by size"
                    onClick={() => {
                      sortBy("size");
                    }}
                  />
                ) : (
                  <div key={t.id} className="text-right">
                    {label}
                  </div>
                );
              case "change":
                return (
                  <SortHeader
                    key={t.id}
                    label="Change"
                    active={sortByChange}
                    title="Sort by growth: what grew most first, what shrank or went last"
                    onClick={() => onSortByChange?.(true)}
                  />
                );
              case "share":
                return (
                  <div key={t.id} className="pl-3">
                    % of parent
                  </div>
                );
              case "files":
                return (
                  <div key={t.id} className="text-right">
                    Files
                  </div>
                );
              case "modified":
                return (
                  <div key={t.id} className="pr-1 text-right">
                    Modified
                  </div>
                );
              case "folders":
              case "avgSize":
              case "saved":
              case "attributes":
              case "owner": {
                const c = OPTIONAL_BY_ID.get(t.id);
                if (!c) {
                  return <div key={t.id} />;
                }
                return c.sort && sortable ? (
                  <SortHeader
                    key={t.id}
                    label={c.label}
                    active={sortKey === c.sort}
                    title={`${c.title}: ${c.description} Click to sort by it.`}
                    onClick={() => {
                      sortBy(c.sort ?? "size");
                    }}
                  />
                ) : (
                  <div key={t.id} className={`truncate ${c.text ? "pl-3" : "text-right"}`} title={c.description}>
                    {c.label}
                  </div>
                );
              }
            }
          })}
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
                template={template}
                tracks={trackIds}
                owner={showOwner && !row.more ? owners.get(row.id) : undefined}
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
      {columnMenu && (
        <ContextMenu
          x={columnMenu.x}
          y={columnMenu.y}
          items={columnItems}
          onClose={() => {
            setColumnMenu(null);
          }}
        />
      )}
    </div>
  );
});

const NO_COLUMNS: readonly ColumnId[] = [];

/** A row's element id; uid keeps the trees of several tabs apart. */
const rowId = (uid: string, row: Item) => `${uid}tree-row-${row.id}`;

interface RowProps {
  row: Item;
  rule: Rule | undefined;
  mode: Mode;
  /** The grid columns, and which column each cell after the name is. */
  template: string;
  tracks: readonly TrackId[];
  /** The owner, "" if it could not be read, undefined if not read (yet). */
  owner: string | undefined;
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
  template,
  tracks,
  owner,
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
        className="absolute inset-x-1.5 grid items-center rounded-md px-1.5 text-fg-subtle"
        style={{ top, height, gridTemplateColumns: template }}
        onContextMenu={(e) => {
          e.preventDefault();
        }}
      >
        <div className="flex min-w-0 items-center gap-1.5" style={{ paddingLeft: indent + 22 }}>
          <Ellipsis className="size-4 shrink-0" strokeWidth={1.75} />
          <span className="truncate">{formatCount(row.more)} smaller items</span>
        </div>
        {tracks.map((t) => {
          switch (t) {
            case "size":
              return (
                <div key={t} className="tabular truncate text-right">
                  {formatBytes(size)}
                </div>
              );
            case "share":
              return <ShareBar key={t} fraction={fraction} label={formatPercent(size, row.parentSize)} muted />;
            case "files":
              return (
                <div key={t} className="tabular truncate text-right">
                  {row.files ? formatCount(row.files) : ""}
                </div>
              );
            case "folders":
              return (
                <div key={t} className="tabular truncate text-right">
                  {row.dirs ? formatCount(row.dirs) : ""}
                </div>
              );
            case "avgSize":
              return (
                <div key={t} className="tabular truncate text-right">
                  {row.files ? formatBytes(Math.round(size / row.files)) : ""}
                </div>
              );
            case "change":
              return <ChangeCell key={t} change={row.change} mode={mode} />;
            case "modified":
            case "saved":
            case "attributes":
            case "owner":
              return <div key={t} />;
          }
        })}
      </div>
    );
  }

  const removed = !!row.change?.removed;
  const Icon = row.depth === 0 ? HardDrive : row.link ? Link2 : row.isDir ? (row.expanded ? FolderOpen : Folder) : File;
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
      className={`group/row absolute inset-x-1.5 grid cursor-default items-center rounded-md px-1.5 transition-colors ${
        selected ? "bg-select group-focus:bg-select-focus" : hovered ? "bg-hover" : "hover:bg-hover"
      } ${cursor ? "group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]" : ""} ${flash ? "live-flash" : ""}`}
      style={{ top, height, gridTemplateColumns: template }}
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
      {tracks.map((t) => (
        <Cell key={t} track={t} row={row} mode={mode} size={size} fraction={fraction} owner={owner} />
      ))}
    </div>
  );
}

/** A cell after the name of a row (not a "more items" row). */
function Cell({
  track,
  row,
  mode,
  size,
  fraction,
  owner,
}: {
  track: TrackId;
  row: Item;
  mode: Mode;
  size: number;
  fraction: number;
  owner: string | undefined;
}) {
  const removed = !!row.change?.removed;
  // No size: links not followed, mount points, excluded folders.
  const sizeless = (row.link && !row.followed) || (row.isDir && row.mount) || row.excluded;
  const secondary = "tabular truncate text-right text-fg-subtle";
  switch (track) {
    case "size":
      return (
        <div
          className={`tabular truncate text-right ${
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
      );
    case "change":
      return <ChangeCell change={row.change} mode={mode} />;
    case "share":
      return sizeless ? <div /> : <ShareBar fraction={fraction} label={formatPercent(size, row.parentSize)} />;
    case "files":
      return (
        <div className="tabular truncate text-right text-fg-subtle">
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
      );
    case "modified":
      return (
        <div className="tabular truncate pr-1 text-right text-fg-subtle">
          {row.mtime > 0 && <span className="sr-only">, modified </span>}
          {formatDate(row.mtime)}
        </div>
      );
    case "folders":
      return (
        <div className={secondary}>
          {row.isDir && !sizeless ? (
            <>
              <span className="sr-only">, </span>
              {formatCount(row.dirs)}
              <span className="sr-only"> {row.dirs === 1 ? "folder" : "folders"}</span>
            </>
          ) : (
            ""
          )}
        </div>
      );
    case "avgSize": {
      const avg = sizeless ? null : avgFileSize(row, mode);
      return (
        <div className={secondary}>
          {avg !== null && (
            <>
              <span className="sr-only">, average file </span>
              {formatBytes(avg)}
            </>
          )}
        </div>
      );
    }
    case "saved": {
      const saved = savedOf(row);
      const show = showSaved(row, saved);
      return (
        <div className={secondary} title={show ? savedTitle(row, saved) : undefined}>
          {show && (
            <>
              <span className="sr-only">, saves </span>
              {formatBytes(saved)}
              <span className="sr-only"> on disk</span>
            </>
          )}
        </div>
      );
    }
    case "attributes": {
      const attrs = attributesOf(row);
      return (
        <div
          className="truncate pl-3 text-[11px] font-medium tracking-wider text-fg-subtle"
          title={attrs.length ? attrs.map((a) => `${a.letter}  ${a.label}`).join("\n") : undefined}
        >
          {attrs.length > 0 && <span className="sr-only">, {attrs.map((a) => a.label).join(", ")}</span>}
          <span aria-hidden>{attrs.map((a) => a.letter).join("")}</span>
        </div>
      );
    }
    case "owner":
      return (
        <div className="truncate pl-3 text-[12px] text-fg-subtle" title={owner === "" ? undefined : owner}>
          {owner === undefined ? (
            ""
          ) : owner === "" ? (
            <span aria-hidden>—</span>
          ) : (
            <>
              <span className="sr-only">, owner </span>
              {shortOwner(owner)}
            </>
          )}
        </div>
      );
  }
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
      className={`no-drag -mr-1 max-w-full justify-self-end truncate rounded px-1 text-right focus-ring hover:bg-hover hover:text-fg ${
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
