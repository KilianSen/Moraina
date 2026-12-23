import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { ArrowUp, ChartPie, Files, LayoutGrid, Sparkles } from "lucide-react";
import {
  Disk,
  Elevation,
  type Item,
  type Mode,
  type Progress,
  type Rule,
  type ScanInfo,
  ScanProgress,
  type StartupInfo,
  type Volume,
  sizeOf,
} from "./lib/api";
import { formatBytes, formatCount } from "./lib/format";
import { useLive, useStored, useWindowWidth } from "./lib/hooks";
import { useFileActions } from "./lib/fileActions";
import { ProgressLine, StatusBar, Toolbar, Welcome } from "./components/Chrome";
import { Breadcrumbs } from "./components/Breadcrumbs";
import { TreeView } from "./components/TreeView";
import { Treemap } from "./components/Treemap";
import { TopFiles } from "./components/TopFiles";
import { FileTypes } from "./components/FileTypes";
import { Cleanup } from "./components/Cleanup";
import { ElevationBanner } from "./components/ElevationBanner";
import { SettingsSheet } from "./components/Settings";
import { Density, ElevationOffer, SizeMode, modeOf, useSettingsState } from "./lib/settings";

type Tab = "map" | "files" | "types" | "cleanup";

const TABS: { id: Tab; label: string; icon: typeof LayoutGrid }[] = [
  { id: "map", label: "Treemap", icon: LayoutGrid },
  { id: "files", label: "Largest files", icon: Files },
  { id: "types", label: "File types", icon: ChartPie },
  { id: "cleanup", label: "Cleanup", icon: Sparkles },
];
const TAB_IDS = TABS.map((t) => t.id);

/** The split between the tree and the right-hand panel. */
const MIN_LEFT = 420;
const MIN_RIGHT = 360;
const clampLeft = (w: number, windowWidth: number) => Math.max(MIN_LEFT, Math.min(windowWidth - MIN_RIGHT, w));

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/** A newer progress snapshot replaces an older one, but never undoes "done". */
function newerProgress(prev: Progress | null, p: Progress): Progress | null {
  return prev?.generation === p.generation && prev.done && !p.done ? prev : p;
}

/**
 * What to select after `top` (and the other `gone` nodes) went to the trash:
 * the next sibling row, else the previous one, else the parent. Selecting the
 * parent would make a second Delete target the whole folder.
 */
function selectionAfterTrash(rows: Item[], top: Item, gone: Set<number>): number {
  const index = rows.findIndex((r) => r.id === top.id && !r.more);
  if (index < 0) {
    return top.parent;
  }
  const isSibling = (r: Item) => r.parent === top.parent && r.depth === top.depth && !r.more && !gone.has(r.id);
  for (let i = index + 1; i < rows.length; i++) {
    const r = rows[i];
    if (!r || r.depth < top.depth) {
      break;
    }
    if (isSibling(r)) {
      return r.id;
    }
  }
  for (let i = index - 1; i >= 0; i--) {
    const r = rows[i];
    if (!r || r.depth < top.depth) {
      break;
    }
    if (isSibling(r)) {
      return r.id;
    }
  }
  return top.parent;
}

