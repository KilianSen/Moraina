import { useCallback, useEffect, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Events } from "@wailsio/runtime";
import {
  ChevronRight,
  CopyCheck,
  CopyX,
  File,
  FolderCheck,
  Link2,
  Play,
  RefreshCw,
  Square,
  TriangleAlert,
} from "lucide-react";
import { Disk, type Mode } from "../lib/api";
import type { DupGroup, DupPage, DupProgress } from "../../bindings/diskvis/models";
import { DupesProgress } from "../../bindings/events";
import {
  MIN_SIZE_PRESETS,
  allChosen,
  chooseInGroup,
  dirOf,
  markers,
  othersOfAll,
  othersOutside,
  type Keep,
} from "../lib/duplicates";
import { formatBytes, formatCount, formatDate, formatDuration } from "../lib/format";
import { type Selection, handleSelectionKey, modsOf } from "../lib/selection";
import { EmptyState } from "./EmptyState";
import type { MenuItem } from "./ContextMenu";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { isWindows, trashName } from "../lib/platform";
import { errorText } from "../lib/errors";

/** Paths are compared ignoring case where the file systems do. */
const ignoreCase = isWindows || navigator.userAgent.includes("Mac");

/** Groups fetched per page. */
const PAGE = 100;
/** Groups shown open when a result arrives. */
const OPEN_FIRST = 3;

/** Height of a closed group (and its gap), before it is measured. */
const GROUP_HEIGHT = 48;

/**
 * Searches still running, by generation. The view is unmounted while
 * another tab of the right panel is shown, and the search goes on in the
 * backend: shown again, it picks up the search it started instead of
 * offering to start one, and shows its result once it is done.
 */
const searches = new Map<number, { done: Promise<unknown>; progress: DupProgress | null }>();

const sizeLabel = (n: number) => (n <= 1 ? "Any size" : `${formatBytes(n)} or more`);

interface Props {
  generation: number;
  rootId: number;
  rootPath: string;
  /** The folder the right panel shows, and its name. */
  focusId: number;
  focusName: string;
  mode: Mode;
  /** True while a scan runs: duplicates are looked for in a finished scan. */
  scanning: boolean;
  /** A saved scan made on another computer: its files are not here. */
  remote: boolean;
  /** Changes when items were moved to the trash. */
  tick: number;
  /** The smallest file compared, from the settings. */
  defaultMinSize: number;
  sel: Selection;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number, extra?: MenuItem[]) => void;
  /** Asks for confirmation, then moves the nodes to the trash. */
  onTrash: (ids: number[]) => void;
  onError: (message: string) => void;
}

/**
 * Files with the same contents. The search runs on demand; its result
 * stays in the backend for the scan, so switching tabs keeps it. The
 * helpers only select copies (always keeping one of each group): the
 * selection bar moves them to the trash, after the usual confirmation.
 */
