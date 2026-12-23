import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { CircleHelp, File, Folder, LoaderCircle, Search as SearchIcon, SearchX, TriangleAlert, X } from "lucide-react";
import { Disk, type Mode, type Rule, isMac, sizeOf } from "../lib/api";
import type { SearchItem, SearchResult } from "../../bindings/diskvis/internal/scan/models";
import { formatBytes, formatCount, formatDate, middleEllipsis } from "../lib/format";
import { useLive } from "../lib/hooks";
import { type Filter, filterValue, removeRange, setFilter } from "../lib/searchQuery";
import { type Selection, arrowTo, handleSelectionKey, modsOf } from "../lib/selection";
import { SAFETY } from "../lib/safety";
import { EmptyState } from "./EmptyState";
import { errorText } from "../lib/errors";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { Segmented } from "./Segmented";

const ROW_HEIGHT = 42;
const PAGE = 500;
const MAX_LIMIT = 20000;
const shortcut = isMac ? "⌘F" : "Ctrl+F";

/**
 * The search field, at the top of the Search view. Escape clears it; on an
 * empty field (or with ×) it goes back to the view the search was started
 * from (onLeave).
 */
export function SearchBox({
  id,
  query,
  onQuery,
  onLeave,
  onFocusResults,
}: {
  id: string;
  query: string;
  onQuery: (q: string) => void;
  /** The search was cleared: back to where it came from. */
  onLeave: () => void;
  /** Enter or ArrowDown: on to the results. */
  onFocusResults: () => void;
}) {
  return (
    <div className="relative flex min-w-40 flex-1 items-center">
      <SearchIcon className="pointer-events-none absolute left-2 size-3.5 text-fg-subtle" />
      <input
        id={id}
        type="search"
        role="searchbox"
        aria-label="Search this scan"
        placeholder={`Search names, sizes, dates… (${shortcut})`}
        spellCheck={false}
        autoComplete="off"
        value={query}
        onChange={(e) => {
          onQuery(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            if (query) {
              onQuery("");
            } else {
              onLeave();
            }
          } else if (e.key === "Enter" || e.key === "ArrowDown") {
            e.preventDefault();
            onFocusResults();
          }
        }}
        className="h-7 w-full rounded-md border border-control bg-surface pr-7 pl-7 text-[12px] text-fg outline-none placeholder:text-fg-subtle focus:border-accent focus:shadow-[0_0_0_1px_var(--color-accent)] [&::-webkit-search-cancel-button]:hidden"
      />
      {query && (
        <button
          className="absolute right-1 flex size-5 items-center justify-center rounded text-fg-subtle hover:bg-hover hover:text-fg"
          title="Clear the search"
          aria-label="Clear the search"
          tabIndex={-1}
          onClick={onLeave}
        >
          <X className="size-3.5" />
        </button>
      )}
    </div>
  );
}

/** Follows `value` once it has stopped changing for `ms`. */
function useDebounced<T>(value: T, ms: number): T {
  const [shown, setShown] = useState(value);
  useEffect(() => {
    const id = window.setTimeout(() => {
      setShown(value);
    }, ms);
    return () => {
      window.clearTimeout(id);
    };
  }, [value, ms]);
  return shown;
}

type SortKey = "size" | "small" | "name" | "date" | "old" | "path";
const SORTS: Record<SortKey, { label: string; sort: string; reverse: boolean }> = {
  size: { label: "Largest first", sort: "size", reverse: false },
  small: { label: "Smallest first", sort: "size", reverse: true },
  name: { label: "Name", sort: "name", reverse: false },
  date: { label: "Newest first", sort: "date", reverse: false },
  old: { label: "Oldest first", sort: "date", reverse: true },
  path: { label: "Path", sort: "path", reverse: false },
};