export default function App() {
  const [volumes, setVolumes] = useState<Volume[]>([]);
  const [scan, setScan] = useState<ScanInfo | null>(null);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [starting, setStarting] = useState(false);
  const [tick, setTick] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [tab, setTab] = useStored<Tab>("diskvis.tab", "map", TAB_IDS);
  // The settings (Settings.tsx); the size mode is one of them, so the
  // toolbar switch is remembered there.
  const prefs = useSettingsState();
  const settings = prefs.settings;
  const [settingsOpen, setSettingsOpen] = useState(false);
  const mode = modeOf(settings);
  const { update: updateSettings } = prefs;
  const setMode = useCallback(
    (m: Mode) => {
      void updateSettings((s) => ({
        ...s,
        display: { ...s.display, sizeMode: m === "alloc" ? SizeMode.SizeOnDisk : SizeMode.SizeLogical },
      }));
    },
    [updateSettings],
  );
  const dense = settings?.display.density === Density.DensityCompact;

  const [expanded, setExpanded] = useState<Set<number>>(() => new Set());
  // selectedId: highlighted in the tree and treemap. focusId: the directory
  // the right-hand panel shows.
  const [selectedId, setSelectedId] = useState(0);
  const [focusId, setFocusId] = useState(0);
  const [scrollRequest, setScrollRequest] = useState(0);
  const windowWidth = useWindowWidth();
  const [leftFraction, setLeftFraction] = useState(0.5);
  // Stored as a fraction and clamped on every render, so shrinking the
  // window never pushes the splitter or the right panel off-screen.
  const leftWidth = clampLeft(Math.round(leftFraction * windowWidth), windowWidth);

  // The generation of the scan the UI shows. Progress events and late
  // responses from other scans are ignored.
  const generation = useRef(0);
  // Counts StartScan calls: only the newest one may take over the UI.
  const startSeq = useRef(0);
  // The newest progress of a scan whose StartScan has not resolved yet: for
  // a small folder the final "done" event can arrive before that.
  const early = useRef<Progress | null>(null);
  const scanning = !!scan && !progress?.done;

  const refreshVolumes = useCallback(() => {
    Disk.Volumes()
      .then((v) => {
        setVolumes(v ?? []);
      })
      .catch(console.error);
  }, []);
  useEffect(refreshVolumes, [refreshVolumes]);

  // The cleanup rules the shown scan was tagged with (each scan takes them
  // from the settings when it starts); tree rows refer to them by tag.
  const [rules, setRules] = useState<Rule[]>([]);
  const rulesGen = scan?.generation ?? 0;
  useEffect(() => {
    Disk.Rules()
      .then((r) => {
        setRules(r ?? []);
      })
      .catch(console.error);
  }, [rulesGen]);

  useEffect(
    () =>
      Events.On(ScanProgress, (ev) => {
        const p = ev.data;
        if (p.generation > generation.current) {
          if (!early.current || p.generation >= early.current.generation) {
            early.current = newerProgress(early.current, p);
          }
          return;
        }
        if (p.generation !== generation.current) {
          return;
        }
        setProgress((prev) => newerProgress(prev, p));
        setTick((t) => t + 1);
      }),
    [],
  );

  const startScan = useCallback((path: string) => {
    setError(null);
    setStarting(true);
    const my = ++startSeq.current;
    Disk.StartScan(path)
      .then((info) => {
        // A scan started after this one owns the UI (clicking C:, then D:).
        if (my !== startSeq.current || info.generation < generation.current) {
          return;
        }
        generation.current = info.generation;
        const buffered = early.current?.generation === info.generation ? early.current : null;
        if (early.current && early.current.generation <= info.generation) {
          early.current = null;
        }
        setStarting(false);
        setScan(info);
        setProgress(buffered);
        setExpanded(new Set([info.rootId]));
        setSelectedId(info.rootId);
        setFocusId(info.rootId);
        // In case no event arrives any more (the scan finished in between).
        Disk.Progress()
          .then((p) => {
            if (p.generation === generation.current) {
              setProgress((prev) => newerProgress(prev, p));
            }
          })
          .catch(() => {
            // No scan: nothing to show.
          });
      })
      .catch((e: unknown) => {
        if (my !== startSeq.current) {
          return;
        }
        setStarting(false);
        setError(errorText(e));
      });
  }, []);

  // How the app was started: a folder to scan at once (--scan), and whether
  // it runs as administrator. Until known, neither the welcome screen nor a
  // scan is shown.
  const [startup, setStartup] = useState<StartupInfo | null>(null);
  useEffect(() => {
    let live = true;
    Disk.Startup()
      .then((info) => {
        if (live) {
          setStartup(info);
          if (info.scanPath) {
            startScan(info.scanPath);
          }
        }
      })
      .catch((e: unknown) => {
        console.error(e);
        setStartup({
          scanPath: "",
          elevated: false,
          elevation: Elevation.KindNone,
          adminUser: false,
          platform: "",
        });
      });
    return () => {
      live = false;
    };
  }, [startScan]);

  const pickFolder = useCallback(() => {
    Disk.PickFolder()
      .then((path) => {
        if (path) {
          startScan(path);
        }
      })
      .catch((e: unknown) => {
        setError(errorText(e));
      });
  }, [startScan]);

  const gen = scan?.generation ?? 0;
  // Whether hidden items are listed changes what the backend returns.
  const showHidden = prefs.stored?.display.showHidden ?? true;
  // Each view passes `gen` as its reset key: node ids are reused by the next
  // scan, so the old scan's data is cleared as soon as a new one starts.
  const rows = useLive(
    () => (scan ? Disk.Rows([...expanded], mode).then((r) => r ?? []) : null),
    [gen, expanded, mode, showHidden],
    tick,
    400,
    gen,
  );
  const focus = useLive(() => (scan ? Disk.Node(focusId) : null), [gen, focusId], tick, 500, gen);
  const crumbs = useLive(
    () => (scan ? Disk.Breadcrumbs(focusId).then((c) => c ?? []) : null),
    [gen, focusId],
    0,
    0,
    gen,
  );
  const treemapData = useLive(
    () => (scan && tab === "map" ? Disk.Treemap(focusId, mode).then((t) => t ?? undefined) : null),
    [gen, focusId, mode, tab, showHidden],
    tick,
    1500,
    gen,
  );
  const topFiles = useLive(
    () => (scan && tab === "files" ? Disk.TopFiles(focusId, 1000, mode).then((f) => f ?? []) : null),
    [gen, focusId, mode, tab, showHidden],
    tick,
    2000,
    gen,
  );
  const fileTypes = useLive(
    () => (scan && tab === "types" ? Disk.Extensions(focusId, mode).then((e) => e ?? []) : null),
    [gen, focusId, mode, tab],
    tick,
    2000,
    gen,
  );
  // Ignored matches and the staleness threshold change what the backend
  // returns: fetch again when they change.
  const confirmed = prefs.stored;
  const cleanupKey = confirmed
    ? `${confirmed.cleanup.staleMonths}|${(confirmed.cleanup.ignored ?? []).join("\n")}`
    : "";
  const cleanup = useLive(
    () => (scan && tab === "cleanup" ? Disk.Cleanup(focusId, mode).then((g) => g ?? []) : null),
    [gen, focusId, mode, tab, cleanupKey],
    tick,
    2000,
    gen,
  );

  const selectRow = useCallback((item: Item) => {
    setSelectedId(item.id);
    setFocusId(item.isDir ? item.id : item.parent);
  }, []);

  const toggle = useCallback(
    (item: Item) => {
      const collapsing = expanded.has(item.id);
      if (collapsing && rows) {
        // Collapsing an ancestor of the selection would hide it (and leave
        // the keyboard with nothing selected): select the folder instead.
        const index = rows.findIndex((r) => r.id === item.id && !r.more);
        for (let i = index + 1; index >= 0 && i < rows.length; i++) {
          const r = rows[i];
          if (!r || r.depth <= item.depth) {
            break;
          }
          if (r.id === selectedId && !r.more) {
            selectRow(item);
            break;
          }
        }
      }
      setExpanded((prev) => {
        const next = new Set(prev);
        if (collapsing) {
          next.delete(item.id);
        } else {
          next.add(item.id);
        }
        return next;
      });
    },
    [expanded, rows, selectedId, selectRow],
  );

  /** Selects a node anywhere in the tree, expanding and scrolling to it. */
  const reveal = useCallback((id: number) => {
    setSelectedId(id);
    const g = generation.current;
    Disk.Ancestors(id)
      .then((list) => {
        // The answer is about the scan that was current when asked.
        if (g !== generation.current) {
          return;
        }
        const ancestors = list ?? [];
        setExpanded((prev) => (ancestors.every((a) => prev.has(a)) ? prev : new Set([...prev, ...ancestors])));
        setScrollRequest((n) => n + 1);
      })
      .catch((e: unknown) => {
        console.error(e);
      });
  }, []);

  const openDir = useCallback(
    (id: number) => {
      setFocusId(id);
      reveal(id);
    },
    [reveal],
  );

  // After items were moved to the trash: leave the focused folder if it
  // went too, select the next item, then refresh the views.
  const onTrashed = useCallback(
    (items: Item[]) => {
      const gone = new Set(items.map((i) => i.id));
      const top = items.find((i) => !gone.has(i.parent)) ?? items[0];
      if (!top) {
        return;
      }
      setError(null);
      if (crumbs) {
        // crumbs run from the root to the focused folder.
        const hit = crumbs.findIndex((c) => gone.has(c.id));
        const above = hit > 0 ? crumbs[hit - 1] : undefined;
        if (above) {
          setFocusId(above.id);
        }
      } else {
        Disk.Node(focusId).catch(() => {
          setFocusId(top.parent);
        });
      }
      setSelectedId(selectionAfterTrash(rows ?? [], top, gone));
      setTick((t) => t + 1);
    },
    [crumbs, rows, focusId],
  );
  const fileActions = useFileActions({
    confirmSingleFile: settings?.fileActions.confirmSingleFile ?? true,
    generation: gen,
    rootId: scan?.rootId ?? 0,
    scanning,
    mode,
    onTrashed,
    onError: setError,
  });
  /** Moves nodes to the trash after asking for confirmation. */
  const trash = fileActions.trash;
  /**
   * Empties folders that must themselves stay (temp folders, the Recycle
   * Bin): their children go through the same confirmation as any trash.
   */
  const emptyContents = useCallback(
    (ids: number[]) => {
      Disk.Contents(gen, ids).then(
        (kids) => {
          if (!kids || kids.length === 0) {
            setError("Nothing to move: already empty.");
            return;
          }
          trash(kids);
        },
        (e: unknown) => {
          setError(errorText(e));
        },
      );
    },
    [gen, trash],
  );

  const startResize = (e: React.MouseEvent) => {
    e.preventDefault();
    const startX = e.clientX;
    const startWidth = leftWidth;
    const onMove = (ev: MouseEvent) => {
      const width = window.innerWidth;
      setLeftFraction(clampLeft(startWidth + ev.clientX - startX, width) / width);
    };
    const onUp = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      document.body.style.cursor = "";
    };
    document.body.style.cursor = "col-resize";
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  const resizeByKey = (e: React.KeyboardEvent) => {
    const step = e.key === "ArrowLeft" ? -24 : e.key === "ArrowRight" ? 24 : 0;
    if (step) {
      e.preventDefault();
      setLeftFraction(clampLeft(leftWidth + step, windowWidth) / windowWidth);
    }
  };

  const onTabKey = (e: React.KeyboardEvent) => {
    const i = TAB_IDS.indexOf(tab);
    const next =
      e.key === "ArrowRight"
        ? TAB_IDS[(i + 1) % TAB_IDS.length]
        : e.key === "ArrowLeft"
          ? TAB_IDS[(i - 1 + TAB_IDS.length) % TAB_IDS.length]
          : undefined;
    if (next) {
      e.preventDefault();
      setTab(next);
      document.getElementById(`tab-${next}`)?.focus();
    }
  };

  const parentCrumb = crumbs && crumbs.length > 1 ? crumbs[crumbs.length - 2] : null;

  const ignoreMatch = useCallback(
    (path: string) => {
      void updateSettings((s) => ({
        ...s,
        cleanup: { ...s.cleanup, ignored: [...(s.cleanup.ignored ?? []), path] },
      }));
    },
    [updateSettings],
  );

  // Ctrl+, (Cmd+, on macOS) opens the settings, as in most desktop apps.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "," && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey) {
        e.preventDefault();
        setSettingsOpen(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
    };
  }, []);

  return (
    <div className="flex h-full flex-col">
      <Toolbar
        volumes={volumes}
        rootPath={scan?.rootPath ?? null}
        scanning={scanning}
        mode={mode}
        onMode={setMode}
        onRefreshVolumes={refreshVolumes}
        onScan={startScan}
        onPickFolder={pickFolder}
        onStop={() => {
          void Disk.CancelScan();
        }}
        onSettings={() => {
          setSettingsOpen(true);
        }}
      />
      <ProgressLine active={scanning || starting} />
      <ElevationBanner
        key={scan?.generation ?? 0}
        startup={startup}
        progress={scan ? progress : null}
        rootPath={scan?.rootPath ?? null}
        offer={settings?.elevation.offer !== ElevationOffer.ElevationNever}
        onRescan={() => {
          if (scan) {
            startScan(scan.rootPath);
          }
        }}
      />

      {!scan ? (
        <div className="min-h-0 flex-1">
          {startup && !(starting && startup.scanPath) && (
            <Welcome volumes={volumes} onScan={startScan} onRefresh={refreshVolumes} onPickFolder={pickFolder} />
          )}
        </div>
      ) : (
        <div className="flex min-h-0 flex-1">
          <section className="min-w-0 shrink-0 overflow-hidden bg-surface" style={{ width: leftWidth }}>
            <TreeView
              rows={rows ?? []}
              rules={rules}
              mode={mode}
              selectedId={selectedId}
              scrollRequest={scrollRequest}
              onSelect={selectRow}
              onToggle={toggle}
              onContextMenu={(e, item) => {
                fileActions.openMenu(e, item.id);
              }}
              onTrash={(item) => {
                trash([item.id]);
              }}
              dense={dense}
            />
          </section>
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize panels"
            aria-valuenow={Math.round((leftWidth / windowWidth) * 100)}
            tabIndex={0}
            className="relative z-10 w-px shrink-0 cursor-col-resize bg-line transition-colors outline-none before:absolute before:inset-y-0 before:-right-1 before:-left-1 before:content-[''] hover:bg-accent focus-visible:bg-accent focus-visible:shadow-[0_0_0_1px_var(--color-accent)]"
            onMouseDown={startResize}
            onKeyDown={resizeByKey}
          />
          <section className="flex min-w-80 flex-1 flex-col bg-surface">
            {/* Where the panel is, and how big it is. */}
            <div className="flex h-10 shrink-0 items-center gap-1.5 px-2">
              <button
                className="flex size-7 shrink-0 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed disabled:pointer-events-none disabled:opacity-35"
                disabled={!parentCrumb}
                title="Up one level"
                aria-label="Up one level"
                onClick={() => {
                  if (parentCrumb) {
                    openDir(parentCrumb.id);
                  }
                }}
              >
                <ArrowUp className="size-4" />
              </button>
              <Breadcrumbs key={focusId} crumbs={crumbs ?? []} onOpen={openDir} />
              {focus && (
                <div className="tabular shrink-0 pr-1 text-right text-[12px] whitespace-nowrap text-fg-muted">
                  <span className="font-semibold text-fg">{formatBytes(sizeOf(focus, mode))}</span>
                  <span className="hidden lg:inline">
                    {" · "}
                    {formatCount(focus.files)} files · {formatCount(focus.dirs)} folders
                  </span>
                </div>
              )}
            </div>
            <div
              role="tablist"
              aria-label="Views"
              className="flex shrink-0 gap-0.5 overflow-x-auto border-b border-line px-2"
              onKeyDown={onTabKey}
            >
              {TABS.map(({ id, label, icon: Icon }) => (
                <button
                  key={id}
                  id={`tab-${id}`}
                  role="tab"
                  aria-selected={tab === id}
                  aria-controls="tabpanel"
                  tabIndex={tab === id ? 0 : -1}
                  onClick={() => {
                    setTab(id);
                  }}
                  className={`relative my-1 flex h-8 shrink-0 items-center gap-1.5 rounded-md px-3 font-medium whitespace-nowrap focus-ring transition-colors after:absolute after:inset-x-3 after:-bottom-1 after:h-[3px] after:rounded-full hover:bg-hover ${
                    tab === id ? "text-fg after:bg-accent" : "text-fg-muted hover:text-fg"
                  }`}
                >
                  <Icon className="size-4" /> {label}
                </button>
              ))}
            </div>
            <div id="tabpanel" role="tabpanel" aria-labelledby={`tab-${tab}`} className="min-h-0 flex-1">
              {tab === "map" && (
                <Treemap
                  data={treemapData}
                  selectedId={selectedId}
                  onSelect={reveal}
                  onOpen={openDir}
                  onContextMenu={fileActions.openMenu}
                />
              )}
              {tab === "files" && (
                <TopFiles
                  files={topFiles}
                  mode={mode}
                  rootPath={scan.rootPath}
                  selectedId={selectedId}
                  onSelect={reveal}
                  onContextMenu={fileActions.openMenu}
                  onTrash={(id) => {
                    trash([id]);
                  }}
                  dense={dense}
                />
              )}
              {tab === "types" && <FileTypes stats={fileTypes} mode={mode} />}
              {tab === "cleanup" && (
                <Cleanup
                  groups={cleanup}
                  mode={mode}
                  rootPath={scan.rootPath}
                  selectedId={selectedId}
                  scanning={scanning}
                  onSelect={reveal}
                  onContextMenu={fileActions.openMenu}
                  onTrash={trash}
                  onEmpty={emptyContents}
                  onError={setError}
                  onIgnore={ignoreMatch}
                  staleMonths={settings?.cleanup.staleMonths ?? 6}
                />
              )}
            </div>
          </section>
        </div>
      )}
      <StatusBar
        progress={scan ? progress : null}
        mode={mode}
        error={error}
        badge={startup?.elevated ? (startup.platform === "windows" ? "Administrator" : "root") : null}
        onDismissError={() => {
          setError(null);
        }}
      />
      {fileActions.element}
      {settingsOpen && settings && (
        <SettingsSheet
          state={{ ...prefs, settings }}
          platform={startup?.platform ?? ""}
          onRescan={
            scan && !scanning
              ? () => {
                  setSettingsOpen(false);
                  startScan(scan.rootPath);
                }
              : undefined
          }
          onClose={() => {
            setSettingsOpen(false);
          }}
        />
      )}
    </div>
  );
}