export function Duplicates(props: Props) {
  const { generation, rootId, focusId, mode, tick, sel, onError } = props;
  const [scopeFolder, setScopeFolder] = useState(false);
  const [minSize, setMinSize] = useState<number | null>(null);
  const [running, setRunning] = useState(() => searches.has(generation));
  const [progress, setProgress] = useState<DupProgress | null>(() => searches.get(generation)?.progress ?? null);
  const [page, setPage] = useState<DupPage | null>(null);
  const [groups, setGroups] = useState<DupGroup[]>([]);
  const [open, setOpen] = useState<Set<number>>(() => new Set());
  const [loaded, setLoaded] = useState(false);
  const shown = useRef(PAGE);
  const firstLoad = useRef(true);
  // False once unmounted: the parent remounts this for every scan (key).
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const effectiveMin = minSize ?? props.defaultMinSize;
  const scopeId = scopeFolder && focusId !== rootId ? focusId : rootId;

  // Counts group fetches: only the newest one is shown.
  const fetchSeq = useRef(0);

  /** Fetches the first `count` groups of the stored result; null if there is none. */
  const fetchGroups = useCallback(
    async (count: number, openFirst: boolean) => {
      const my = ++fetchSeq.current;
      let first: DupPage | null = null;
      const all: DupGroup[] = [];
      try {
        while (all.length < count) {
          const p = await Disk.DuplicateGroups(generation, all.length, Math.min(1000, count - all.length), mode);
          first ??= p;
          all.push(...(p.groups ?? []));
          if (all.length >= p.total || (p.groups ?? []).length === 0) {
            break;
          }
        }
      } catch {
        first = null; // nothing searched in this scan yet
      }
      if (!alive.current || my !== fetchSeq.current) {
        return null; // closed, or a newer fetch (another mode, a trash) answers
      }
      setPage(first);
      setGroups(all);
      setLoaded(true);
      if (openFirst) {
        setOpen(new Set(all.slice(0, OPEN_FIRST).map((x) => x.key)));
      }
      return first ? all : null;
    },
    [generation, mode],
  );

  // The stored result, if any (searched before the tab was left), and again
  // after a move to the trash (copies that went leave their groups) or a
  // change of size mode.
  useEffect(() => {
    const first = firstLoad.current;
    firstLoad.current = false;
    void fetchGroups(shown.current, first);
  }, [tick, fetchGroups]);

  useEffect(() => {
    return Events.On(DupesProgress, (ev) => {
      const p = ev.data;
      if (p.generation !== generation) {
        return;
      }
      const s = searches.get(generation);
      if (s) {
        s.progress = p;
      }
      setProgress(p);
      setRunning(!p.done);
    });
  }, [generation]);

  /** Shows the result of the search once it is done (also if it was started before a remount). */
  const follow = useCallback(
    (done: Promise<unknown>) => {
      done
        .then(() => {
          if (!alive.current) {
            return null;
          }
          shown.current = PAGE;
          return fetchGroups(PAGE, true);
        })
        .catch((e: unknown) => {
          if (alive.current) {
            onError(errorText(e));
          }
        })
        .finally(() => {
          if (searches.get(generation)?.done === done) {
            searches.delete(generation);
          }
          if (alive.current) {
            setRunning(false);
          }
        });
    },
    [generation, fetchGroups, onError],
  );

  // A search started before the view was last shown: wait for it again.
  const resumed = useRef(false);
  useEffect(() => {
    const s = searches.get(generation);
    if (s && !resumed.current) {
      resumed.current = true;
      follow(s.done);
    }
  }, [generation, follow]);

  const start = () => {
    setRunning(true);
    setProgress(null);
    const done = Disk.FindDuplicates(generation, scopeId, { minSize: effectiveMin });
    searches.set(generation, { done, progress: null });
    resumed.current = true;
    follow(done);
  };
  const stop = () => {
    void Disk.CancelDuplicates(generation);
  };

  /** Selects exactly these copies (all groups' helpers). */
  const choose = (ids: number[]) => {
    if (ids.length > 0) {
      sel.selectAll(ids);
    }
  };
  /**
   * Runs a helper over every group. Those not shown yet are fetched for it,
   * but not shown: a result can have many thousands of groups.
   */
  const chooseAll = (pick: (gs: DupGroup[]) => number[]) => {
    const total = page?.total ?? 0;
    const ready = groups.length >= total ? Promise.resolve(groups) : allGroups(generation, mode);
    ready.then(
      (all) => {
        if (alive.current) {
          choose(pick(all));
        }
      },
      (e: unknown) => {
        if (alive.current) {
          onError(errorText(e));
        }
      },
    );
  };

  const toggle = (key: number) => {
    setOpen((prev) => {
      const next = new Set(prev);
      if (!next.delete(key)) {
        next.add(key);
      }
      return next;
    });
  };

  const blocked = props.remote
    ? "This saved scan was made on another computer: its files are not here."
    : props.scanning
      ? "Wait for the scan to finish."
      : undefined;
  const summary = page?.summary;
  const everyCopy = groups.filter((g) => allChosen(g, sel.ids)).length;

  return (
    <div className="flex h-full flex-col bg-canvas">
      <div className="shrink-0 space-y-2.5 border-b border-line bg-surface px-4 py-3">
        <div className="flex flex-wrap items-center gap-2">
          {running ? (
            <button
              className="inline-flex h-7 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-3 font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed"
              onClick={stop}
            >
              <Square className="size-3.5" /> Stop
            </button>
          ) : (
            <button
              className="inline-flex h-7 items-center gap-1.5 rounded-md bg-accent px-3 font-medium text-on-accent focus-ring hover:bg-accent-hover disabled:opacity-45"
              disabled={!!blocked}
              title={blocked}
              onClick={start}
            >
              {page ? <RefreshCw className="size-3.5" /> : <Play className="size-3.5" />}
              {page ? "Search again" : "Find duplicates"}
            </button>
          )}
          <label className="flex items-center gap-1.5 text-fg-muted">
            <span>In</span>
            <select
              aria-label="Where to look"
              className="h-7 max-w-48 rounded-md border border-line-strong bg-surface px-1.5 text-fg focus-ring disabled:opacity-50"
              value={scopeFolder && focusId !== rootId ? "folder" : "scan"}
              disabled={running}
              onChange={(e) => {
                setScopeFolder(e.target.value === "folder");
              }}
            >
              <option value="scan">the whole scan</option>
              {focusId !== rootId && <option value="folder">{props.focusName || "this folder"}</option>}
            </select>
          </label>
          <label className="flex items-center gap-1.5 text-fg-muted">
            <span>Files</span>
            <select
              aria-label="Smallest file compared"
              className="h-7 rounded-md border border-line-strong bg-surface px-1.5 text-fg focus-ring disabled:opacity-50"
              value={effectiveMin}
              disabled={running}
              onChange={(e) => {
                setMinSize(Number(e.target.value));
              }}
            >
              {[...new Set([...MIN_SIZE_PRESETS, props.defaultMinSize])]
                .sort((a, b) => a - b)
                .map((n) => (
                  <option key={n} value={n}>
                    {sizeLabel(n)}
                  </option>
                ))}
            </select>
          </label>
        </div>
        {running && <ProgressLine progress={progress} />}
      </div>

      {!loaded ? null : !page && !running ? (
        <EmptyState
          icon={CopyCheck}
          title="Find files with the same contents"
          hint="Files of the same size are compared by a hash of their contents; only those still alike are read in full. Cloud-only files are never read, and hard links to one file don't count as copies."
        />
      ) : (
        page && (
          <GroupList
            header={
              <>
                <div className="px-4 pt-3.5 pb-2">
                  {page.total === 0 ? (
                    <div className="text-[15px] font-medium text-fg-muted">
                      {summary?.cancelled ? "No duplicates found before stopping" : "No duplicates found"}
                    </div>
                  ) : (
                    <div className="tabular text-[15px] text-fg">
                      <span className="font-semibold">{formatBytes(page.wasted)}</span>
                      <span className="text-fg-muted">
                        {" "}
                        in extra copies · {formatCount(page.total)} {page.total === 1 ? "group" : "groups"},{" "}
                        {formatCount(page.files)} files
                      </span>
                    </div>
                  )}
                  {summary && (
                    <SummaryLine
                      summary={summary}
                      scope={
                        summary.rootId === rootId
                          ? "the whole scan"
                          : summary.rootId === focusId
                            ? `“${props.focusName}”`
                            : "a folder"
                      }
                    />
                  )}
                </div>
                {page.total > 0 && (
                  <div className="flex flex-wrap items-center gap-1.5 px-4 pb-3">
                    <span className="mr-1 text-[12px] text-fg-subtle">Select all copies but</span>
                    <HelperButton
                      onClick={() => {
                        chooseAll((gs) => othersOfAll(gs, "newest"));
                      }}
                    >
                      the newest
                    </HelperButton>
                    <HelperButton
                      onClick={() => {
                        chooseAll((gs) => othersOfAll(gs, "oldest"));
                      }}
                    >
                      the oldest
                    </HelperButton>
                    <span className="basis-full text-[12px] text-fg-subtle">
                      Or right-click a copy to keep the copies in its folder.
                    </span>
                  </div>
                )}
                {everyCopy > 0 && (
                  <div
                    role="alert"
                    className="mx-3 mb-2 flex gap-2 rounded-md border border-danger/40 bg-danger/8 px-3 py-2 text-[12px] text-danger-text"
                  >
                    <TriangleAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
                    <span>
                      Every copy of {everyCopy === 1 ? "a file" : `${formatCount(everyCopy)} files`} is selected. Moving
                      them would leave no copy; those are refused. Deselect at least one copy of each.
                    </span>
                  </div>
                )}
              </>
            }
            groups={groups}
            total={page.total}
            open={open}
            onToggle={toggle}
            onMore={() => {
              shown.current = groups.length + PAGE;
              void fetchGroups(shown.current, false);
            }}
            groupProps={props}
            chooseAll={chooseAll}
          />
        )
      )}
    </div>
  );
}