interface Option {
  label: string;
  term: string;
}
const TYPE_OPTIONS: Option[] = [
  { label: "Any type", term: "" },
  { label: "Videos", term: "type:video" },
  { label: "Images", term: "type:image" },
  { label: "Audio", term: "type:audio" },
  { label: "Archives", term: "type:archive" },
  { label: "Disk images", term: "type:disk-image" },
  { label: "Documents", term: "type:document" },
  { label: "Code", term: "type:code" },
  { label: "Installers", term: "type:installer" },
];
const SIZE_OPTIONS: Option[] = [
  { label: "Any size", term: "" },
  { label: "Over 10 MB", term: "size>10MB" },
  { label: "Over 100 MB", term: "size>100MB" },
  { label: "Over 1 GB", term: "size>1GB" },
  { label: "Over 10 GB", term: "size>10GB" },
  { label: "Empty", term: "size=0" },
];
const MODIFIED_OPTIONS: Option[] = [
  { label: "Any time", term: "" },
  { label: "Last 7 days", term: "newer:7d" },
  { label: "Last 30 days", term: "newer:30d" },
  { label: "Older than 6 months", term: "older:6mo" },
  { label: "Older than 1 year", term: "older:1y" },
  { label: "Older than 3 years", term: "older:3y" },
];
const KIND_OPTIONS: Option[] = [
  { label: "All", term: "" },
  { label: "Files", term: "is:file" },
  { label: "Folders", term: "is:folder" },
];

const EXAMPLES: { query: string; hint: string }[] = [
  { query: "*.iso", hint: "names matching a pattern (* and ?)" },
  { query: "size>1GB is:file", hint: "files over 1 GB" },
  { query: "type:video older:1y", hint: "videos untouched for a year" },
  { query: "is:folder in:node_modules -in:.pnpm", hint: "inside a folder of that name" },
  { query: "rule:node-modules", hint: "matches of a cleanup rule (also is:tagged, safety:safe)" },
  { query: "re:^IMG_\\d+\\.jpe?g$", hint: "a regular expression" },
  { query: "path:Downloads modified<2025-01-01", hint: "path contains, modified before" },
];

interface Props {
  generation: number;
  rootId: number;
  rootPath: string;
  /** The folder the right-hand panel shows (its breadcrumbs). */
  focusId: number;
  /** Search only in focusId ("In <folder>", the switch beside the breadcrumbs), else the whole scan. */
  inFolder: boolean;
  mode: Mode;
  /** Hidden items are listed (Settings > Display); off, they are not searched unless the query says is:hidden. */
  showHidden: boolean;
  /** Changes while a scan runs: the results are refreshed now and then. */
  tick: number;
  query: string;
  onQuery: (q: string) => void;
  /** Clears the search and goes back to the view it was started from. */
  onLeave: () => void;
  /** The id of the search field (unique per tab). */
  inputId: string;
  rules: Rule[];
  sel: Selection;
  /** A plain click: selects the item and shows it in the tree. */
  onOpen: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Delete (Cmd+Backspace on macOS) on the cursor's item. */
  onTrash: (id: number) => void;
  /** The id of the results list (unique per tab): the search box moves focus to it. */
  resultsId: string;
  /** The tab is in the background: nothing is searched or refreshed until it is shown. */
  paused?: boolean;
}

type Result = SearchResult & { items: SearchItem[]; query: string };

