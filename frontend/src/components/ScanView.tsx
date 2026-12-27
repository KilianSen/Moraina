import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Events } from "@wailsio/runtime";
import { AnimatePresence, motion } from "motion/react";
import {
  ArrowUp,
  CalendarClock,
  ChartPie,
  CopyCheck,
  Files,
  Grid3x3,
  HeartPulse,
  LayoutGrid,
  Lightbulb,
  LineChart,
  RefreshCw,
  Search as SearchIcon,
  ShieldAlert,
  Sparkles,
  Square,
  TrendingUp,
  X,
} from "lucide-react";
import {
  type Change,
  type CompareInfo,
  Disk,
  type DriveVerdict,
  Elevation,
  type Item,
  type LiveChange,
  type Origin,
  type Progress,
  type RecentScan,
  type Rule,
  type ScanInfo,
  ScanInsights,
  ScanProgress,
  type StartupInfo,
  type TMNode,
  type Volume,
  isMac,
  sizeOf,
} from "../lib/api";
import type { Sample } from "../../bindings/moraina/internal/history/models";
import { formatBytes, formatCount } from "../lib/format";
import { useLive, useStored, useWindowWidth } from "../lib/hooks";
import { ROOM_ACTION_LABELS, ROOM_FOCUS_SIZE, toolbarRoom } from "../lib/window";
import { useLiveRefresh } from "../lib/live";
import { useFileActions } from "../lib/fileActions";
import { useExport } from "../lib/exportActions";
import type { MenuItem } from "./ContextMenu";
import { Button, Opening, ProgressLine, StatusBar, Welcome } from "./Chrome";
import { Breadcrumbs } from "./Breadcrumbs";
import { TreeView } from "./TreeView";
import { type ColumnId, type SortKey, OPTIONAL_COLUMNS, columnsOf } from "../lib/columns";
import { Treemap } from "./Treemap";
import { TopFiles } from "./TopFiles";
import { FileTypes } from "./FileTypes";
import { Age } from "./Age";
import type { Coloring } from "../lib/treemapColors";
import { Cleanup } from "./Cleanup";
import { Duplicates } from "./Duplicates";
import { DiskMap } from "./DiskMap";
import { ElevationBanner } from "./ElevationBanner";
import { Search } from "./Search";
import { SelectionBar } from "./SelectionBar";
import { type ViewTab, ViewTabs } from "./ViewTabs";
import { altKey } from "../lib/platform";
import { Patterns } from "./Insights";
import { Segmented } from "./Segmented";
import { modsOf, useSelection } from "../lib/selection";
import { Density, ElevationOffer, type SettingsState, TreemapColoring, modeOf, unitsOf } from "../lib/settings";
import { type OpenTabBaseline, ScanMenu } from "./ScanMenu";
import { RecentScansSection } from "./RecentScans";
import { CompareBar, SnapshotBanner } from "./CompareBar";
import { GrewMost } from "./GrewMost";
import { Sparkline } from "./History";
import { displayName } from "../lib/display";
import { errorText } from "../lib/errors";
import { Name } from "./Name";
import { Toast } from "./Toast";
import type { SectionId } from "./Settings";
import { isMenuKey, openMenuAtRow } from "../lib/keyboardMenu";
import { PANEL_TRANSITION } from "../lib/motion";

type Tab = "map" | "files" | "types" | "age" | "cleanup" | "patterns" | "dupes" | "diskmap" | "search" | "grew";

/** The views, in the order of their shortcuts: Alt+1 (⌥1 on macOS) to Alt+9. */
const TABS: ViewTab<Tab>[] = (
  [
    { id: "map", label: "Treemap", icon: LayoutGrid },
    { id: "files", label: "Largest files", icon: Files },
    { id: "types", label: "File types", icon: ChartPie },
    { id: "age", label: "Age", icon: CalendarClock },
    { id: "cleanup", label: "Cleanup", icon: Sparkles },
    { id: "patterns", label: "Patterns", icon: Lightbulb },
    { id: "dupes", label: "Duplicates", icon: CopyCheck },
    { id: "diskmap", label: "Disk map", icon: Grid3x3 },
    { id: "search", label: "Search", icon: SearchIcon },
  ] satisfies ViewTab<Tab>[]
).map((t, i) => ({ ...t, shortcut: `${altKey}${i + 1}` }));
/** Shown while comparing with a baseline. */
const GREW_TAB = { id: "grew" as const, label: "Grew most", icon: TrendingUp };
const TAB_IDS = [...TABS.map((t) => t.id), GREW_TAB.id];

/** The treemap coloring chosen under the map, as the setting stores it. */
const COLORING_SETTING: Record<Coloring, TreemapColoring> = {
  folder: TreemapColoring.ColorByFolder,
  type: TreemapColoring.ColorByType,
  age: TreemapColoring.ColorByAge,
};

const TRASH_NAME = navigator.userAgent.includes("Windows") ? "Recycle Bin" : "Trash";
const FOREIGN_TRASH = `Moraina runs as another administrator account: moving to the ${TRASH_NAME} is off in this window.`;

/** The other-account warning, dismissed for this session. */
const FOREIGN_DISMISSED = "moraina.foreignDismissed";

/** The split between the tree and the right-hand panel. */
const MIN_LEFT = 420;
const MIN_RIGHT = 360;
const clampLeft = (w: number, windowWidth: number) => Math.max(MIN_LEFT, Math.min(windowWidth - MIN_RIGHT, w));

/** The split, remembered between runs (a fraction of the window's width). */
const SPLIT_KEY = "moraina.split";
function readSplit(): number {
  const f = Number(localStorage.getItem(SPLIT_KEY));
  return f >= 0.15 && f <= 0.85 ? f : 0.5;
}
function saveSplit(f: number) {
  try {
    localStorage.setItem(SPLIT_KEY, f.toFixed(3));
  } catch {
    // Not remembered: no harm.
  }
}

/** How often a tab in the background takes a progress update of its scan. */
const BACKGROUND_PROGRESS_MS = 1000;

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

/** What a tab asks its view to show: a folder to scan or a saved scan to open. */
export interface ScanRequest {
  /** Counts requests, so the same path can be asked for twice. */
  seq: number;
  kind: "scan" | "open";
  path: string;
}

/** What a view tells the tab strip about its scan. */
export interface TabState {
  generation: number;
  rootPath: string;
  /** Asked for, not yet started (the path of the request). */
  starting: string | null;
  scanning: boolean;
  done: boolean;
  cancelled: boolean;
  snapshot: Origin | null;
  /** Estimated memory of the scan, in bytes. */
  memory: number;
  bytes: number;
  /** When the scan was made (unix ms): for comparing with another tab. */
  takenAt: number;
}