/** Pages through all the groups of the stored result, without showing them. */
async function allGroups(generation: number, mode: Mode): Promise<DupGroup[]> {
  const all: DupGroup[] = [];
  for (;;) {
    const p = await Disk.DuplicateGroups(generation, all.length, 1000, mode);
    const got = p.groups ?? [];
    all.push(...got);
    if (all.length >= p.total || got.length === 0) {
      return all;
    }
  }
}

/**
 * The summary and the groups, virtualized: only the groups in view are
 * drawn, however many were fetched. The summary scrolls with them, as the
 * first item.
 */
function GroupList({
  header,
  groups,
  total,
  open,
  onToggle,
  onMore,
  groupProps,
  chooseAll,
}: {
  header: React.ReactNode;
  groups: DupGroup[];
  total: number;
  open: ReadonlySet<number>;
  onToggle: (key: number) => void;
  onMore: () => void;
  groupProps: Props;
  chooseAll: (pick: (gs: DupGroup[]) => number[]) => void;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const more = groups.length < total ? 1 : 0;
  const virtualizer = useVirtualizer({
    count: 1 + groups.length + more,
    getScrollElement: () => scrollRef.current,
    estimateSize: (i) => (i === 0 ? 120 : GROUP_HEIGHT),
    getItemKey: (i) => (i === 0 ? "header" : (groups[i - 1]?.key ?? "more")),
    overscan: 6,
  });
  return (
    <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto">
      <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((v) => {
          const g = v.index > 0 ? groups[v.index - 1] : undefined;
          return (
            <div
              key={v.key}
              data-index={v.index}
              ref={virtualizer.measureElement}
              className={`absolute inset-x-0 top-0 ${v.index === 0 ? "" : "px-3 pb-2"}`}
              style={{ transform: `translateY(${v.start}px)` }}
            >
              {v.index === 0 ? (
                header
              ) : g ? (
                <Group
                  group={g}
                  open={open.has(g.key)}
                  onToggle={() => {
                    onToggle(g.key);
                  }}
                  chooseAll={chooseAll}
                  {...groupProps}
                />
              ) : (
                <button
                  className="mx-auto flex h-8 items-center rounded-md px-3 text-[12px] font-medium text-accent-text focus-ring hover:bg-hover"
                  onClick={onMore}
                >
                  Show {formatCount(Math.min(PAGE, total - groups.length))} more of {formatCount(total - groups.length)}
                </button>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

function HelperButton({ children, onClick }: { children: React.ReactNode; onClick: () => void }) {
  return (
    <button
      className="inline-flex h-6 items-center rounded-md border border-line-strong bg-surface px-2 text-[12px] font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed"
      onClick={onClick}
    >
      {children}
    </button>
  );
}

function ProgressLine({ progress: p }: { progress: DupProgress | null }) {
  const frac = p && p.filesQueued > 0 ? p.filesHashed / p.filesQueued : 0;
  return (
    <div aria-live="polite">
      <div
        className="h-1 overflow-hidden rounded-full bg-track"
        role="progressbar"
        aria-label="Comparing files"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(frac * 100)}
      >
        {p ? (
          <div className="h-full rounded-full bg-accent transition-[width]" style={{ width: `${frac * 100}%` }} />
        ) : (
          <div className="h-full w-1/3 animate-indeterminate rounded-full bg-accent" />
        )}
      </div>
      <div className="tabular mt-1.5 text-[12px] text-fg-muted">
        {p
          ? `${formatCount(p.filesHashed)} of ${formatCount(p.filesQueued)} reads · ${formatBytes(p.bytesRead)} read · ${formatCount(p.groups)} ${p.groups === 1 ? "group" : "groups"} found (${formatBytes(p.wasted)})`
          : "Collecting files of equal size…"}
      </div>
    </div>
  );
}

function SummaryLine({ summary: s, scope }: { summary: DupPage["summary"]; scope: string }) {
  const skipped = [
    s.changed > 0 && `${formatCount(s.changed)} changed since the scan`,
    s.unreadable > 0 && `${formatCount(s.unreadable)} unreadable`,
    s.offline > 0 && `${formatCount(s.offline)} cloud-only`,
  ].filter(Boolean);
  return (
    <div className="mt-0.5 space-y-0.5 text-[12px] text-fg-subtle">
      <div>
        {s.cancelled && <span className="font-medium text-warn-text">Stopped early: groups found so far. </span>}
        {formatCount(s.candidates)} files ({sizeLabel(s.minSize)}) compared in {scope} in {formatDuration(s.elapsedMs)}{" "}
        ({formatBytes(s.bytesRead)} read)
        {s.links > 0 && ` · ${formatCount(s.links)} hard links counted as one file`}.
      </div>
      {skipped.length > 0 && <div>Skipped: {skipped.join(", ")}. Rescan to include them.</div>}
      <div>Copies go to the {trashName} only after you confirm.</div>
    </div>
  );
}

interface GroupProps extends Props {
  group: DupGroup;
  open: boolean;
  onToggle: () => void;
  /** Selects what pick returns from all the groups ("keep the copies in this folder"). */
  chooseAll: (pick: (groups: DupGroup[]) => number[]) => void;
}

/** The previous or next copy row, if there is one. */
function sibling(el: HTMLElement, forward: boolean): HTMLElement | null {
  const next = forward ? el.nextElementSibling : el.previousElementSibling;
  return next instanceof HTMLElement && next.dataset.item !== undefined ? next : null;
}

function Group({ group: g, open, onToggle, chooseAll, rootPath, sel, onSelect, onContextMenu, onTrash }: GroupProps) {
  const files = g.files ?? [];
  const order = files.map((f) => f.id);
  const mark = markers(files);
  const every = allChosen(g, sel.ids);
  const chosen = files.filter((f) => sel.ids.has(f.id)).length;
  const name = files[0]?.path.split(/[\\/]/).pop() ?? "";
  const quietFocus = useRef(false);
  const focusQuietly = (el: HTMLElement) => {
    quietFocus.current = true;
    el.focus();
    quietFocus.current = false;
  };
  const keepIn = (keep: Keep) => {
    sel.selectAll(chooseInGroup(sel.ids, files, keep));
  };

  return (
    <div className={`rounded-lg border bg-raised ${every ? "border-danger/50" : "border-line"}`}>
      <button
        className="flex h-10 w-full items-center gap-2 rounded-lg px-3 text-left focus-ring hover:bg-hover"
        aria-expanded={open}
        onClick={onToggle}
      >
        <ChevronRight
          className={`size-4 shrink-0 text-fg-subtle transition-transform duration-100 ${open ? "rotate-90" : ""}`}
        />
        <span className="min-w-0 truncate font-semibold" title={displayName(name)}>
          <Name text={name} />
        </span>
        <span className="tabular shrink-0 text-[12px] text-fg-subtle">
          {formatCount(g.count)} × {formatBytes(g.size)}
        </span>
        {every ? (
          <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-danger/10 px-2 text-[11px] leading-[18px] font-medium text-danger-text">
            <CopyX className="size-3" /> every copy selected
          </span>
        ) : (
          chosen > 0 && (
            <span className="shrink-0 rounded-full bg-select px-2 text-[11px] leading-[18px] font-medium text-accent-text">
              {chosen} selected
            </span>
          )
        )}
        <span className="tabular ml-auto shrink-0 text-right font-semibold" title="Freed by keeping one copy">
          {formatBytes(g.wasted)}
        </span>
      </button>
      {open && (
        <>
          <div className="flex items-center gap-1.5 px-3 pb-2 pl-9 text-[12px] text-fg-subtle">
            <span>Select all but</span>
            <HelperButton
              onClick={() => {
                keepIn("newest");
              }}
            >
              the newest
            </HelperButton>
            <HelperButton
              onClick={() => {
                keepIn("oldest");
              }}
            >
              the oldest
            </HelperButton>
          </div>
          <div role="listbox" aria-multiselectable="true" aria-label={name} className="border-t border-line py-1">
            {files.map((f) => {
              const selected = sel.ids.has(f.id);
              const dir = dirOf(f.path);
              const rel = dir.startsWith(rootPath) ? dir.slice(rootPath.length).replace(/^[\\/]/, "") : dir;
              const keepHere: MenuItem = {
                label: "Keep the copies in this folder",
                hint: "Selects, in every group with a copy here, the copies elsewhere",
                icon: FolderCheck,
                separatorBefore: true,
                onSelect: () => {
                  chooseAll((gs) => othersOutside(gs, dir, ignoreCase));
                },
              };
              return (
                <div
                  key={f.id}
                  data-id={f.id}
                  data-item=""
                  tabIndex={0}
                  role="option"
                  aria-selected={selected}
                  className={`group flex h-11 cursor-default items-center gap-2 pr-3 pl-9 outline-none focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)] ${
                    selected ? (every ? "bg-danger/10" : "bg-select") : "hover:bg-hover"
                  }`}
                  onFocus={() => {
                    if (!quietFocus.current && !(sel.multi && selected)) {
                      onSelect(f.id);
                    }
                  }}
                  onMouseDown={(e) => {
                    if (e.button === 2 && selected) {
                      e.preventDefault(); // right-click on the selection: the menu acts on all of it
                      return;
                    }
                    const mods = modsOf(e);
                    if (mods.toggle || mods.range) {
                      e.preventDefault();
                      focusQuietly(e.currentTarget);
                      sel.click(order, f.id, mods);
                    } else if (sel.multi && selected) {
                      onSelect(f.id);
                    }
                  }}
                  onContextMenu={(e) => {
                    onContextMenu(e, f.id, [keepHere]);
                  }}
                  onKeyDown={(e) => {
                    if (handleSelectionKey(e, sel, order, f.id)) {
                      return;
                    }
                    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                      e.preventDefault();
                      const next = sibling(e.currentTarget, e.key === "ArrowDown");
                      if (!next) {
                        return;
                      }
                      const id = Number(next.dataset.id);
                      const mods = modsOf(e);
                      if (mods.range) {
                        focusQuietly(next);
                        sel.extend(order, id);
                      } else if (mods.toggle) {
                        focusQuietly(next);
                        sel.moveCursor(id);
                      } else {
                        next.focus();
                      }
                    } else if (e.key === "Delete" || (e.key === "Backspace" && e.metaKey)) {
                      e.preventDefault();
                      onTrash(sel.multi && selected ? sel.list() : [f.id]);
                    }
                  }}
                >
                  <File className="size-4 shrink-0 text-fg-subtle" strokeWidth={1.75} />
                  <div className="min-w-0 flex-1" title={displayName(f.path)}>
                    <div className="truncate">
                      <Name text={f.path.slice(dir.length).replace(/^[\\/]/, "")} />
                    </div>
                    <div className="truncate text-[12px] text-fg-subtle">
                      <Name text={rel || dir} />
                    </div>
                  </div>
                  {f.links ? (
                    <span
                      className="inline-flex shrink-0 items-center gap-0.5 text-[11px] text-fg-subtle"
                      title={`${f.links} more ${f.links === 1 ? "name" : "names"} (hard links) of this same file in the scan: moving this one frees no space while they remain`}
                    >
                      <Link2 className="size-3" /> +{f.links}
                    </span>
                  ) : null}
                  {mark.newest === f.id && <Chip>newest</Chip>}
                  {mark.oldest === f.id && <Chip>oldest</Chip>}
                  <span className="tabular w-24 shrink-0 text-right text-[12px] text-fg-muted">
                    {formatDate(f.mtime)}
                  </span>
                </div>
              );
            })}
          </div>
        </>
      )}
    </div>
  );
}

function Chip({ children }: { children: React.ReactNode }) {
  return (
    <span className="shrink-0 rounded-full border border-line-strong px-1.5 text-[11px] leading-4 text-fg-muted">
      {children}
    </span>
  );
}