/** The Search tab: filters, a summary and the results. */
export function Search(p: Props) {
  const { generation, query, onQuery, mode, sel, showHidden } = p;
  const [sortKey, setSortKey] = useState<SortKey>("size");
  const [limit, setLimit] = useState(PAGE);
  const debounced = useDebounced(query.trim(), 180);
  const scope = p.inFolder ? p.focusId : p.rootId;
  const { sort, reverse } = SORTS[sortKey];

  // Back to the first page when the search changes.
  const searchKey = `${generation}|${debounced}|${scope}|${mode}|${sortKey}`;
  const [lastKey, setLastKey] = useState(searchKey);
  if (searchKey !== lastKey) {
    setLastKey(searchKey);
    setLimit(PAGE);
  }

  const [pending, setPending] = useState(false);
  // Why the newest search failed (not a mistake in the query: that is in the result).
  const [failure, setFailure] = useState<string | null>(null);
  // Counts searches: only the newest one ends the spinner.
  const searchSeq = useRef(0);
  const result = useLive<Result | null>(
    () => {
      const my = ++searchSeq.current;
      if (!generation || !debounced) {
        setPending(false);
        return null;
      }
      setPending(true);
      const q = debounced;
      return Disk.Search(generation, { query: q, scope, mode, sort, reverse, limit })
        .then((r): Result => {
          if (my === searchSeq.current) {
            setFailure(null);
          }
          return { ...r, items: r.items ?? [], terms: r.terms ?? [], query: q };
        })
        .catch((e: unknown) => {
          // A newer search cancelled this one; its answer is on the way.
          if (String(e).includes("context canceled")) {
            return null;
          }
          if (my === searchSeq.current) {
            setFailure(errorText(e));
          }
          return null;
        })
        .finally(() => {
          if (my === searchSeq.current) {
            setPending(false);
          }
        });
    },
    [generation, debounced, scope, mode, sort, reverse, limit, showHidden],
    p.tick,
    2500,
    generation,
    p.paused,
  );

  const setTerm = (filter: Filter, term: string) => {
    onQuery(setFilter(query, filter, term));
  };

  const shown = result;
  const stale = !!result && result.query !== debounced;

  return (
    <div className="flex h-full flex-col">
      <div className="flex shrink-0 items-center gap-1.5 px-3 pt-2">
        <SearchBox
          id={p.inputId}
          query={query}
          onQuery={onQuery}
          onLeave={p.onLeave}
          onFocusResults={() => {
            document.getElementById(p.resultsId)?.focus();
          }}
        />
        <SyntaxHelp
          onQuery={(q) => {
            onQuery(q);
            document.getElementById(p.inputId)?.focus();
          }}
        />
        <select
          aria-label="Sort by"
          className="h-7 shrink-0 rounded-md border border-control bg-surface px-1.5 text-[12px] text-fg focus-ring"
          value={sortKey}
          onChange={(e) => {
            setSortKey(e.target.value as SortKey);
          }}
        >
          {Object.entries(SORTS).map(([k, s]) => (
            <option key={k} value={k}>
              {s.label}
            </option>
          ))}
        </select>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-line px-3 py-2">
        <Segmented
          label="Kind"
          size="sm"
          options={KIND_OPTIONS.map((o) => [o.term, o.label] as const)}
          value={kindTerm(filterValue(query, "kind"))}
          onChange={(t) => {
            setTerm("kind", t);
          }}
        />
        <FilterSelect
          label="Type"
          options={TYPE_OPTIONS}
          value={filterValue(query, "type")}
          onChange={(t) => {
            setTerm("type", t);
          }}
        />
        <FilterSelect
          label="Size"
          options={SIZE_OPTIONS}
          value={filterValue(query, "size")}
          onChange={(t) => {
            setTerm("size", t);
          }}
        />
        <FilterSelect
          label="Modified"
          options={MODIFIED_OPTIONS}
          value={filterValue(query, "modified")}
          onChange={(t) => {
            setTerm("modified", t);
          }}
        />
        <FilterSelect
          label="Cleanup"
          options={[
            { label: "Any or no rule", term: "" },
            { label: "Any cleanup rule", term: "is:tagged" },
            { label: "Safe to delete", term: "safety:safe" },
            { label: "Rebuildable", term: "safety:rebuildable" },
            { label: "Needs review", term: "safety:review" },
            ...p.rules.map((r) => ({ label: r.name, term: `rule:${r.id}` })),
          ]}
          value={filterValue(query, "cleanup")}
          onChange={(t) => {
            setTerm("cleanup", t);
          }}
        />
      </div>

      {failure && debounced ? (
        <div
          role="alert"
          className="flex shrink-0 items-center gap-2 border-b border-line bg-danger/8 px-3 py-1.5 text-[12px] text-danger-text"
        >
          <TriangleAlert className="size-3.5 shrink-0" />
          <span className="min-w-0 truncate select-text" title={failure}>
            Could not search: {failure}
          </span>
        </div>
      ) : shown?.error ? (
        <div
          role="alert"
          className="flex shrink-0 items-center gap-2 border-b border-line bg-danger/8 px-3 py-1.5 text-[12px] text-danger-text"
        >
          <TriangleAlert className="size-3.5 shrink-0" />
          <span className="min-w-0 truncate select-text">
            {shown.error.msg}
            {shown.query === query.trim() && (
              <span className="ml-1.5 font-mono text-fg-muted">
                “{shown.query.slice(shown.error.start, shown.error.end)}”
              </span>
            )}
          </span>
        </div>
      ) : (
        (shown?.terms?.length ?? 0) > 0 && (
          <div className="flex shrink-0 flex-wrap items-center gap-1 border-b border-line px-3 py-1.5">
            {shown?.terms?.map((t) => (
              <span
                key={`${t.start}-${t.raw}`}
                className={`inline-flex h-6 max-w-full items-center gap-1 rounded-full border pr-0.5 pl-2.5 text-[12px] ${
                  t.negated
                    ? "border-danger/30 bg-danger/8 text-danger-text"
                    : "border-accent/30 bg-select text-accent-text"
                }`}
                title={t.raw}
              >
                <span className="truncate">{t.label}</span>
                <button
                  className="flex size-5 shrink-0 items-center justify-center rounded-full focus-ring hover:bg-hover"
                  aria-label={`Remove filter ${t.label}`}
                  title="Remove"
                  onClick={() => {
                    // The offsets are those of the query that was searched.
                    const q = shown.query === query.trim() ? query.trim() : null;
                    onQuery(q ? removeRange(q, t.start, t.end) : query.replace(t.raw, ""));
                  }}
                >
                  <X className="size-3" />
                </button>
              </span>
            ))}
          </div>
        )
      )}

      <div className="flex h-9 shrink-0 items-center gap-2 px-3 text-[12px] text-fg-muted">
        <span className="tabular min-w-0 flex-1 truncate" aria-live="polite">
          {shown && !shown.error && debounced ? (
            <>
              <span className="font-semibold text-fg">
                {formatCount(shown.total)} {shown.total === 1 ? "match" : "matches"}
              </span>
              {" · "}
              <span className="font-semibold text-fg">{formatBytes(mode === "alloc" ? shown.alloc : shown.size)}</span>
              {shown.total > shown.items.length && (
                <span className="text-fg-subtle"> · showing {formatCount(shown.items.length)}</span>
              )}
              {shown.skippedHidden > 0 && (
                <span
                  className="text-fg-subtle"
                  title="Hidden items are not shown (Settings > Display), so they are not searched either. is:hidden finds them."
                >
                  {" "}
                  · {formatCount(shown.skippedHidden)} hidden not searched
                </span>
              )}
              <span className="text-fg-subtle"> · {formatDuration(shown.elapsedMs)}</span>
            </>
          ) : (
            debounced === "" && "Search names, sizes, dates and cleanup rules"
          )}
        </span>
        {(pending || stale) && <LoaderCircle className="size-3.5 shrink-0 animate-spin text-accent" />}
      </div>

      <div className="min-h-0 flex-1 border-t border-line">
        {!debounced ? (
          <Help
            onQuery={(q) => {
              onQuery(q);
              document.getElementById(p.inputId)?.focus();
            }}
          />
        ) : shown && !shown.error && shown.items.length === 0 ? (
          <EmptyState
            icon={SearchX}
            title="No matches"
            hint={p.inFolder ? "Try fewer filters, or search the whole scan." : "Try fewer filters."}
          />
        ) : (
          shown &&
          !shown.error && (
            <Results
              {...p}
              items={shown.items}
              more={shown.total - shown.items.length}
              onMore={
                limit < MAX_LIMIT
                  ? () => {
                      setLimit((l) => Math.min(MAX_LIMIT, l + PAGE * 4));
                    }
                  : undefined
              }
              sel={sel}
            />
          )
        )}
      </div>
    </div>
  );
}

