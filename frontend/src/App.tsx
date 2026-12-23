import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import {
  ArrowUp,
  CalendarClock,
  ChartPie,
  CopyCheck,
  Files,
  LayoutGrid,
  LineChart,
  Search as SearchIcon,
  Sparkles,
  TrendingUp,
} from "lucide-react";
import {
  AppLaunch,
  type Change,
  type CompareInfo,
  Disk,
  Elevation,
  type Item,
  type LiveChange,
  type Mode,
  type Progress,
  type Rule,
  type ScanInfo,
  ScanProgress,
  type StartupInfo,
  type TMNode,
  type Volume,
  WindowFilesDropped,
  sizeOf,
} from "./lib/api";
import { formatBytes, formatCount } from "./lib/format";
import { useLive, useStored, useWindowWidth } from "./lib/hooks";
import { useLiveRefresh } from "./lib/live";
import { useFileActions } from "./lib/fileActions";
import { useExport } from "./lib/exportActions";
import type { MenuItem } from "./components/ContextMenu";
import { ProgressLine, StatusBar, Toolbar, Welcome } from "./components/Chrome";
import { Breadcrumbs } from "./components/Breadcrumbs";
import { TreeView } from "./components/TreeView";
import { Treemap } from "./components/Treemap";
import { TopFiles } from "./components/TopFiles";
import { FileTypes } from "./components/FileTypes";
import { Age } from "./components/Age";
import type { Coloring } from "./lib/treemapColors";
import { Cleanup } from "./components/Cleanup";
import { Duplicates } from "./components/Duplicates";
import { ElevationBanner } from "./components/ElevationBanner";
import { SEARCH_INPUT_ID, SEARCH_RESULTS_ID, Search, SearchBox } from "./components/Search";
import { SelectionBar } from "./components/SelectionBar";
import { modsOf, useSelection } from "./lib/selection";
import { SettingsSheet } from "./components/Settings";
import { Density, ElevationOffer, SizeMode, TreemapColoring, modeOf, useSettingsState } from "./lib/settings";

import { ScanMenu } from "./components/ScanMenu";
import { RecentScansSection } from "./components/RecentScans";
import { CompareBar, SnapshotBanner } from "./components/CompareBar";
import { GrewMost } from "./components/GrewMost";
import { isSnapshotPath, useRecentScans } from "./lib/snapshots";
import { HistorySheet, Sparkline } from "./components/History";
import { SPARK_DAYS, useHistories } from "./lib/history";

type Tab = "map" | "files" | "types" | "age" | "cleanup" | "dupes" | "search" | "grew";

const TABS: { id: Tab; label: string; icon: typeof LayoutGrid }[] = [
  { id: "map", label: "Treemap", icon: LayoutGrid },
  { id: "files", label: "Largest files", icon: Files },
  { id: "types", label: "File types", icon: ChartPie },
  { id: "age", label: "Age", icon: CalendarClock },
  { id: "cleanup", label: "Cleanup", icon: Sparkles },
  { id: "dupes", label: "Duplicates", icon: CopyCheck },
  { id: "search", label: "Search", icon: SearchIcon },
];
/** Shown while comparing with a baseline. */
const GREW_TAB = { id: "grew" as const, label: "Grew most", icon: TrendingUp };
const TAB_IDS = [...TABS.map((t) => t.id), GREW_TAB.id];