export interface ScanViewProps {
  tabKey: number;
  /** The tab shown; the others stay mounted but fetch nothing. */
  active: boolean;
  request: ScanRequest | null;
  startup: StartupInfo | null;
  prefs: SettingsState;
  volumes: Volume[];
  onRefreshVolumes: () => void;
  histories: Map<string, Sample[]>;
  recentScans: RecentScan[];
  /** How many tabs show a scan (this one included). */
  tabCount: number;
  /** Finished scans of other tabs, for "Compare with a tab". */
  otherTabs: (OpenTabBaseline & { rootPath: string })[];
  onState: (tabKey: number, state: TabState | null) => void;
  /** Opens a saved scan in a new tab (the Scans menu, recent scans). */
  onOpenInNewTab: (path: string) => void;
  onHistory: (path: string) => void;
  /** Opens the settings at a section (live refresh: "scan"). */
  onOpenSettings?: (section: SectionId) => void;
  /** Opens "Drive health", at a drive if its health ID is given. */
  onHealth: (id: string) => void;
  /** The drive health verdicts known (lib/knownHealth.ts), for the drive cards' marks. */
  knownHealth?: readonly DriveVerdict[];
  /** The folders scans are compared by: case-insensitive on Windows and macOS. */
  sameRoot: (a: string, b: string) => boolean;
  /** How many tabs are open (empty ones included): they share the title bar with the location. */
  openTabs?: number;
  /**
   * Where the tab's location and actions go when it is the tab shown: a
   * place in the title bar (null until it is there). Without it the view
   * draws them in a bar of its own.
   */
  barSlot?: HTMLElement | null;
}

/**
 * One tab: a scan (or the welcome screen until there is one) with all of its
 * UI state: selection, expanded folders, focused folder, right-panel view,
 * scroll positions, search query and comparison. A tab in the background
 * stays mounted, so all of that is kept as it was, but it is paused: its
 * views fetch nothing, and it takes progress updates once a second.
 */