function formatDuration(ms: number) {
  return ms < 1000 ? `${Math.max(1, Math.round(ms))} ms` : `${(ms / 1000).toFixed(1)} s`;
}

/** The example queries and the rest of the syntax, in the empty view and the ? popover. */
function Syntax({ onQuery }: { onQuery: (q: string) => void }) {
  return (
    <>
      <ul className="space-y-1">
        {EXAMPLES.map((ex) => (
          <li key={ex.query} className="flex items-baseline gap-3">
            <button
              className="shrink-0 rounded-md border border-line bg-surface px-2 py-0.5 font-mono text-[12px] text-fg focus-ring hover:border-accent hover:text-accent-text"
              onClick={() => {
                onQuery(ex.query);
              }}
            >
              {ex.query}
            </button>
            <span className="min-w-0">{ex.hint}</span>
          </li>
        ))}
      </ul>
      <p className="mt-3 text-fg-muted">
        Also: <code className="font-mono">ext:iso,img</code> · <code className="font-mono">size:1GB..4GB</code> ·{" "}
        <code className="font-mono">age&lt;30d</code> · <code className="font-mono">modified:2024</code> ·{" "}
        <code className="font-mono">is:empty</code> · <code className="font-mono">is:error</code> ·{" "}
        <code className="font-mono">is:hidden</code> · <code className="font-mono">path:&quot;Program Files&quot;</code>
      </p>
    </>
  );
}