/** The treemap coloring chosen under the map, as the setting stores it. */
const COLORING_SETTING: Record<Coloring, TreemapColoring> = {
  folder: TreemapColoring.ColorByFolder,
  type: TreemapColoring.ColorByType,
  age: TreemapColoring.ColorByAge,
};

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
  const [storedTab, setTab] = useStored<Tab>("diskvis.tab", "map", TAB_IDS);
  // The comparison with a baseline, for the scan of its generation.
  const [compare, setCompare] = useState<CompareInfo | null>(null);
  const [comparing, setComparing] = useState(false); // a Compare call is running
  const [sortByChange, setSortByChange] = useState(false);
  const [treemapByChange, setTreemapByChange] = useState(true);
  const [recentScans] = useRecentScans(6);
  // The settings (Settings.tsx); the size mode is one of them, so the
  // toolbar switch is remembered there.
  const prefs = useSettingsState();
  const settings = prefs.settings;
  const [settingsOpen, setSettingsOpen] = useState(false);
  // The settings section to open with (the history's "Turn it on").
  const [settingsSection, setSettingsSection] = useState<"integration" | undefined>();
  // "Free space over time" (History.tsx), open for a drive.
  const [historyFor, setHistoryFor] = useState<string | null>(null);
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
  const setColoring = useCallback(
    (c: Coloring) => {
      void updateSettings((s) => ({ ...s, treemap: { ...s.treemap, coloring: COLORING_SETTING[c] } }));
    },
    [updateSettings],
  );

  const [expanded, setExpanded] = useState<Set<number>>(() => new Set());
  // The selection: one or more nodes; its cursor (selectedId) is highlighted
  // in the tree and treemap. focusId: the directory the right-hand panel shows.
  const sel = useSelection(scan?.generation ?? 0, scan?.rootId ?? 0);
  const { only: selectOnly } = sel;
  const selectedId = sel.cursor;
  const [focusId, setFocusId] = useState(0);
  const [query, setQuery] = useState("");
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
  const activeCompare = compare && compare.generation === scan?.generation ? compare : null;
  const tab: Tab = storedTab === "grew" && !activeCompare ? "map" : storedTab;
  const tabs = activeCompare ? [...TABS, GREW_TAB] : TABS;
  const tabIds = tabs.map((t) => t.id);
  // A saved scan to compare with once the scan of this generation finished
  // ("Rescan and compare").
  const compareWhenDone = useRef<{ generation: number; file: string } | null>(null);

  const refreshVolumes = useCallback(() => {
    Disk.Volumes()
      .then((v) => {
        setVolumes(v ?? []);
      })
      .catch(console.error);
  }, []);
  useEffect(refreshVolumes, [refreshVolumes]);
  // The drive cards' sparklines, fetched again with the drive list.
  const histories = useHistories(SPARK_DAYS, 60, volumes);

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

  /**
   * Shows the scan a StartScan or OpenScan call returned, unless a later call
   * took over; returns whether it did.
   */
  const begin = useCallback((call: Promise<ScanInfo>): Promise<ScanInfo | null> => {
    setError(null);
    setStarting(true);
    const my = ++startSeq.current;
    return call
      .then((info) => {
        // A scan started after this one owns the UI (clicking C:, then D:).
        if (my !== startSeq.current || info.generation < generation.current) {
          return null;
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
        setFocusId(info.rootId);
        setCompare(null);
        setSortByChange(false);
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
        return info;
      })
      .catch((e: unknown) => {
        if (my === startSeq.current) {
          setStarting(false);
          setError(errorText(e));
        }
        return null;
      });
  }, []);

  const startScan = useCallback(
    (path: string) => {
      void begin(Disk.StartScan(path));
    },
    [begin],
  );

  /** Shows a saved scan instead of scanning. */
  const openScan = useCallback(
    (path: string) => {
      void begin(Disk.OpenScan(path));
    },
    [begin],
  );

  /** Compares the scan with a saved one; "" for the previous scan of the folder. */
  const compareWith = useCallback(
    (path: string) => {
      const g = generation.current;
      setComparing(true);
      setError(null);
      Disk.Compare(path)
        .then((info) => {
          if (info.generation === generation.current) {
            setCompare(info);
            setTab("grew");
          }
        })
        .catch((e: unknown) => {
          if (g === generation.current) {
            setError(errorText(e));
          }
        })
        .finally(() => {
          setComparing(false);
        });
    },
    [setTab],
  );

  const stopCompare = useCallback(() => {
    setCompare(null);
    setSortByChange(false);
    void Disk.StopCompare();
  }, []);

  const pickAndOpenScan = useCallback(() => {
    Disk.PickSnapshot()
      .then((path) => {
        if (path) {
          openScan(path);
        }
      })
      .catch((e: unknown) => {
        setError(errorText(e));
      });
  }, [openScan]);

  const pickAndCompare = useCallback(() => {
    Disk.PickSnapshot()
      .then((path) => {
        if (path) {
          compareWith(path);
        }
      })
      .catch((e: unknown) => {
        setError(errorText(e));
      });
  }, [compareWith]);

  const saveScan = useCallback(() => {
    Disk.SaveScan().catch((e: unknown) => {
      setError(errorText(e));
    });
  }, []);

  // "Rescan and compare": once the new scan finished, compare it with the saved one.
  useEffect(() => {
    const want = compareWhenDone.current;
    if (want && progress?.done && progress.generation === want.generation) {
      compareWhenDone.current = null;
      if (!progress.cancelled) {
        compareWith(want.file);
      }
    }
  }, [progress, compareWith]);

  const rescanAndCompare = useCallback(
    (root: string, file: string) => {
      void begin(Disk.StartScan(root)).then((info) => {
        if (info) {
          compareWhenDone.current = { generation: info.generation, file };
        }
      });
    },
    [begin],
  );

  // Files dropped onto the window: a saved scan opens, a folder is scanned.
  useEffect(
    () =>
      Events.On(WindowFilesDropped, (ev) => {
        const path = ev.data?.[0];
        if (!path) {
          return;
        }
        if (isSnapshotPath(path)) {
          openScan(path);
          return;
        }
        Disk.IsDir(path)
          .then((dir) => {
            if (dir) {
              startScan(path);
            } else {
              setError("Drop a folder to scan it, or a saved scan (.diskvis) to open it.");
            }
          })
          .catch(console.error);
      }),
    [openScan, startScan],
  );

  // A folder or saved scan handed over by a second launch (the context
  // menu entry), the tray menu or a low-space notification (integration.go).
  useEffect(
    () =>
      Events.On(AppLaunch, (ev) => {
        const { scanPath, openPath } = ev.data;
        if (openPath) {
          openScan(openPath);
        } else if (scanPath) {
          startScan(scanPath);
        }
      }),
    [openScan, startScan],
  );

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
          if (info.openPath) {
            openScan(info.openPath);
          } else if (info.scanPath) {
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
  }, [startScan, openScan]);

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
  // Live refresh after the scan: new totals, refetch every view (tick), and
  // move off folders that are gone.
  const onLiveChange = (c: LiveChange) => {
    setProgress((prev) => newerProgress(prev, c.progress));
    setTick((t) => t + 1);
    if ((c.removed ?? []).length === 0) {
      return;
    }
    const shown = focusId;
    Disk.Nearest(c.generation, shown)
      .then((id) => {
        if (id !== shown && generation.current === c.generation) {
          setFocusId(id);
        }
      })
      .catch(console.error);
    const cursor = sel.cursor;
    Disk.Nearest(c.generation, cursor)
      .then((id) => {
        if (id !== cursor && generation.current === c.generation) {
          sel.without(new Set([cursor]), id);
        }
      })
      .catch(console.error);
  };
  const { live, flash } = useLiveRefresh(gen, !!progress?.done, onLiveChange);
  // Whether hidden items are listed changes what the backend returns.
  const showHidden = prefs.stored?.display.showHidden ?? true;
  // Each view passes `gen` as its reset key: node ids are reused by the next
  // scan, so the old scan's data is cleared as soon as a new one starts.
  const rows = useLive(
    () =>
      scan
        ? (activeCompare ? Disk.CompareRows([...expanded], mode, sortByChange) : Disk.Rows([...expanded], mode)).then(
            (r) => r ?? [],
          )
        : null,
    [gen, expanded, mode, activeCompare, sortByChange, showHidden],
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
  // Colored by age, the tiles need their times (not while colored by change).
  const coloring = (settings?.treemap.coloring ?? "folder") as Coloring;
  const treemapAges = coloring === "age" && !(activeCompare && treemapByChange);
  const treemapData = useLive(
    () =>
      scan && tab === "map"
        ? (treemapAges ? Disk.TreemapAges(focusId, mode) : Disk.Treemap(focusId, mode)).then((t) => t ?? undefined)
        : null,
    [gen, focusId, mode, tab, showHidden, treemapAges],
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
  const grewMost = useLive(
    () => (scan && activeCompare && tab === "grew" ? Disk.GrewMost(focusId, 1000, mode).then((g) => g ?? []) : null),
    [gen, focusId, mode, tab, activeCompare, showHidden],
    0,
    0,
    gen,
  );
  // The treemap's tiles by change, while it is colored by change.
  const treemapChanges = useLive(
    () => {
      if (!activeCompare || !treemapByChange || !treemapData || tab !== "map") {
        return null;
      }
      const ids: number[] = [];
      const walk = (n: TMNode) => {
        if (!n.other) {
          ids.push(n.id);
        }
        n.c?.forEach((c) => {
          if (c) {
            walk(c);
          }
        });
      };
      walk(treemapData);
      return Disk.Changes(ids).then((changes) => {
        const map = new Map<number, Change>();
        (changes ?? []).forEach((c, i) => {
          const id = ids[i];
          if (id !== undefined) {
            map.set(id, c);
          }
        });
        return map;
      });
    },
    [treemapData, activeCompare, treemapByChange, tab],
    0,
    0,
    gen,
  );
  // Ignored matches and the staleness threshold change what the backend
  // returns: fetch again when they change.
  const confirmed = prefs.stored;
  const cleanupKey = confirmed
    ? `${confirmed.cleanup.staleMonths}|${(confirmed.cleanup.ignored ?? []).join("\n")}`
    : "";
  const age = useLive(
    () => (scan && tab === "age" ? Disk.Age(focusId, mode) : null),
    [gen, focusId, mode, tab, showHidden, confirmed?.cleanup.staleMonths],
    tick,
    2000,
    gen,
  );
  const cleanup = useLive(
    () => (scan && tab === "cleanup" ? Disk.Cleanup(focusId, mode).then((g) => g ?? []) : null),
    [gen, focusId, mode, tab, cleanupKey],
    tick,
    2000,
    gen,
  );
  // Patterns beyond the rules, worked out once the scan has finished.
  const insights = useLive(
    () => (scan && tab === "cleanup" ? Disk.Insights(focusId, mode) : null),
    [gen, focusId, mode, tab, cleanupKey, scanning, showHidden],
    tick,
    2000,
    gen,
  );

  const selectRow = useCallback(
    (item: Item) => {
      selectOnly(item.id);
      // An item that is gone (comparing) has no folder to show on the right.
      if (!item.change?.removed) {
        setFocusId(item.isDir ? item.id : item.parent);
      }
    },
    [selectOnly],
  );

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
  const reveal = useCallback(
    (id: number) => {
      selectOnly(id);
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
    },
    [selectOnly],
  );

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
      sel.without(gone, selectionAfterTrash(rows ?? [], top, gone));
      setTick((t) => t + 1);
    },
    [crumbs, rows, focusId, sel],
  );
  const origin = progress?.snapshot ?? scan?.snapshot ?? null;
  const fileActions = useFileActions({
    confirmSingleFile: settings?.fileActions.confirmSingleFile ?? true,
    generation: gen,
    rootId: scan?.rootId ?? 0,
    scanning,
    remote: !!origin?.remote,
    mode,
    onTrashed,
    onError: setError,
  });
  const exporter = useExport({ generation: gen, mode, finished: !!scan && !scanning });
  /** Moves nodes to the trash after asking for confirmation. */
  const trash = fileActions.trash;
  /** Delete on an item: the whole selection if the item is part of it. */
  const trashFrom = (id: number) => {
    trash(sel.multi && sel.ids.has(id) ? sel.list() : [id]);
  };
  /**
   * Right-click on an item: the menu acts on the whole selection if the item
   * is part of it; extra items (a view's own) go at its end.
   */
  const openMenu = (e: React.MouseEvent, id: number, extra?: MenuItem[]) => {
    fileActions.openMenu(e, id, { ids: sel.multi && sel.ids.has(id) ? sel.list() : undefined, extra });
  };
  const selectionInfo = useLive(
    () => (scan && sel.multi ? Disk.Selection(gen, sel.list()) : null),
    [gen, sel.ids],
    tick,
    1000,
    gen,
  );

  const onQuery = (q: string) => {
    setQuery(q);
    if (q.trim() && tab !== "search") {
      setTab("search");
    }
  };
  // Ctrl+F (Cmd+F) goes to the search box.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.key === "f" || e.key === "F") && modsOf(e).toggle && !e.altKey && !e.shiftKey) {
        const input = document.getElementById(SEARCH_INPUT_ID);
        if (input instanceof HTMLInputElement) {
          e.preventDefault();
          input.focus();
          input.select();
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
    };
  }, []);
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
    const i = tabIds.indexOf(tab);
    const next =
      e.key === "ArrowRight"
        ? tabIds[(i + 1) % tabIds.length]
        : e.key === "ArrowLeft"
          ? tabIds[(i - 1 + tabIds.length) % tabIds.length]
          : undefined;
    if (next) {
      e.preventDefault();
      setTab(next);
      document.getElementById(`tab-${next}`)?.focus();
    }
  };

  const parentCrumb = crumbs && crumbs.length > 1 ? crumbs[crumbs.length - 2] : null;

  const ignoreMatch = useCallback(
    (paths: string[]) => {
      void updateSettings((s) => ({
        ...s,
        cleanup: { ...s.cleanup, ignored: [...(s.cleanup.ignored ?? []), ...paths] },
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
    <div className="flex h-full flex-col" data-file-drop-target>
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
        search={
          scan && (
            <SearchBox
              query={query}
              onQuery={onQuery}
              onFocusResults={() => {
                setTab("search");
                window.setTimeout(() => {
                  document.getElementById(SEARCH_RESULTS_ID)?.focus();
                }, 0);
              }}
            />
          )
        }
        recentScans={recentScans}
        onOpenScan={openScan}
        scanMenu={
          <ScanMenu
            hasScan={!!scan}
            finished={!!scan && !scanning}
            comparing={!!activeCompare}
            onOpenFile={pickAndOpenScan}
            onSave={saveScan}
            onCompare={compareWith}
            onCompareFile={pickAndCompare}
            onStopCompare={stopCompare}
            onExport={
              scan
                ? () => {
                    exporter.open(focusId, crumbs?.[crumbs.length - 1]?.name ?? scan.rootPath);
                  }
                : undefined
            }
            exportName={crumbs?.[crumbs.length - 1]?.name}
          />
        }
        onSettings={() => {
          setSettingsOpen(true);
        }}
      />
      <ProgressLine active={scanning || starting || comparing} />
      {scan && origin && !activeCompare && (
        <SnapshotBanner
          origin={origin}
          onRescan={() => {
            rescanAndCompare(scan.rootPath, origin.file);
          }}
        />
      )}
      {activeCompare && (
        <CompareBar
          info={activeCompare}
          mode={mode}
          treemapByChange={treemapByChange}
          onTreemapByChange={setTreemapByChange}
          onStop={stopCompare}
        />
      )}
      <ElevationBanner
        key={scan?.generation ?? 0}
        startup={startup}
        progress={scan && !origin ? progress : null}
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
          {startup && !(starting && (startup.scanPath || startup.openPath)) && (
            <Welcome
              volumes={volumes}
              onScan={startScan}
              onRefresh={refreshVolumes}
              onPickFolder={pickFolder}
              recent={<RecentScansSection scans={recentScans} onOpen={openScan} />}
              volumeExtra={(v) => <Sparkline samples={histories.get(v.path)} />}
              drivesAction={
                <button
                  onClick={() => {
                    setHistoryFor(volumes.find((v) => v.available)?.path ?? "");
                  }}
                  className="inline-flex h-6 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
                >
                  <LineChart className="size-3.5" /> Free space over time
                </button>
              }
            />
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
              sel={sel}
              scrollRequest={scrollRequest}
              onSelect={selectRow}
              onToggle={toggle}
              onContextMenu={(e, item) => {
                if (item.change?.removed) {
                  e.preventDefault(); // gone: nothing to act on
                  return;
                }
                openMenu(e, item.id, item.isDir && !item.more ? exporter.menuItems(item.id, item.name) : undefined);
              }}
              onTrash={(item) => {
                if (!item.change?.removed) {
                  trashFrom(item.id);
                }
              }}
              comparing={!!activeCompare}
              sortByChange={sortByChange}
              onSortByChange={setSortByChange}
              dense={dense}
              flash={flash}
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
              {tabs.map(({ id, label, icon: Icon }) => (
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
                  onContextMenu={openMenu}
                  changes={activeCompare && treemapByChange ? treemapChanges : null}
                  mode={mode}
                  coloring={coloring}
                  onColoring={setColoring}
                />
              )}
              {tab === "files" && (
                <TopFiles
                  files={topFiles}
                  mode={mode}
                  rootPath={scan.rootPath}
                  sel={sel}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                  onTrash={trashFrom}
                  dense={dense}
                />
              )}
              {tab === "types" && <FileTypes stats={fileTypes} mode={mode} />}
              {tab === "age" && (
                <Age
                  report={age ?? undefined}
                  mode={mode}
                  rootPath={scan.rootPath}
                  selectedId={selectedId}
                  staleMonths={settings?.cleanup.staleMonths ?? 6}
                  onSearch={onQuery}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                />
              )}
              {tab === "search" && (
                <Search
                  generation={gen}
                  rootId={scan.rootId}
                  rootPath={scan.rootPath}
                  focusId={focusId}
                  focusName={crumbs?.[crumbs.length - 1]?.name ?? ""}
                  mode={mode}
                  showHidden={showHidden}
                  tick={tick}
                  query={query}
                  onQuery={onQuery}
                  rules={rules}
                  sel={sel}
                  onOpen={reveal}
                  onContextMenu={openMenu}
                  onTrash={trashFrom}
                />
              )}
              {tab === "grew" && (
                <GrewMost
                  items={grewMost}
                  mode={mode}
                  rootPath={scan.rootPath}
                  selectedId={selectedId}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                />
              )}
              {tab === "dupes" && (
                <Duplicates
                  key={gen}
                  generation={gen}
                  rootId={scan.rootId}
                  rootPath={scan.rootPath}
                  focusId={focusId}
                  focusName={crumbs?.[crumbs.length - 1]?.name ?? ""}
                  mode={mode}
                  scanning={scanning}
                  remote={!!origin?.remote}
                  tick={tick}
                  defaultMinSize={settings?.duplicates.minSize ?? 1 << 20}
                  sel={sel}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                  onTrash={trash}
                  onError={setError}
                />
              )}
              {tab === "cleanup" && (
                <Cleanup
                  groups={cleanup}
                  insights={insights}
                  mode={mode}
                  rootPath={scan.rootPath}
                  sel={sel}
                  scanning={scanning}
                  onSelect={reveal}
                  onContextMenu={openMenu}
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
      {scan && sel.multi && (
        <SelectionBar
          count={sel.ids.size}
          info={selectionInfo ?? undefined}
          mode={mode}
          scanning={scanning}
          onTrash={() => {
            trash(sel.list());
          }}
          onCopyPaths={() => {
            fileActions.copyPaths(sel.list());
          }}
          onReveal={() => {
            const first = sel.list()[0];
            if (first !== undefined) {
              fileActions.reveal(first);
            }
          }}
          onClear={sel.clear}
        />
      )}
      <StatusBar
        progress={scan ? progress : null}
        mode={mode}
        error={error}
        badge={startup?.elevated ? (startup.platform === "windows" ? "Administrator" : "root") : null}
        live={live}
        onDismissError={() => {
          setError(null);
        }}
      />
      {fileActions.element}
      {historyFor !== null && (
        <HistorySheet
          volumes={volumes}
          initialPath={historyFor || undefined}
          recording={(settings?.integration.historyMinutes ?? 0) > 0}
          onOpenSettings={() => {
            setHistoryFor(null);
            setSettingsSection("integration");
            setSettingsOpen(true);
          }}
          onClose={() => {
            setHistoryFor(null);
          }}
        />
      )}
      {exporter.element}
      {settingsOpen && settings && (
        <SettingsSheet
          initialSection={settingsSection}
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
            setSettingsSection(undefined);
          }}
        />
      )}
    </div>
  );
}