export const ScanView = memo(function ScanView(p: ScanViewProps) {
  const { tabKey, active, prefs, startup, onState } = p;
  const [scan, setScan] = useState<ScanInfo | null>(null);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [starting, setStarting] = useState<string | null>(null);
  // When the scan shown was started (unix ms); a saved scan says when it was made.
  const [startedAt, setStartedAt] = useState(0);
  const [tick, setTick] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [storedTab, setTab] = useStored<Tab>("moraina.tab", "map", TAB_IDS);
  // The comparison with a baseline, for the scan of its generation.
  const [compare, setCompare] = useState<CompareInfo | null>(null);
  const [comparing, setComparing] = useState(false); // a Compare call is running
  const [sortByChange, setSortByChange] = useState(false);
  const [treemapByChange, setTreemapByChange] = useState(true);
  const settings = prefs.settings;
  const mode = modeOf(settings);
  // Handed to the memoized tree and treemap, so they render again in new units.
  const units = unitsOf(settings);
  const { update: updateSettings } = prefs;
  const dense = settings?.display.density === Density.DensityCompact;
  // The optional tree columns, and what the tree sorts by (a column's order
  // holds only while that column is shown).
  const treeColumns = useMemo(() => columnsOf(settings?.display.columns), [settings?.display.columns]);
  const [chosenSort, setChosenSort] = useState<SortKey>("size");
  const sortKey: SortKey = OPTIONAL_COLUMNS.some((c) => c.sort === chosenSort && treeColumns.includes(c.id))
    ? chosenSort
    : "size";
  const setTreeColumns = useCallback(
    (columns: ColumnId[]) => {
      void updateSettings((s) => ({ ...s, display: { ...s.display, columns } }));
    },
    [updateSettings],
  );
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
  const [hoveredId, setHoveredId] = useState<number | null>(null);
  const [focusId, setFocusId] = useState(0);
  const [query, setQuery] = useState("");
  const [foreignDismissed, setForeignDismissed] = useState(() => sessionStorage.getItem(FOREIGN_DISMISSED) === "1");
  // Where Search and Duplicates look: the whole scan, or the folder the
  // breadcrumbs show (the switch beside them).
  const [searchInFolder, setSearchInFolder] = useState(false);
  const [dupesInFolder, setDupesInFolder] = useState(false);
  // A duplicates search runs: its scope cannot change meanwhile.
  const [dupesRunning, setDupesRunning] = useState(false);
  const [scrollRequest, setScrollRequest] = useState(0);
  const windowWidth = useWindowWidth();
  const [leftFraction, setLeftFraction] = useState(readSplit);
  const [resizing, setResizing] = useState(false);
  // Stored as a fraction and clamped on every render, so shrinking the
  // window never pushes the splitter or the right panel off-screen.
  const leftWidth = clampLeft(Math.round(leftFraction * windowWidth), windowWidth);

  // The generation of the scan the view shows. Progress events and late
  // responses from other scans are ignored.
  const generation = useRef(0);
  // Counts StartScan calls: only the newest one ends "starting".
  const startSeq = useRef(0);
  // The newest progress of a scan whose StartScan has not resolved yet: for
  // a small folder the final "done" event can arrive before that.
  const early = useRef<Progress | null>(null);
  // False once the tab was closed: a scan that starts after that is closed too.
  const mounted = useRef(true);
  const activeRef = useRef(active);
  // Progress and refreshes a background tab did not apply yet.
  const deferred = useRef<{ progress: Progress | null; tick: boolean; at: number }>({
    progress: null,
    tick: false,
    at: 0,
  });
  const scanning = !!scan && !progress?.done;
  const hasScan = !!scan;
  const activeCompare = compare && compare.generation === scan?.generation ? compare : null;
  const tab: Tab = storedTab === "grew" && !activeCompare ? "map" : storedTab;
  const baseTabs = activeCompare ? [...TABS, GREW_TAB] : TABS;
  // A saved scan to compare with once the scan of this generation finished
  // ("Rescan and compare").
  const compareWhenDone = useRef<{ generation: number; file: string } | null>(null);
  const paused = !active;
  const idPrefix = `v${tabKey}-`;

  // Closing the tab closes its scan.
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      if (generation.current) {
        void Disk.CloseScan(generation.current);
      }
    };
  }, []);

  // Coming to the front: apply what was deferred meanwhile.
  useEffect(() => {
    activeRef.current = active;
    if (!active) {
      return;
    }
    const d = deferred.current;
    if (d.progress) {
      const pending = d.progress;
      setProgress((prev) => newerProgress(prev, pending));
    }
    if (d.tick) {
      setTick((t) => t + 1);
    }
    deferred.current = { progress: null, tick: false, at: Date.now() };
  }, [active]);

  /** A refresh is due: now in the front, once shown in the background. */
  const bump = useCallback(() => {
    if (activeRef.current) {
      setTick((t) => t + 1);
    } else {
      deferred.current.tick = true;
    }
  }, []);

  // The cleanup rules the shown scan was tagged with (each scan takes them
  // from the settings when it starts); tree rows refer to them by tag.
  const [rules, setRules] = useState<Rule[]>([]);
  const rulesGen = scan?.generation ?? 0;
  useEffect(() => {
    let current = true; // false once another scan is shown: its answer is outdated
    Disk.Rules(rulesGen)
      .then((r) => {
        if (current) {
          setRules(r ?? []);
        }
      })
      .catch(console.error);
    return () => {
      current = false;
    };
  }, [rulesGen]);

  useEffect(
    () =>
      Events.On(ScanProgress, (ev) => {
        const pr = ev.data;
        if (pr.generation > generation.current) {
          if (!early.current || pr.generation >= early.current.generation) {
            early.current = newerProgress(early.current, pr);
          }
          return;
        }
        if (pr.generation !== generation.current) {
          return;
        }
        if (!activeRef.current) {
          // In the background: the tab strip needs the progress now and
          // then; the views refresh when the tab is shown.
          const d = deferred.current;
          d.tick = true;
          if (!pr.done && Date.now() - d.at < BACKGROUND_PROGRESS_MS) {
            d.progress = pr;
            return;
          }
          d.at = Date.now();
          d.progress = null;
          setProgress((prev) => newerProgress(prev, pr));
          return;
        }
        setProgress((prev) => newerProgress(prev, pr));
        setTick((t) => t + 1);
      }),
    [],
  );

  /**
   * Shows the scan a StartScan or OpenScan call returned (which replaces the
   * scan shown, if any), unless a later call already took over; returns it.
   */
  const begin = useCallback((path: string, call: (replace: number) => Promise<ScanInfo>): Promise<ScanInfo | null> => {
    setError(null);
    setStarting(path);
    const my = ++startSeq.current;
    // The scan this one replaces in the backend (0: none, a new one).
    const replaced = generation.current;
    return call(replaced)
      .then((info) => {
        if (!mounted.current) {
          // The tab was closed meanwhile.
          void Disk.CloseScan(info.generation);
          return null;
        }
        // A scan started after this one owns the view (clicking C:, then
        // D:). A rescan the backend refuses itself; two scans asked for in an
        // empty tab both went out as new ones, so this one is still open.
        if (info.generation < generation.current) {
          void Disk.CloseScan(info.generation);
          return null;
        }
        // The scan shown is not the one the backend replaced (both asked for
        // in an empty tab): close it, or it runs on in no tab. (A scan the
        // backend did replace is gone already; closing it again does nothing.)
        if (generation.current !== 0 && generation.current !== replaced) {
          void Disk.CloseScan(generation.current);
        }
        generation.current = info.generation;
        const buffered = early.current?.generation === info.generation ? early.current : null;
        if (early.current && early.current.generation <= info.generation) {
          early.current = null;
        }
        if (my === startSeq.current) {
          setStarting(null);
        }
        setScan(info);
        setStartedAt(Date.now());
        setProgress(buffered);
        setExpanded(new Set([info.rootId]));
        setFocusId(info.rootId);
        setCompare(null);
        setSortByChange(false);
        // In case no event arrives any more (the scan finished in between).
        Disk.Progress(info.generation)
          .then((pr) => {
            if (pr.generation === generation.current) {
              setProgress((prev) => newerProgress(prev, pr));
            }
          })
          .catch(() => {
            // Closed meanwhile: nothing to show.
          });
        return info;
      })
      .catch((e: unknown) => {
        if (my === startSeq.current && mounted.current) {
          setStarting(null);
          setError(errorText(e));
        }
        return null;
      });
  }, []);

  const startScan = useCallback(
    (path: string) => {
      void begin(path, (replace) => Disk.StartScan(path, replace));
    },
    [begin],
  );

  /** Shows a saved scan instead of scanning. */
  const openScan = useCallback(
    (path: string) => {
      void begin(path, (replace) => Disk.OpenScan(path, replace));
    },
    [begin],
  );

  // What the tab strip or the toolbar asks this tab to show.
  const lastRequest = useRef(0);
  const { request } = p;
  useEffect(() => {
    if (!request || request.seq === lastRequest.current) {
      return;
    }
    lastRequest.current = request.seq;
    if (request.kind === "open") {
      openScan(request.path);
    } else {
      startScan(request.path);
    }
  }, [request, openScan, startScan]);

  const showComparison = useCallback(
    (info: CompareInfo) => {
      if (info.generation === generation.current) {
        setCompare(info);
        setTab("grew");
      }
    },
    [setTab],
  );

  // Counts Compare calls: only the newest one ends "comparing".
  const compareSeq = useRef(0);
  /** Runs a comparison of the shown scan; its answer only counts for that scan. */
  const runCompare = useCallback(
    (call: (g: number) => Promise<CompareInfo>) => {
      const g = generation.current;
      const my = ++compareSeq.current;
      setComparing(true);
      setError(null);
      call(g)
        .then(showComparison)
        .catch((e: unknown) => {
          if (g === generation.current && mounted.current) {
            setError(errorText(e));
          }
        })
        .finally(() => {
          if (my === compareSeq.current && mounted.current) {
            setComparing(false);
          }
        });
    },
    [showComparison],
  );

  /** Compares the scan with a saved one; "" for the previous scan of the folder. */
  const compareWith = useCallback(
    (path: string) => {
      runCompare((g) => Disk.Compare(g, path));
    },
    [runCompare],
  );

  /** Compares the scan with the scan of another tab. */
  const compareWithTab = useCallback(
    (baseline: number) => {
      runCompare((g) => Disk.CompareWithScan(g, baseline));
    },
    [runCompare],
  );

  const stopCompare = useCallback(() => {
    setCompare(null);
    setSortByChange(false);
    void Disk.StopCompare(generation.current);
  }, []);

  const { onOpenInNewTab } = p;
  const pickAndOpenScan = useCallback(() => {
    Disk.PickSnapshot()
      .then((path) => {
        if (path) {
          // An empty tab shows it; otherwise it gets a tab of its own.
          if (generation.current) {
            onOpenInNewTab(path);
          } else {
            openScan(path);
          }
        }
      })
      .catch((e: unknown) => {
        setError(errorText(e));
      });
  }, [openScan, onOpenInNewTab]);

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
    Disk.SaveScan(generation.current).catch((e: unknown) => {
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
      void begin(root, (replace) => Disk.StartScan(root, replace)).then((info) => {
        if (info) {
          compareWhenDone.current = { generation: info.generation, file };
        }
      });
    },
    [begin],
  );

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
  // The folder shown and the cursor now, for answers that arrive later.
  const view = useRef({ focusId, cursor: selectedId });
  useEffect(() => {
    view.current = { focusId, cursor: selectedId };
  }, [focusId, selectedId]);
  const onLiveChange = (c: LiveChange) => {
    setProgress((prev) => newerProgress(prev, c.progress));
    bump();
    // Renamed or moved items have new IDs: the expanded folders, the
    // folder shown and the selection follow them.
    const moved = new Map((c.moved ?? []).map((m) => [m.from, m.to]));
    if (moved.size > 0 && generation.current === c.generation) {
      setExpanded((prev) =>
        [...prev].some((id) => moved.has(id)) ? new Set([...prev].map((id) => moved.get(id) ?? id)) : prev,
      );
      const to = moved.get(view.current.focusId);
      if (to !== undefined) {
        setFocusId(to);
        view.current = { ...view.current, focusId: to };
      }
      sel.remap(moved);
      const cursor = moved.get(view.current.cursor);
      if (cursor !== undefined) {
        view.current = { ...view.current, cursor };
      }
    }
    const removed = c.removed ?? [];
    if (removed.length === 0) {
      return;
    }
    // Each answer applies only if the user did not move on meanwhile.
    const shown = view.current.focusId;
    Disk.Nearest(c.generation, shown)
      .then((id) => {
        if (id !== shown && generation.current === c.generation && view.current.focusId === shown) {
          setFocusId(id);
        }
      })
      .catch(console.error);
    const cursor = view.current.cursor;
    Disk.Nearest(c.generation, cursor)
      .then((id) => {
        if (generation.current === c.generation) {
          sel.prune(removed, cursor, id);
        }
      })
      .catch(console.error);
  };
  const { live, flash } = useLiveRefresh(gen, !!progress?.done, onLiveChange);
  // Whether hidden items are listed changes what the backend returns.
  const showHidden = prefs.stored?.display.showHidden ?? true;
  // Each view passes `gen` as its reset key: node ids are reused by every
  // scan, so another scan's data is cleared as soon as this tab shows a new one.
  const rows = useLive(
    () =>
      scan
        ? (activeCompare
            ? Disk.CompareRows(gen, [...expanded], mode, sortByChange)
            : sortKey === "size"
              ? Disk.Rows(gen, [...expanded], mode)
              : Disk.RowsBy(gen, [...expanded], mode, sortKey)
          ).then((r) => r ?? [])
        : null,
    [gen, expanded, mode, activeCompare, sortByChange, sortKey, showHidden],
    tick,
    400,
    gen,
    paused,
  );
  const fetchOwners = useCallback((ids: number[]) => Disk.Owners(gen, ids), [gen]);
  const focus = useLive(() => (scan ? Disk.Node(gen, focusId) : null), [gen, focusId], tick, 500, gen, paused);
  const crumbs = useLive(
    () => (scan ? Disk.Breadcrumbs(gen, focusId).then((c) => c ?? []) : null),
    [gen, focusId],
    0,
    0,
    gen,
    paused,
  );
  // Colored by age, the tiles need their times (not while colored by change).
  const coloring = (settings?.treemap.coloring ?? "folder") as Coloring;
  const treemapAges = coloring === "age" && !(activeCompare && treemapByChange);
  const treemapData = useLive(
    () =>
      scan && tab === "map"
        ? (treemapAges ? Disk.TreemapAges(gen, focusId, mode) : Disk.Treemap(gen, focusId, mode)).then(
            (t) => t ?? undefined,
          )
        : null,
    [gen, focusId, mode, tab, showHidden, treemapAges],
    tick,
    1500,
    gen,
    paused,
  );
  const topFiles = useLive(
    () => (scan && tab === "files" ? Disk.TopFiles(gen, focusId, 1000, mode).then((f) => f ?? []) : null),
    [gen, focusId, mode, tab, showHidden],
    tick,
    2000,
    gen,
    paused,
  );
  const fileTypes = useLive(
    () => (scan && tab === "types" ? Disk.Extensions(gen, focusId, mode).then((e) => e ?? []) : null),
    [gen, focusId, mode, tab],
    tick,
    2000,
    gen,
    paused,
  );
  const grewMost = useLive(
    () =>
      scan && activeCompare && tab === "grew" ? Disk.GrewMost(gen, focusId, 1000, mode).then((g) => g ?? []) : null,
    [gen, focusId, mode, tab, activeCompare, showHidden],
    0,
    0,
    gen,
    paused,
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
      return Disk.Changes(gen, ids).then((changes) => {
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
    paused,
  );
  // Ignored matches and the staleness threshold change what the backend
  // returns: fetch again when they change.
  const confirmed = prefs.stored;
  const cleanupKey = confirmed
    ? `${confirmed.cleanup.staleMonths}|${(confirmed.cleanup.ignored ?? []).join("\n")}`
    : "";
  const age = useLive(
    () => (scan && tab === "age" ? Disk.Age(gen, focusId, mode) : null),
    [gen, focusId, mode, tab, showHidden, confirmed?.cleanup.staleMonths],
    tick,
    2000,
    gen,
    paused,
  );
  const cleanup = useLive(
    () => (scan && tab === "cleanup" ? Disk.Cleanup(gen, focusId, mode).then((g) => g ?? []) : null),
    [gen, focusId, mode, tab, cleanupKey],
    tick,
    2000,
    gen,
    paused,
  );
  // Patterns beyond the rules, worked out once the scan has finished. A
  // stale result is served while the backend works them out again; it
  // tells with scan:insights when the new one is ready.
  const [insightsReady, setInsightsReady] = useState(0);
  useEffect(
    () =>
      Events.On(ScanInsights, (ev) => {
        if (ev.data === gen) {
          setInsightsReady((n) => n + 1);
        }
      }),
    [gen],
  );
  // Also for the Patterns tab's count, once the scan has finished.
  const insights = useLive(
    () => (scan && (tab === "patterns" || tab === "cleanup" || !scanning) ? Disk.Insights(gen, focusId, mode) : null),
    [gen, focusId, mode, tab, cleanupKey, scanning, showHidden, insightsReady],
    tick,
    2000,
    gen,
    paused,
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
      Disk.Ancestors(g, id)
        .then((list) => {
          // The answer is about the scan that was shown when asked.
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
        Disk.Node(generation.current, focusId).catch(() => {
          setFocusId(top.parent);
        });
      }
      sel.without(gone, selectionAfterTrash(rows ?? [], top, gone));
      setTick((t) => t + 1);
    },
    [crumbs, rows, focusId, sel],
  );
  const origin = progress?.snapshot ?? scan?.snapshot ?? null;
  // Elevated with another administrator's account: the backend refuses the
  // trash (it would be that account's), so the trash actions go.
  const trashOff = startup?.foreignUser ? FOREIGN_TRASH : undefined;
  const fileActions = useFileActions({
    confirmSingleFile: settings?.fileActions.confirmSingleFile ?? true,
    generation: gen,
    rootId: scan?.rootId ?? 0,
    rootPath: scan?.rootPath ?? "",
    scanning,
    active,
    remote: !!origin?.remote,
    trashOff,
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
  const openMenuNow = (e: React.MouseEvent, id: number, extra?: MenuItem[]) => {
    fileActions.openMenu(e, id, { ids: sel.multi && sel.ids.has(id) ? sel.list() : undefined, extra });
  };
  // The handlers the tree and the treemap get stay the same from render to
  // render, so a progress update (4 a second while scanning) does not draw
  // them again; they call the current ones.
  const handlers = useRef({ openMenu: openMenuNow, trashFrom, menuItems: exporter.menuItems });
  useEffect(() => {
    handlers.current = { openMenu: openMenuNow, trashFrom, menuItems: exporter.menuItems };
  });
  const openMenu = useCallback((e: React.MouseEvent, id: number, extra?: MenuItem[]) => {
    handlers.current.openMenu(e, id, extra);
  }, []);
  const onTreeContextMenu = useCallback((e: React.MouseEvent, item: Item) => {
    if (item.change?.removed) {
      e.preventDefault(); // gone: nothing to act on
      return;
    }
    const h = handlers.current;
    h.openMenu(e, item.id, item.isDir && !item.more ? h.menuItems(item.id, item.name) : undefined);
  }, []);
  const onTreeTrash = useCallback((item: Item) => {
    if (!item.change?.removed) {
      handlers.current.trashFrom(item.id);
    }
  }, []);
  const onMapTrash = useCallback((id: number) => {
    handlers.current.trashFrom(id);
  }, []);
  // Keyboard use of the items of every view (tree, lists, results, treemap):
  // the ContextMenu key or Shift+F10 opens the item menu at the item, Ctrl+C
  // copies the selection's paths, Ctrl+O opens the item, Alt+Up (Cmd+Up)
  // goes up a folder, and Escape leaves a multi-selection.
  const keyActions = useRef({ sel, fileActions, parent: 0, openDir });
  useEffect(() => {
    keyActions.current = { sel, fileActions, parent: parentCrumbId, openDir };
  });
  // Picks a view as a click on its tab does (Alt+1 to Alt+9, the palette); set below.
  const pickView = useRef<(id: Tab) => void>(() => undefined);
  useEffect(() => {
    if (!active || !hasScan) {
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelector('[aria-modal="true"], [role="menu"]')) {
        return;
      }
      const target = e.target instanceof HTMLElement ? e.target : null;
      const panel = document.getElementById(`scan-panel-${tabKey}`);
      if (!target || !(panel?.contains(target) || target === document.body)) {
        return;
      }
      if (target.closest("input, textarea, select, [contenteditable='true']")) {
        return; // typing: the keys are the field's
      }
      const { sel: s, fileActions: fa, parent, openDir: up } = keyActions.current;
      const key = e.key.toLowerCase();
      const ctrl = modsOf(e).toggle;
      // The keys that act on items need the focus on a list of them.
      const inItems = !!target.closest("[role='tree'], [role='listbox'], [role='list'], [data-treemap]");
      if (isMenuKey(e)) {
        if (openMenuAtRow(target)) {
          e.preventDefault();
        }
      } else if (e.key === "Escape" && s.multi) {
        e.preventDefault();
        s.clear();
      } else if (ctrl && !e.shiftKey && !e.altKey && key === "c" && inItems) {
        if (window.getSelection()?.toString()) {
          return; // copying selected text
        }
        e.preventDefault();
        fa.copyPaths(s.multi ? s.list() : [s.cursor]);
      } else if (ctrl && !e.shiftKey && !e.altKey && key === "o" && inItems) {
        e.preventDefault();
        fa.open(s.cursor);
      } else if (e.key === "ArrowUp" && (isMac ? e.metaKey && !e.altKey : e.altKey && !e.ctrlKey) && !e.shiftKey) {
        if (parent) {
          e.preventDefault();
          up(parent);
        }
      } else if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && /^Digit[1-9]$/.test(e.code)) {
        // By the key's place, not its character: Option+1 types "¡" on macOS.
        const target = TABS[Number(e.code.slice(5)) - 1];
        if (target) {
          e.preventDefault();
          pickView.current(target.id);
        }
      } else if (e.key === "F6" && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault();
        const panel = document.getElementById(`scan-panel-${tabKey}`);
        const tree = panel?.querySelector<HTMLElement>("[role='tree']");
        const right = document.getElementById(`v${tabKey}-tabpanel`);
        const rightTarget =
          right?.querySelector<HTMLElement>("[data-treemap], [role='listbox'], input, button:not(:disabled)") ?? right;
        if (tree?.contains(document.activeElement)) {
          rightTarget?.focus();
        } else {
          tree?.focus();
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
    };
  }, [active, hasScan, tabKey]);

  const selectionInfo = useLive(
    () => (scan && sel.multi ? Disk.Selection(gen, sel.list()) : null),
    [gen, sel.ids],
    tick,
    1000,
    gen,
    paused,
  );

  // The search box is in the Search view. Going there from another view
  // (Ctrl+F, the toolbar's search field, a file type or an age) remembers
  // that view: clearing the search goes back to it.
  const [searchFrom, setSearchFrom] = useState<Tab | null>(null);
  const searchInputId = `${idPrefix}search-input`;
  const [focusSearch, setFocusSearch] = useState(0);
  const goSearch = useCallback(
    (q?: string) => {
      if (q !== undefined) {
        setQuery(q);
      }
      if (tab !== "search") {
        setSearchFrom(tab);
        setTab("search");
      }
      setFocusSearch((n) => n + 1);
    },
    [tab, setTab],
  );
  useEffect(() => {
    if (focusSearch === 0) {
      return;
    }
    const input = document.getElementById(searchInputId);
    if (input instanceof HTMLInputElement) {
      input.focus();
      input.select();
    }
  }, [focusSearch, searchInputId]);

  // Commands dispatched from the Command Palette or global F5/Ctrl+R.
  useEffect(() => {
    if (!active || !scan) {
      return;
    }
    const onCmd = (ev: Event) => {
      const cmd = (ev as CustomEvent<string>).detail;
      if (cmd === "rescan") {
        if (!scanning && !origin?.remote) {
          startScan(scan.rootPath);
        }
      } else if (cmd === "up") {
        const { parent, openDir: up } = keyActions.current;
        if (parent) {
          up(parent);
        }
      } else if (cmd.startsWith("view:")) {
        const id = cmd.slice(5) as Tab;
        if (TAB_IDS.includes(id)) {
          pickView.current(id);
        }
      }
    };
    window.addEventListener("moraina:cmd", onCmd);
    return () => {
      window.removeEventListener("moraina:cmd", onCmd);
    };
  }, [active, scan, scanning, origin, startScan]);
  /** Clearing the search: back to the view it was started from, if any. */
  const leaveSearch = () => {
    setQuery("");
    if (searchFrom) {
      const back = searchFrom;
      setSearchFrom(null);
      setTab(back);
      window.setTimeout(() => {
        document.getElementById(`${idPrefix}tab-${back}`)?.focus();
      }, 0);
    }
  };
  const chooseView = (id: Tab) => {
    setSearchFrom(null);
    setTab(id);
  };
  // A view picked by key or in the palette: as a click on its tab, so a
  // later Escape in the search does not go back to a view left long ago;
  // Search as Ctrl+F (back to the view shown, the box focused).
  useEffect(() => {
    pickView.current = (id) => {
      if (id === "search") {
        goSearch();
      } else {
        chooseView(id);
      }
    };
  });
  // Ctrl+F (Cmd+F) goes to the search box of the tab shown.
  const ctrlF = useRef(goSearch);
  useEffect(() => {
    ctrlF.current = goSearch;
  });
  useEffect(() => {
    if (!active || !hasScan) {
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      if ((e.key === "f" || e.key === "F") && modsOf(e).toggle && !e.altKey && !e.shiftKey) {
        if (document.querySelector('[aria-modal="true"]')) {
          return;
        }
        e.preventDefault();
        ctrlF.current();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
    };
  }, [active, hasScan]);
  /**
   * Empties folders that must themselves stay (temp folders, the Recycle
   * Bin): their children go through the same confirmation as any trash.
   */
  const emptyContents = useCallback(
    (ids: number[]) => {
      Disk.Contents(gen, ids).then(
        (kids) => {
          if (gen !== generation.current || !mounted.current) {
            return; // rescanned or closed meanwhile: the IDs are outdated
          }
          if (!kids || kids.length === 0) {
            setError("Nothing to move: the folder is empty, or everything in it is too recent to remove.");
            return;
          }
          trash(kids);
        },
        (e: unknown) => {
          if (gen === generation.current && mounted.current) {
            setError(errorText(e));
          }
        },
      );
    },
    [gen, trash],
  );

  // Dragging the splitter: the pointer is captured, so the drag goes on
  // outside the window and ends with the button (or a lost capture).
  const drag = useRef<{ x: number; width: number } | null>(null);
  const onSplitDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) {
      return;
    }
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    drag.current = { x: e.clientX, width: leftWidth };
    setResizing(true);
  };
  const onSplitMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (d) {
      const width = window.innerWidth;
      setLeftFraction(clampLeft(d.width + e.clientX - d.x, width) / width);
    }
  };
  const onSplitEnd = () => {
    if (drag.current) {
      drag.current = null;
      setResizing(false);
      saveSplit(leftWidth / windowWidth);
    }
  };

  const resizeByKey = (e: React.KeyboardEvent) => {
    const step = e.key === "ArrowLeft" ? -24 : e.key === "ArrowRight" ? 24 : 0;
    if (step) {
      e.preventDefault();
      const f = clampLeft(leftWidth + step, windowWidth) / windowWidth;
      setLeftFraction(f);
      saveSplit(f);
    }
  };

  const parentCrumb = crumbs && crumbs.length > 1 ? crumbs[crumbs.length - 2] : null;
  const parentCrumbId = parentCrumb?.id ?? 0;
  // Search and Duplicates can look beyond the folder the breadcrumbs show.
  const scopeSwitch =
    tab === "search"
      ? { label: "Search scope", verb: "Search", inFolder: searchInFolder, set: setSearchInFolder, disabled: false }
      : tab === "dupes"
        ? {
            label: "Duplicates scope",
            verb: "Find duplicates in",
            inFolder: dupesInFolder,
            set: setDupesInFolder,
            disabled: dupesRunning,
          }
        : null;
  // How many patterns were found (the Patterns tab's badge); "…" while working them out.
  const patternCount = insights?.pending ? null : (insights?.result?.groups ?? []).reduce((sum, g) => sum + g.count, 0);
  const tabs = baseTabs.map((t) =>
    t.id === "patterns" && insights
      ? {
          ...t,
          badge: (
            <span
              className="tabular min-w-5 rounded-full bg-sunken px-1.5 text-center text-[11px] leading-[18px] font-semibold text-fg-muted"
              aria-label={patternCount === null ? "(being worked out)" : `(${patternCount} found)`}
            >
              {patternCount === null ? "…" : formatCount(patternCount)}
            </span>
          ),
        }
      : t,
  );

  // "Don't show again": hidden at once, with a note to undo it.
  const [ignoredNote, setIgnoredNote] = useState<{ paths: string[]; seq: number } | null>(null);
  const ignoreMatch = useCallback(
    (paths: string[]) => {
      void updateSettings((s) => ({
        ...s,
        cleanup: { ...s.cleanup, ignored: [...(s.cleanup.ignored ?? []), ...paths] },
      }));
      setIgnoredNote((prev) => ({ paths, seq: (prev?.seq ?? 0) + 1 }));
    },
    [updateSettings],
  );
  const unignore = (paths: string[]) => {
    const gone = new Set(paths);
    void updateSettings((s) => ({
      ...s,
      cleanup: { ...s.cleanup, ignored: (s.cleanup.ignored ?? []).filter((x) => !gone.has(x)) },
    }));
  };

  // Tell the tab strip what this tab shows.
  const memory = progress?.memory ?? 0;
  const bytes = progress?.bytes ?? 0;
  const done = !!progress?.done;
  const cancelled = !!progress?.cancelled;
  const rootPath = scan?.rootPath ?? "";
  const takenAt = origin?.takenAt ?? startedAt;
  useEffect(() => {
    onState(tabKey, {
      generation: gen,
      rootPath,
      starting,
      scanning,
      done,
      cancelled,
      snapshot: origin,
      memory,
      bytes,
      takenAt,
    });
  }, [onState, tabKey, gen, rootPath, starting, scanning, done, cancelled, origin, memory, bytes, takenAt]);

  const { sameRoot } = p;
  const otherTabs = scan
    ? p.otherTabs.filter((t) => t.generation !== scan.generation && sameRoot(t.rootPath, scan.rootPath))
    : [];
  // What the title bar has room for beside the tabs (lib/window.ts).
  const room = toolbarRoom(windowWidth, p.openTabs ?? 1);
  const actionLabels = room >= ROOM_ACTION_LABELS;
  const scanControls = (
    <>
      {scan &&
        (scanning ? (
          <Button
            onClick={() => {
              void Disk.CancelScan(gen);
            }}
            icon={<Square className="size-3.5 fill-current" />}
            label="Stop"
            title="Stop scanning (keeps what was read)"
          />
        ) : (
          !origin?.remote && (
            <Button
              onClick={() => {
                startScan(scan.rootPath);
              }}
              icon={<RefreshCw className="size-3.5" />}
              label="Rescan"
              compact={!actionLabels}
              title="Scan this folder again"
            />
          )
        ))}
      <ScanMenu
        compact={!actionLabels}
        generation={gen}
        hasScan={!!scan}
        finished={!!scan && !scanning}
        comparing={!!activeCompare}
        onOpenFile={pickAndOpenScan}
        recentScans={p.recentScans}
        onOpenRecent={onOpenInNewTab}
        onSave={saveScan}
        onCompare={compareWith}
        onCompareFile={pickAndCompare}
        openTabs={otherTabs}
        onCompareTab={compareWithTab}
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
    </>
  );

  // The tab's location (the path of the focused folder, its size) and its
  // own actions. In the app they are part of the title bar (Toolbar in
  // Chrome.tsx), shown there for the tab shown only; on its own (tests) the
  // view draws them in a bar of its own.
  const location = (scan ?? starting) && (
    <div role="group" aria-label="This tab" className="flex h-full min-w-0 flex-1 items-center gap-1">
      {scan ? (
        <>
          <div className="flex h-7 min-w-0 flex-1 items-center gap-0.5 rounded-lg bg-sunken/70 pr-1 ring-1 ring-line/60 dark:bg-white/[0.04]">
            <button
              className="flex size-7 shrink-0 items-center justify-center rounded-lg text-fg-muted focus-ring enabled:hover:bg-hover enabled:hover:text-fg enabled:active:bg-pressed disabled:cursor-not-allowed disabled:opacity-35"
              disabled={!parentCrumb}
              title={
                parentCrumb ? `Up one level (${isMac ? "⌘↑" : "Alt+↑"})` : "Up one level (this is the scanned folder)"
              }
              aria-label="Up one level"
              onClick={() => {
                if (parentCrumb) {
                  openDir(parentCrumb.id);
                }
              }}
            >
              <ArrowUp className="size-4" />
            </button>
            <Breadcrumbs
              key={focusId}
              crumbs={crumbs ?? []}
              onOpen={openDir}
              scope={scopeSwitch ? (scopeSwitch.inFolder ? "folder" : "scan") : undefined}
            />
            {focus && room >= ROOM_FOCUS_SIZE && (
              <div
                className="tabular shrink-0 pr-1.5 pl-1 text-right text-[12px] whitespace-nowrap text-fg-subtle"
                title={`${formatCount(focus.files)} files · ${formatCount(focus.dirs)} folders`}
              >
                <span className="font-semibold text-fg-muted">{formatBytes(sizeOf(focus, mode))}</span>
              </div>
            )}
          </div>
          {scopeSwitch &&
            (focusId === scan.rootId ? (
              <span
                className="shrink-0 rounded-md bg-sunken px-2 py-0.5 text-[11px] font-medium text-fg-muted"
                title={`${scopeSwitch.verb} the whole scan`}
              >
                Whole scan
              </span>
            ) : (
              <Segmented
                label={scopeSwitch.label}
                size="sm"
                disabled={scopeSwitch.disabled}
                value={scopeSwitch.inFolder ? "folder" : "scan"}
                options={[
                  ["scan", "Whole scan", `${scopeSwitch.verb} the whole scan`],
                  [
                    "folder",
                    <span key="f" className="inline-block max-w-28 truncate align-bottom">
                      In <Name text={crumbs?.[crumbs.length - 1]?.name ?? ""} />
                    </span>,
                    `${scopeSwitch.verb} only the folder the breadcrumbs show`,
                  ],
                ]}
                onChange={(v) => {
                  scopeSwitch.set(v === "folder");
                }}
              />
            ))}
        </>
      ) : (
        <div className="min-w-0 flex-1 truncate px-1.5 text-[12px] text-fg-subtle" title={displayName(starting ?? "")}>
          Opening <Name text={starting ?? ""} />…
        </div>
      )}
      <div className="flex shrink-0 items-center gap-0.5">
        {scanControls}
        {scan && (
          <button
            aria-pressed={tab === "search"}
            aria-label={actionLabels ? undefined : "Search"}
            aria-keyshortcuts={isMac ? "Meta+F" : "Control+F"}
            className={`inline-flex h-7 shrink-0 items-center gap-1.5 rounded-lg text-[12px] font-medium focus-ring transition-colors ${
              actionLabels ? "px-2.5" : "px-2"
            } ${
              tab === "search"
                ? "bg-select text-accent-text"
                : "text-fg-muted hover:bg-hover hover:text-fg active:bg-pressed"
            }`}
            title={`Search this scan (${isMac ? "⌘F" : "Ctrl+F"})`}
            onClick={() => {
              goSearch();
            }}
          >
            <SearchIcon className="size-4 shrink-0" />
            {actionLabels && <span>Search</span>}
          </button>
        )}
      </div>
    </div>
  );

  return (
    <>
      {location &&
        (p.barSlot === undefined ? (
          <div className="flex h-10 shrink-0 items-center border-b border-line/80 bg-canvas px-2.5">{location}</div>
        ) : (
          active && p.barSlot && createPortal(location, p.barSlot)
        ))}
      <ProgressLine active={scanning || !!starting || comparing} />
      {scan && origin && !activeCompare && (
        <SnapshotBanner
          origin={origin}
          onRescan={() => {
            rescanAndCompare(scan.rootPath, origin.file);
          }}
        />
      )}
      {activeCompare && <CompareBar info={activeCompare} mode={mode} onStop={stopCompare} />}
      {startup?.foreignUser && !foreignDismissed && (
        <div
          role="status"
          className="flex shrink-0 items-center gap-2 border-b border-warn/40 bg-warn/10 px-3 py-1.5 text-[12px] text-fg"
        >
          <ShieldAlert className="size-4 shrink-0 text-warn-text" />
          <span className="min-w-0 flex-1">
            <span className="font-medium">Running as another administrator account: Move to {TRASH_NAME} is off.</span>{" "}
            <span className="opacity-80">Items would go to that account&apos;s {TRASH_NAME}, not yours.</span>
          </span>
          <button
            className="flex size-6 shrink-0 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg"
            title="Dismiss until Moraina restarts"
            aria-label="Dismiss"
            onClick={() => {
              sessionStorage.setItem(FOREIGN_DISMISSED, "1");
              setForeignDismissed(true);
            }}
          >
            <X className="size-3.5" />
          </button>
        </div>
      )}
      <ElevationBanner
        key={scan?.generation ?? 0}
        startup={startup}
        progress={scan && !origin ? progress : null}
        rootPath={scan?.rootPath ?? null}
        offer={settings?.elevation.offer !== ElevationOffer.ElevationNever}
        otherTabs={Math.max(0, p.tabCount - 1)}
        onRescan={() => {
          if (scan) {
            startScan(scan.rootPath);
          }
        }}
      />

      {!scan ? (
        <div className="min-h-0 flex-1">
          {!startup || starting ? (
            <Opening path={starting} />
          ) : (
            <Welcome
              volumes={p.volumes}
              onScan={startScan}
              onRefresh={p.onRefreshVolumes}
              onPickFolder={pickFolder}
              recent={<RecentScansSection scans={p.recentScans} onOpen={onOpenInNewTab} onOpenFile={pickAndOpenScan} />}
              volumeExtra={(v) => <Sparkline samples={p.histories.get(v.path)} />}
              knownHealth={p.knownHealth}
              onHealth={p.onHealth}
              drivesAction={
                <>
                  <button
                    onClick={() => {
                      p.onHealth("");
                    }}
                    title="What each drive says about itself: temperature, wear, errors"
                    className="inline-flex h-6 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
                  >
                    <HeartPulse className="size-3.5" /> Drive health
                  </button>
                  <button
                    onClick={() => {
                      p.onHistory(p.volumes.find((v) => v.available)?.path ?? "");
                    }}
                    className="inline-flex h-6 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
                  >
                    <LineChart className="size-3.5" /> Free space over time
                  </button>
                </>
              }
            />
          )}
        </div>
      ) : (
        <div className="flex min-h-0 flex-1">
          <section
            aria-label="Folders"
            className="min-w-0 shrink-0 overflow-hidden bg-surface"
            style={{ width: leftWidth }}
          >
            <TreeView
              rows={rows ?? []}
              rules={rules}
              mode={mode}
              units={units}
              selectedId={selectedId}
              hoveredId={hoveredId}
              onHover={setHoveredId}
              sel={sel}
              scrollRequest={scrollRequest}
              onSelect={selectRow}
              onToggle={toggle}
              onContextMenu={onTreeContextMenu}
              onTrash={onTreeTrash}
              comparing={!!activeCompare}
              sortByChange={sortByChange}
              onSortByChange={setSortByChange}
              dense={dense}
              flash={flash}
              columns={treeColumns}
              onColumnsChange={setTreeColumns}
              sortKey={sortKey}
              onSortKey={setChosenSort}
              fetchOwners={fetchOwners}
              ownerKey={gen}
            />
          </section>
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize panels"
            aria-valuenow={Math.round((leftWidth / windowWidth) * 100)}
            tabIndex={0}
            title="Drag to resize, double-click to split evenly"
            className={`relative z-10 w-px shrink-0 cursor-col-resize transition-colors outline-none before:absolute before:inset-y-0 before:-right-1 before:-left-1 before:content-[''] hover:bg-accent focus-visible:bg-accent focus-visible:shadow-[0_0_0_1px_var(--color-accent)] ${
              resizing ? "bg-accent shadow-[0_0_0_1px_var(--color-accent)]" : "bg-line"
            }`}
            onPointerDown={onSplitDown}
            onPointerMove={onSplitMove}
            onPointerUp={onSplitEnd}
            onLostPointerCapture={onSplitEnd}
            onDoubleClick={() => {
              setLeftFraction(0.5);
              saveSplit(0.5);
            }}
            onKeyDown={resizeByKey}
          />
          <section aria-label="Details" className="@container flex min-w-80 flex-1 flex-col bg-surface">
            <ViewTabs tabs={tabs} active={tab} onChoose={chooseView} idPrefix={idPrefix} />
            <motion.div
              key={tab}
              id={`${idPrefix}tabpanel`}
              role="tabpanel"
              aria-labelledby={`${idPrefix}tab-${tab}`}
              initial={{ opacity: 0.72, y: 3 }}
              animate={{ opacity: 1, y: 0 }}
              transition={PANEL_TRANSITION}
              className="min-h-0 flex-1"
            >
              {tab === "map" && (
                <Treemap
                  data={treemapData}
                  selectedId={selectedId}
                  selection={sel.ids}
                  hoveredId={hoveredId}
                  onHover={setHoveredId}
                  onSelect={reveal}
                  onOpen={openDir}
                  onContextMenu={openMenu}
                  onTrash={onMapTrash}
                  changes={activeCompare && treemapByChange ? treemapChanges : null}
                  mode={mode}
                  units={units}
                  coloring={coloring}
                  onColoring={setColoring}
                  byChange={activeCompare ? { on: treemapByChange, onChange: setTreemapByChange } : undefined}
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
              {tab === "types" && <FileTypes stats={fileTypes} mode={mode} onSearch={goSearch} />}
              {tab === "age" && (
                <Age
                  report={age ?? undefined}
                  mode={mode}
                  rootPath={scan.rootPath}
                  sel={sel}
                  staleMonths={settings?.cleanup.staleMonths ?? 6}
                  onSearch={goSearch}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                  onTrash={trashFrom}
                  onOpen={openDir}
                />
              )}
              {tab === "search" && (
                <Search
                  generation={gen}
                  rootId={scan.rootId}
                  rootPath={scan.rootPath}
                  focusId={focusId}
                  inFolder={searchInFolder && focusId !== scan.rootId}
                  mode={mode}
                  showHidden={showHidden}
                  tick={tick}
                  query={query}
                  onQuery={setQuery}
                  onLeave={leaveSearch}
                  inputId={searchInputId}
                  rules={rules}
                  sel={sel}
                  onOpen={reveal}
                  onContextMenu={openMenu}
                  onTrash={trashFrom}
                  resultsId={`${idPrefix}search-results`}
                  paused={paused}
                />
              )}
              {tab === "grew" && (
                <GrewMost
                  items={grewMost}
                  mode={mode}
                  rootPath={scan.rootPath}
                  sel={sel}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                  onTrash={trashFrom}
                  onOpen={openDir}
                  dense={dense}
                />
              )}
              {tab === "dupes" && (
                <Duplicates
                  key={gen}
                  generation={gen}
                  rootId={scan.rootId}
                  rootPath={scan.rootPath}
                  focusId={focusId}
                  focusName={displayName(crumbs?.[crumbs.length - 1]?.name ?? "")}
                  inFolder={dupesInFolder && focusId !== scan.rootId}
                  onRunning={setDupesRunning}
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
              {tab === "diskmap" && (
                <DiskMap
                  key={gen}
                  generation={gen}
                  rootId={scan.rootId}
                  rootPath={scan.rootPath}
                  active={active}
                  scanning={scanning}
                  tick={tick}
                  sel={sel}
                  canElevate={
                    startup?.elevation === Elevation.KindAdmin &&
                    !startup.elevated &&
                    settings?.elevation.offer !== ElevationOffer.ElevationNever
                  }
                  onHealth={p.onHealth}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                  onError={setError}
                />
              )}
              {tab === "patterns" && (
                <Patterns
                  info={insights ?? undefined}
                  mode={mode}
                  rootPath={scan.rootPath}
                  scanning={scanning}
                  trashOff={trashOff}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                  onTrash={trash}
                  onError={setError}
                  onIgnore={ignoreMatch}
                  sel={sel}
                  onOpen={openDir}
                />
              )}
              {tab === "cleanup" && (
                <Cleanup
                  groups={cleanup}
                  patterns={insights ? patternCount : undefined}
                  onShowPatterns={() => {
                    chooseView("patterns");
                  }}
                  mode={mode}
                  rootPath={scan.rootPath}
                  sel={sel}
                  scanning={scanning}
                  trashOff={trashOff}
                  onSelect={reveal}
                  onContextMenu={openMenu}
                  onTrash={trash}
                  onEmpty={emptyContents}
                  onError={setError}
                  onIgnore={ignoreMatch}
                  staleMonths={settings?.cleanup.staleMonths ?? 6}
                />
              )}
            </motion.div>
          </section>
        </div>
      )}
      <AnimatePresence>
        {scan && sel.multi && (
          <SelectionBar
            key="selection-bar"
            count={sel.ids.size}
            info={selectionInfo ?? undefined}
            mode={mode}
            scanning={scanning}
            remote={!!origin?.remote}
            preparing={fileActions.preparing}
            trashOff={trashOff}
            onTrash={() => {
              trash(sel.list());
            }}
            onCopyPaths={() => {
              fileActions.copyPaths(sel.list());
            }}
            onReveal={() => {
              // The item the keyboard is on, else the first selected.
              const target = sel.ids.has(sel.cursor) ? sel.cursor : sel.list()[0];
              if (target !== undefined) {
                fileActions.reveal(target);
              }
            }}
            onClear={sel.clear}
          />
        )}
      </AnimatePresence>
      <StatusBar
        progress={scan ? progress : null}
        mode={mode}
        error={error}
        badge={startup?.elevated ? (startup.platform === "windows" ? "Administrator" : "root") : null}
        live={live}
        onStopWatching={() => {
          Disk.StopWatching(gen).catch((e: unknown) => {
            setError(errorText(e));
          });
        }}
        onDismissError={() => {
          setError(null);
        }}
        onOpenLiveSettings={
          p.onOpenSettings
            ? () => {
                p.onOpenSettings?.("scan");
              }
            : undefined
        }
        onRescan={
          scan && !scanning && !origin?.remote
            ? () => {
                startScan(scan.rootPath);
              }
            : undefined
        }
        onShowErrors={
          scan
            ? () => {
                goSearch("is:error");
              }
            : undefined
        }
      />
      {fileActions.element}
      <AnimatePresence>
        {ignoredNote && active && (
          <Toast
            key={ignoredNote.seq}
            message={
              ignoredNote.paths.length === 1
                ? "Hidden from Cleanup and Patterns (Settings › Cleanup lists it)."
                : `${formatCount(ignoredNote.paths.length)} items hidden from Cleanup and Patterns.`
            }
            action={{
              label: "Undo",
              onClick: () => {
                unignore(ignoredNote.paths);
              },
            }}
            onDone={() => {
              setIgnoredNote(null);
            }}
          />
        )}
      </AnimatePresence>
      <div role="status" className="sr-only">
        {active && scan && progress?.done
          ? `${progress.cancelled ? "Scan stopped" : "Scan finished"}: ${formatCount(progress.files)} files, ${formatBytes(mode === "alloc" ? progress.alloc : progress.bytes)}.`
          : ""}
      </div>
      {exporter.element}
    </>
  );
});