function Help({ onQuery }: { onQuery: (q: string) => void }) {
  return (
    <div className="h-full overflow-auto bg-canvas px-4 py-4 text-[12px] text-fg-muted">
      <p className="mb-3">
        Words match parts of names; combine filters with spaces, and put a <code className="font-mono text-fg">-</code>{" "}
        before one to exclude.
      </p>
      <Syntax onQuery={onQuery} />
      <p className="mt-2 text-fg-muted">
        Sizes in a search are always binary, whatever units sizes are shown in:{" "}
        <code className="font-mono">size&gt;1GB</code> means over 1 GiB (1024³ bytes), and KB and KiB are the same.
        While hidden items are not shown (Settings › Display), they are not searched; add{" "}
        <code className="font-mono">is:hidden</code> to find them.
      </p>
    </div>
  );
}

/** The ? beside the search field: the syntax, also while a search is shown. */
function SyntaxHelp({ onQuery }: { onQuery: (q: string) => void }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const panelId = useId();
  useEffect(() => {
    if (!open) {
      return;
    }
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    window.addEventListener("mousedown", close);
    return () => {
      window.removeEventListener("mousedown", close);
    };
  }, [open]);
  return (
    <div
      ref={ref}
      className="relative shrink-0"
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.preventDefault();
          e.stopPropagation();
          setOpen(false);
          ref.current?.querySelector("button")?.focus();
        }
      }}
    >
      <button
        className="flex size-7 items-center justify-center rounded-md border border-control bg-surface text-fg-muted focus-ring hover:bg-hover hover:text-fg"
        title="Search syntax"
        aria-label="Search syntax"
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        onClick={() => {
          setOpen(!open);
        }}
      >
        <CircleHelp className="size-4" />
      </button>
      {open && (
        <div
          id={panelId}
          role="region"
          aria-label="Search syntax"
          className="absolute top-8 right-0 z-20 w-[min(30rem,calc(100vw-2rem))] rounded-lg border border-line bg-raised p-3 text-[12px] text-fg-muted shadow-xl"
        >
          <Syntax
            onQuery={(q) => {
              setOpen(false);
              onQuery(q);
            }}
          />
        </div>
      )}
    </div>
  );
}

/** A native select for one filter; a term typed by hand shows as itself. */
function FilterSelect({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: Option[];
  value: string;
  onChange: (term: string) => void;
}) {
  const known = options.some((o) => o.term === value);
  const active = value !== "";
  return (
    <select
      aria-label={label}
      title={label}
      value={value}
      onChange={(e) => {
        onChange(e.target.value);
      }}
      className={`h-7 max-w-44 truncate rounded-md border px-1.5 text-[12px] focus-ring ${
        active ? "border-accent/50 bg-select text-accent-text" : "border-control bg-surface text-fg"
      }`}
    >
      {options.map((o) => (
        <option key={o.term} value={o.term}>
          {o.label}
        </option>
      ))}
      {!known && <option value={value}>{value}</option>}
    </select>
  );
}

/** The Kind option a kind: filter picks ("is:files" is "is:file"); the first (any) for none. */
function kindTerm(value: string): string {
  const v = value.replace(/^is:(file|folder)s?$/i, "is:$1").toLowerCase();
  return KIND_OPTIONS.find((o) => o.term === v)?.term ?? KIND_OPTIONS[0]?.term ?? "";
}

interface ResultsProps extends Props {
  items: SearchItem[];
  more: number;
  onMore?: () => void;
}

function Results({
  items,
  more,
  onMore,
  mode,
  rootPath,
  rules,
  sel,
  onOpen,
  onContextMenu,
  onTrash,
  resultsId,
}: ResultsProps) {
  const uid = useId();
  const scrollRef = useRef<HTMLDivElement>(null);
  const footer = more > 0 ? 1 : 0;
  const virtualizer = useVirtualizer({
    count: items.length + footer,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 10,
  });
  const order = useMemo(() => items.map((f) => f.id), [items]);
  const cursorIndex = order.indexOf(sel.cursor);

  const go = (e: React.KeyboardEvent, index: number) => {
    const i = Math.max(0, Math.min(items.length - 1, index));
    const f = items[i];
    if (!f) {
      return;
    }
    if (!arrowTo(e, sel, order, f.id)) {
      onOpen(f.id);
    }
    virtualizer.scrollToIndex(i, { align: "auto" });
  };
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (handleSelectionKey(e, sel, order, cursorIndex >= 0 ? sel.cursor : undefined)) {
      return;
    }
    switch (e.key) {
      case "ArrowDown":
        go(e, cursorIndex + 1);
        break;
      case "ArrowUp":
        go(e, cursorIndex < 0 ? 0 : cursorIndex - 1);
        break;
      case "PageDown":
        go(e, cursorIndex + 10);
        break;
      case "PageUp":
        go(e, cursorIndex - 10);
        break;
      case "Home":
        go(e, 0);
        break;
      case "End":
        go(e, items.length - 1);
        break;
      case "Delete":
      case "Backspace":
        if (e.key === "Backspace" && !e.metaKey) {
          return;
        }
        if (cursorIndex >= 0) {
          onTrash(sel.cursor);
        }
        break;
      default:
        return;
    }
    e.preventDefault();
  };

  const cursor = items[cursorIndex];
  return (
    <div
      id={resultsId}
      ref={scrollRef}
      tabIndex={0}
      role="listbox"
      aria-label="Search results"
      aria-multiselectable="true"
      aria-activedescendant={cursor ? `${uid}search-${cursor.id}` : undefined}
      onKeyDown={onKeyDown}
      className="group h-full overflow-auto outline-none"
    >
      <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((v) => {
          const f = items[v.index];
          if (!f) {
            return (
              <div
                key="more"
                className="absolute left-0 flex w-full items-center justify-center gap-3 text-[12px] text-fg-subtle"
                style={{ top: v.start, height: ROW_HEIGHT }}
              >
                {formatCount(more)} more not shown
                {onMore && (
                  <button
                    className="h-7 rounded-md border border-line-strong bg-surface px-2.5 font-medium text-fg focus-ring hover:bg-hover"
                    onClick={onMore}
                  >
                    Show more
                  </button>
                )}
              </div>
            );
          }
          const selected = sel.ids.has(f.id);
          const isCursor = f.id === sel.cursor;
          const rule = f.tag ? rules[f.tag - 1] : undefined;
          const dir = f.dir.startsWith(rootPath) ? f.dir.slice(rootPath.length).replace(/^[\\/]/, "") : f.dir;
          const Icon = f.isDir ? Folder : File;
          return (
            <div
              key={f.id}
              id={`${uid}search-${f.id}`}
              role="option"
              aria-selected={selected}
              className={`absolute left-0 flex w-full cursor-default items-center gap-3 border-b border-line/60 px-3 ${
                selected ? "bg-select group-focus:bg-select-focus" : "hover:bg-hover"
              } ${isCursor ? "group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]" : ""}`}
              style={{ top: v.start, height: ROW_HEIGHT }}
              onMouseDown={(e) => {
                if (e.button === 2 && selected) {
                  return; // right-click on the selection: the menu acts on all of it
                }
                const mods = modsOf(e);
                if (mods.toggle || mods.range) {
                  e.preventDefault();
                  scrollRef.current?.focus();
                  sel.click(order, f.id, mods);
                } else {
                  onOpen(f.id);
                }
              }}
              onContextMenu={(e) => {
                onContextMenu(e, f.id);
              }}
            >
              {isCursor && selected && (
                <span aria-hidden className="absolute top-2 bottom-2 left-0.5 w-[3px] rounded-full bg-accent" />
              )}
              <Icon
                className={`size-4 shrink-0 ${f.isDir ? "fill-folder/25 text-folder" : "text-fg-subtle"}`}
                strokeWidth={1.75}
              />
              <div className="min-w-0 flex-1">
                <div className="flex min-w-0 items-center gap-1.5">
                  <span className="truncate" title={displayName(f.name)}>
                    <Name text={f.name} />
                  </span>
                  {rule && (
                    <span
                      className={`shrink-0 truncate rounded px-1.5 text-[11px] leading-4 ${SAFETY[rule.safety].chip}`}
                      title={`${rule.description}\n${SAFETY[rule.safety].label}: ${SAFETY[rule.safety].hint}`}
                    >
                      {rule.name}
                    </span>
                  )}
                </div>
                <div className="truncate text-[12px] text-fg-subtle" title={displayName(f.dir)}>
                  <Name text={middleEllipsis(dir || ".", 72)} />
                </div>
              </div>
              <span className="tabular w-20 shrink-0 text-right font-medium">{formatBytes(sizeOf(f, mode))}</span>
              <span className="tabular hidden w-24 shrink-0 text-right text-fg-muted sm:block">
                {formatDate(f.mtime)}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
