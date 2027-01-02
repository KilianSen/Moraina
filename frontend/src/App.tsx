import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { AnimatePresence } from "motion/react";
import { FolderDown } from "lucide-react";
import {
  AppLaunch,
  Disk,
  Elevation,
  type Mode,
  type StartupInfo,
  type Volume,
  WindowFilesDropped,
  isMac,
  volumeName,
} from "./lib/api";
import { formatBytes } from "./lib/format";
import { Toolbar } from "./components/Chrome";
import { type ScanRequest, ScanView, type TabState } from "./components/ScanView";
import { type TabItem, TabStrip } from "./components/TabStrip";
import { SettingsSheet, type SectionId } from "./components/Settings";
import { UpdateBadge, UpdateBanner } from "./components/UpdateBanner";
import { updateNotice, useUpdateStatus } from "./lib/updates";
import { ShortcutsDialog } from "./components/ShortcutsDialog";
import { CommandPalette } from "./components/CommandPalette";
import { ElevationOffer, SizeMode, Theme, modeOf, useSettingsState } from "./lib/settings";
import { baseName, formatTaken, isSnapshotPath, useRecentScans } from "./lib/snapshots";
import { HistorySheet } from "./components/History";
import { type ElevateOffer, HealthSheet } from "./components/DriveHealth";
import { NoticeDialog } from "./components/ContextMenu";
import { displayName } from "./lib/display";
import { errorText } from "./lib/errors";
import { NoteAnnouncer } from "./components/NoteAnnouncer";
import { SPARK_DAYS, useHistories } from "./lib/history";
import { useKnownHealth } from "./lib/knownHealth";

/** A tab: its key, and what it was last asked to show. */
interface TabEntry {
  key: number;
  request: ScanRequest | null;
}

/** Whether two states would show the same in the tab strip (and the other tabs' menus). */
function sameState(a: TabState, b: TabState): boolean {
  return (
    a.generation === b.generation &&
    a.rootPath === b.rootPath &&
    a.starting === b.starting &&
    a.scanning === b.scanning &&
    a.done === b.done &&
    a.cancelled === b.cancelled &&
    a.snapshot?.file === b.snapshot?.file &&
    a.snapshot?.remote === b.snapshot?.remote &&
    a.memory === b.memory &&
    a.bytes === b.bytes &&
    a.takenAt === b.takenAt
  );
}

/** Counts requests, so asking for the same path twice still scans again. */
let requestSeq = 0;
const makeRequest = (kind: ScanRequest["kind"], path: string): ScanRequest => ({ seq: ++requestSeq, kind, path });

/** The folder a tab shows, or is about to show; "" for an empty tab. */
const pathOf = (st: TabState | undefined) => (st && st.rootPath !== "" ? st.rootPath : (st?.starting ?? ""));

/** A path without trailing separators, for comparing folders ("C:\" and "C:"). */
const trimPath = (p: string) => p.replace(/[\\/]+$/, "");

/** How many dropped items are opened at once, each in a tab. */
const MAX_DROPPED = 8;

/**
 * What a dropped item is: a saved scan to open, a folder to scan, another
 * file, or why it could not be told.
 */
function droppedKind(path: string): Promise<"open" | "scan" | "file" | { error: string }> {
  if (isSnapshotPath(path)) {
    return Promise.resolve("open");
  }
  return Disk.IsDir(path).then(
    (dir) => (dir ? "scan" : "file"),
    (e: unknown) => ({ error: `“${displayName(baseName(path))}” could not be opened: ${errorText(e)}` }),
  );
}

export default function App() {
  // Where the tab shown puts its location and actions: in the title bar (Toolbar).
  const [barSlot, setBarSlot] = useState<HTMLElement | null>(null);
  const [volumes, setVolumes] = useState<Volume[]>([]);
  const [recentScans] = useRecentScans(6);
  // The settings (Settings.tsx); the size mode is one of them, so the
  // toolbar switch is remembered there.
  const {
    settings,
    stored,
    update: updateSettings,
    reset: resetSettings,
    error: settingsError,
    reload: reloadSettings,
  } = useSettingsState();
  const prefs = useMemo(
    () => ({
      settings,
      stored,
      update: updateSettings,
      reset: resetSettings,
      error: settingsError,
      reload: reloadSettings,
    }),
    [settings, stored, updateSettings, resetSettings, settingsError, reloadSettings],
  );
  const [settingsOpen, setSettingsOpen] = useState(false);
  // The settings section to open with (the history's "Turn it on").
  const [settingsSection, setSettingsSection] = useState<SectionId | undefined>();
  const updateStatus = useUpdateStatus();
  // A new version: a badge on the Settings button instead of a banner.
  const notice = updateNotice(updateStatus);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const onOpenSettings = useCallback((section: SectionId) => {
    setSettingsSection(section);
    setSettingsOpen(true);
  }, []);
  // "Free space over time" (History.tsx), open for a drive.
  const [historyFor, setHistoryFor] = useState<string | null>(null);
  // "Drive health" (DriveHealth.tsx), open at a drive's health ID ("" for none).
  const [healthFor, setHealthFor] = useState<string | null>(null);
  // The drive health verdicts known, for the drive lists' marks: never a
  // reading of their own (lib/knownHealth.ts).
  const { known: knownHealth, refresh: refreshHealth } = useKnownHealth(settings?.integration.health);
  const mode = modeOf(settings);
  const setMode = useCallback(
    (m: Mode) => {
      void updateSettings((s) => ({
        ...s,
        display: { ...s.display, sizeMode: m === "alloc" ? SizeMode.SizeOnDisk : SizeMode.SizeLogical },
      }));
    },
    [updateSettings],
  );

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

  // How the app was started: what to show at once (--scan, --open, the last
  // session's tabs), and whether it runs as administrator. Until known, the
  // welcome screen is not shown.
  const [startup, setStartup] = useState<StartupInfo | null>(null);
  const caseSensitive = startup?.platform === "linux";
  const sameRoot = useCallback(
    (a: string, b: string) =>
      caseSensitive ? trimPath(a) === trimPath(b) : trimPath(a).toLowerCase() === trimPath(b).toLowerCase(),
    [caseSensitive],
  );

  // The tabs. Each one's view (ScanView) keeps its own scan and UI state.
  const nextKey = useRef(1);
  const [tabs, setTabs] = useState<TabEntry[]>([{ key: 0, request: null }]);
  const [activeKey, setActiveKey] = useState(0);
  const [states, setStates] = useState<ReadonlyMap<number, TabState>>(() => new Map());
  // The current values for event handlers (launches, shortcuts).
  const current = useRef({ tabs, activeKey, states });
  useEffect(() => {
    current.current = { tabs, activeKey, states };
  }, [tabs, activeKey, states]);

  const onState = useCallback((key: number, st: TabState | null) => {
    setStates((prev) => {
      const old = prev.get(key);
      if (st && old && sameState(old, st)) {
        return prev;
      }
      const next = new Map(prev);
      if (st) {
        next.set(key, st);
      } else {
        next.delete(key);
      }
      return next;
    });
  }, []);

  // Where focus goes once the tab shown changes by closing, switching or
  // opening tabs (see the effect below); null: it stays where it is.
  const focusAfterClose = useRef<"strip" | "panel" | null>(null);

  /** Opens a tab, empty (the welcome screen) or for a request, and shows it. */
  const newTab = useCallback((request: ScanRequest | null) => {
    // Focus in the tab shown would be lost (it goes inert): into the new tab
    // instead. Focus anywhere else (the strip, nowhere) is left alone.
    const panel = document.getElementById(`scan-panel-${current.current.activeKey}`);
    if (panel?.contains(document.activeElement)) {
      focusAfterClose.current = "panel";
    }
    const key = nextKey.current++;
    const next = [...current.current.tabs, { key, request }];
    current.current = { ...current.current, tabs: next, activeKey: key };
    setTabs(next);
    setActiveKey(key);
  }, []);

  const selectTab = useCallback((key: number) => {
    if (key !== current.current.activeKey) {
      // Focus in the tab left behind would be lost (it goes inert): into the
      // tab shown next instead (Ctrl+Tab, a tab picked in the palette).
      focusAfterClose.current = document.activeElement?.closest("[data-tab-strip]") ? "strip" : "panel";
    }
    current.current = { ...current.current, activeKey: key };
    setActiveKey(key);
  }, []);

  /** Shows a request in the tab shown, replacing its scan. */
  const showHere = useCallback((request: ScanRequest) => {
    const key = current.current.activeKey;
    const next = current.current.tabs.map((t) => (t.key === key ? { ...t, request } : t));
    current.current = { ...current.current, tabs: next };
    setTabs(next);
  }, []);

  /**
   * Shows a folder or saved scan handed over from outside (a second launch,
   * the tray menu, a dropped file) or picked from the recent scans: in the tab
   * that already shows it, in the tab shown if that is empty, else in a new tab
   * (always a new one with `here` false: the next of several dropped items).
   */
  const showSomewhere = useCallback(
    (kind: ScanRequest["kind"], path: string, here = true) => {
      const { tabs: list, activeKey: active, states: st } = current.current;
      const existing = list.find((t) => {
        const s = st.get(t.key);
        if (!s) {
          return false;
        }
        if (kind === "open") {
          return s.snapshot?.file === path || s.starting === path;
        }
        return !s.snapshot && ((s.rootPath && sameRoot(s.rootPath, path)) || s.starting === path);
      });
      if (existing) {
        selectTab(existing.key);
        return;
      }
      const shown = st.get(active);
      const request = makeRequest(kind, path);
      if (here && (!shown || (!shown.generation && !shown.starting))) {
        showHere(request);
      } else {
        newTab(request);
      }
    },
    [sameRoot, selectTab, showHere, newTab],
  );

  // Where focus goes once a tab is closed, switched to or opened while focus
  // was in the tab left behind (and only then, not when a scan starts or a
  // drop opens a tab with focus elsewhere): the strip, if it was there, else
  // the content of the tab shown next.
  useEffect(() => {
    const where = focusAfterClose.current;
    focusAfterClose.current = null;
    const focused = document.activeElement;
    if (!where || (focused && focused !== document.body && focused.isConnected && !focused.closest("[inert]"))) {
      return; // focus is still somewhere useful
    }
    const tab = document.getElementById(`scan-tab-${activeKey}`);
    const panel = document.getElementById(`scan-panel-${activeKey}`);
    const content =
      panel?.querySelector<HTMLElement>("[role='tree']") ?? panel?.querySelector<HTMLElement>("button:not(:disabled)");
    (where === "strip" ? (tab ?? content) : (content ?? tab))?.focus();
  }, [tabs, activeKey]);

  /** Closes a tab (and its scan); the last tab gives way to an empty one. */
  const closeTab = useCallback((key: number) => {
    const { tabs: list, activeKey: active } = current.current;
    const i = list.findIndex((t) => t.key === key);
    if (i < 0) {
      return;
    }
    focusAfterClose.current = document.activeElement?.closest("[data-tab-strip]") ? "strip" : "panel";
    let rest = list.filter((t) => t.key !== key);
    if (rest.length === 0) {
      rest = [{ key: nextKey.current++, request: null }];
    }
    let nextActive = active;
    if (key === active) {
      nextActive = (rest[Math.min(i, rest.length - 1)] ?? rest[0])?.key ?? 0;
    }
    current.current = { ...current.current, tabs: rest, activeKey: nextActive };
    setTabs(rest);
    setActiveKey(nextActive);
    setStates((prev) => {
      const next = new Map(prev);
      next.delete(key);
      return next;
    });
  }, []);

  const cycleTab = useCallback(
    (step: number) => {
      const { tabs: list, activeKey: active } = current.current;
      const i = list.findIndex((t) => t.key === active);
      const next = list[(i + step + list.length) % list.length];
      if (next) {
        selectTab(next.key);
      }
    },
    [selectTab],
  );

  useEffect(() => {
    let live = true;
    Disk.Startup()
      .then((info) => {
        if (!live) {
          return;
        }
        setStartup(info);
        const session = info.session ?? [];
        const launchTabs = info.tabs ?? [];
        if (launchTabs.length > 1) {
          // An elevated instance: the tabs of the window it replaced, the
          // empty ones too. Or several files opened with Moraina at once.
          const opened = launchTabs.map((t) => ({
            key: nextKey.current++,
            request: t.kind === "new" ? null : makeRequest(t.kind === "open" ? "open" : "scan", t.path),
          }));
          const shown = (opened[info.activeTab] ?? opened[0])?.key ?? 0;
          current.current = { ...current.current, tabs: opened, activeKey: shown };
          setTabs(opened);
          setActiveKey(shown);
        } else if (info.openPath) {
          showHere(makeRequest("open", info.openPath));
        } else if (session.length > 0) {
          const restored = session.map((file) => ({ key: nextKey.current++, request: makeRequest("open", file) }));
          const first = restored[0]?.key ?? 0;
          current.current = { ...current.current, tabs: restored, activeKey: first };
          setTabs(restored);
          setActiveKey(first);
        } else if (info.scanPath) {
          showHere(makeRequest("scan", info.scanPath));
        }
      })
      .catch((e: unknown) => {
        console.error(e);
        setStartup({
          scanPath: "",
          session: [],
          activeTab: 0,
          elevated: false,
          elevation: Elevation.KindNone,
          adminUser: false,
          foreignUser: false,
          platform: "",
        });
      });
    return () => {
      live = false;
    };
  }, [showHere]);

  // A folder or saved scan handed over by a second launch (the context
  // menu entry), the tray menu or a low-space notification (integration.go).
  useEffect(
    () =>
      Events.On(AppLaunch, (ev) => {
        const { scanPath, openPath } = ev.data;
        if (openPath) {
          showSomewhere("open", openPath);
        } else if (scanPath) {
          showSomewhere("scan", scanPath);
        }
      }),
    [showSomewhere],
  );

  // Files dropped onto the window: each saved scan opens, each folder is
  // scanned, in a tab of its own (the first in the tab shown, if empty).
  const [dropError, setDropError] = useState<string | null>(null);
  useEffect(
    () =>
      Events.On(WindowFilesDropped, (ev) => {
        const all = [...new Set(ev.data ?? [])];
        if (all.length === 0) {
          return;
        }
        setDropError(null);
        const paths = all.slice(0, MAX_DROPPED);
        void Promise.all(paths.map((p) => droppedKind(p))).then((kinds) => {
          const problems: string[] = [];
          let shown = 0;
          kinds.forEach((k, i) => {
            const path = paths[i] ?? "";
            if (k === "open" || k === "scan") {
              showSomewhere(k, path, shown === 0);
              shown++;
            } else {
              problems.push(
                k === "file" ? `“${displayName(baseName(path))}” is neither a folder nor a saved scan` : k.error,
              );
            }
          });
          if (all.length > paths.length) {
            problems.push(`only the first ${MAX_DROPPED} of ${all.length} dropped items were opened`);
          }
          if (problems.length > 0) {
            setDropError(
              `${problems.join("; ")}. Drop a folder to scan it, or a saved scan (.moraina) to open it.`.replace(
                /^./,
                (c) => c.toUpperCase(),
              ),
            );
          }
        });
      }),
    [showSomewhere],
  );

  // While files are dragged over the window: say what dropping them does.
  const [dragging, setDragging] = useState(false);
  useEffect(() => {
    let depth = 0;
    const hasFiles = (e: DragEvent) => !!e.dataTransfer?.types.includes("Files");
    const enter = (e: DragEvent) => {
      if (hasFiles(e)) {
        depth++;
        setDragging(true);
      }
    };
    const leave = (e: DragEvent) => {
      if (hasFiles(e) && --depth <= 0) {
        depth = 0;
        setDragging(false);
      }
    };
    const end = () => {
      depth = 0;
      setDragging(false);
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", end);
    window.addEventListener("dragend", end);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", end);
      window.removeEventListener("dragend", end);
    };
  }, []);

  // The backend remembers the tab order, to restore the tabs next time.
  const order = tabs
    .map((t) => states.get(t.key)?.generation ?? 0)
    .filter((g) => g > 0)
    .join(",");
  useEffect(() => {
    void Disk.SetTabOrder(order ? order.split(",").map(Number) : []);
  }, [order]);
  // And every tab, the empty ones as 0, with the one shown: "Rescan as
  // administrator" reopens them all. A tab whose scan is starting is left
  // out.
  const layoutTabs = tabs.filter((t) => !t.request || states.get(t.key)?.generation);
  const layout = layoutTabs.map((t) => (t.request ? (states.get(t.key)?.generation ?? 0) : 0)).join(",");
  const layoutActive = layoutTabs.findIndex((t) => t.key === activeKey);
  useEffect(() => {
    void Disk.SetTabLayout(layout ? layout.split(",").map(Number) : [], layoutActive);
  }, [layout, layoutActive]);

  // Window-wide shortcuts: settings, command palette, and the tabs.
  const modalOpen = settingsOpen || shortcutsOpen || paletteOpen || historyFor !== null || healthFor !== null;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const ctrl = isMac ? e.metaKey : e.ctrlKey;
      // Ctrl+K / Cmd+K (or Ctrl+Shift+P / Cmd+Shift+P): command palette. (The
      // palette closes itself on the same keys: keys pressed in a dialog do
      // not get here.)
      if (
        (e.key.toLowerCase() === "k" && ctrl && !e.altKey && !e.shiftKey) ||
        (e.key.toLowerCase() === "p" && ctrl && e.shiftKey && !e.altKey)
      ) {
        e.preventDefault();
        if (!modalOpen && !document.querySelector('[aria-modal="true"]')) {
          setPaletteOpen(true);
        }
        return;
      }
      // Prevent WebView2 F5 / Ctrl+R full-page reload (which wipes all open tabs); rescan instead.
      if (e.key === "F5" || (e.key.toLowerCase() === "r" && ctrl && !e.altKey && !e.shiftKey)) {
        e.preventDefault();
        if (!modalOpen && !document.querySelector('[aria-modal="true"]')) {
          window.dispatchEvent(new CustomEvent("moraina:cmd", { detail: "rescan" }));
        }
        return;
      }
      // Ctrl+, (Cmd+, on macOS) opens the settings, as in most desktop apps.
      if (e.key === "," && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey) {
        e.preventDefault();
        // Not over another dialog (a confirmation, the history, an export).
        if (!modalOpen && !document.querySelector('[aria-modal="true"]')) {
          setSettingsOpen(true);
        }
        return;
      }
      if (modalOpen || document.querySelector('[aria-modal="true"]')) {
        return;
      }
      // ? or Ctrl+/ (Cmd+/): the keyboard shortcuts, unless typing.
      const typing =
        e.target instanceof HTMLElement && !!e.target.closest("input, textarea, select, [contenteditable='true']");
      if (
        ((e.key === "?" && !e.ctrlKey && !e.metaKey && !e.altKey) || (e.key === "/" && ctrl && !e.altKey)) &&
        !typing
      ) {
        e.preventDefault();
        setShortcutsOpen(true);
        return;
      }
      const key = e.key.toLowerCase();
      if (e.ctrlKey && !e.altKey && (key === "tab" || key === "pagedown" || key === "pageup")) {
        // Ctrl+Tab, Ctrl+Shift+Tab, Ctrl+PageDown, Ctrl+PageUp (Ctrl on macOS too, as in browsers).
        e.preventDefault();
        cycleTab(key === "pageup" || (key === "tab" && e.shiftKey) ? -1 : 1);
      } else if (ctrl && !e.altKey && !e.shiftKey && key === "t") {
        e.preventDefault();
        newTab(null);
      } else if (ctrl && !e.altKey && !e.shiftKey && (key === "w" || key === "f4")) {
        e.preventDefault();
        closeTab(current.current.activeKey);
      } else if (ctrl && !e.altKey && !e.shiftKey && /^Digit[1-9]$/.test(e.code)) {
        // Ctrl+1 to Ctrl+8 pick a tab, Ctrl+9 the last one. By the key's place,
        // not its character: the digit row types "&é\"'(" on AZERTY.
        const list = current.current.tabs;
        const n = Number(e.code.slice(5));
        const t = n === 9 ? list[list.length - 1] : list[n - 1];
        if (t) {
          e.preventDefault();
          selectTab(t.key);
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
    };
  }, [modalOpen, cycleTab, newTab, closeTab, selectTab]);

  const pickFolder = useCallback(
    (inNewTab: boolean) => {
      Disk.PickFolder()
        .then((path) => {
          if (path) {
            if (inNewTab) {
              newTab(makeRequest("scan", path));
            } else {
              showHere(makeRequest("scan", path));
            }
          }
        })
        .catch((e: unknown) => {
          setDropError(e instanceof Error ? e.message : String(e));
        });
    },
    [newTab, showHere],
  );

  const onOpenInNewTab = useCallback(
    (path: string) => {
      showSomewhere("open", path);
    },
    [showSomewhere],
  );

  const pickSnapshot = useCallback(
    (inNewTab: boolean) => {
      Disk.PickSnapshot()
        .then((path) => {
          if (path) {
            if (inNewTab) {
              newTab(makeRequest("open", path));
            } else {
              showSomewhere("open", path);
            }
          }
        })
        .catch((e: unknown) => {
          setDropError(e instanceof Error ? e.message : String(e));
        });
    },
    [newTab, showSomewhere],
  );
  const onHistory = useCallback((path: string) => {
    setHistoryFor(path);
  }, []);
  const onHealth = useCallback((id: string) => {
    setHealthFor(id);
  }, []);

  // What the strip shows of each tab.
  const label = (st: TabState | undefined) => {
    const path = pathOf(st);
    if (!path) {
      return "New tab";
    }
    const v = st?.rootPath ? volumes.find((vol) => sameRoot(vol.path, path)) : undefined;
    return v ? volumeName(v) : baseName(path);
  };
  const items: TabItem[] = tabs.map((t) => {
    const st = states.get(t.key);
    const kind: TabItem["kind"] = !st?.generation
      ? st?.starting
        ? "folder"
        : "new"
      : st.snapshot?.remote
        ? "remote"
        : st.snapshot
          ? "saved"
          : volumes.some((v) => sameRoot(v.path, st.rootPath))
            ? "drive"
            : "folder";
    const lines = [pathOf(st) === "" ? "New tab" : pathOf(st)];
    if (st?.snapshot) {
      lines.push(
        `Saved scan from ${formatTaken(st.snapshot.takenAt)}${st.snapshot.remote ? ` on ${st.snapshot.host || "another computer"}` : ""}`,
      );
    }
    if (st?.generation) {
      lines.push(`About ${formatBytes(st.memory)} in memory`);
    }
    return { key: t.key, label: label(st), title: lines.join("\n"), kind, busy: !!st?.scanning || !!st?.starting };
  });
  const scanTabs = tabs.filter((t) => states.get(t.key)?.generation).length;
  const memory = [...states.values()].reduce((sum, s) => sum + (s.generation ? s.memory : 0), 0);
  const activeState = states.get(activeKey);
  // Drive health's offer to read more as administrator (Windows): the tabs
  // go along, with the shown scan scanned again, or the drive scanned in
  // the empty tab shown.
  const activeGeneration = activeState?.generation ?? 0;
  const canElevate =
    startup?.elevation === Elevation.KindAdmin &&
    !startup.elevated &&
    settings?.elevation.offer !== ElevationOffer.ElevationNever;
  const elevateOffer = useMemo<ElevateOffer | null>(() => {
    if (!canElevate) {
      return null;
    }
    const hint =
      "Windows shares the full health data of most drives only with administrators. Windows will ask you to confirm.";
    return (volume) =>
      activeGeneration > 0
        ? {
            label: "Rescan as administrator",
            hint: `${hint} Moraina then reopens as administrator with your tabs and scans the shown folder again.`,
            run: () => Disk.RescanElevatedTabs(activeGeneration),
          }
        : {
            label: `Scan ${volume.replace(/\\$/, "")} as administrator`,
            hint: `${hint} Moraina then reopens as administrator with your tabs and scans this drive.`,
            run: () => Disk.RescanElevated(volume),
          };
  }, [canElevate, activeGeneration]);

  // Finished scans, for "Compare with a tab"; the same array while nothing
  // about them changes, so the views do not render again.
  const finishedKey = JSON.stringify(
    tabs.flatMap((t) => {
      const st = states.get(t.key);
      return st?.generation && st.done && !st.scanning
        ? [{ generation: st.generation, label: label(st), takenAt: st.takenAt, bytes: st.bytes, rootPath: st.rootPath }]
        : [];
    }),
  );
  const otherTabs = useMemo(
    () =>
      JSON.parse(finishedKey) as {
        generation: number;
        label: string;
        takenAt: number;
        bytes: number;
        rootPath: string;
      }[],
    [finishedKey],
  );

  return (
    <div className="flex h-full flex-col" data-file-drop-target>
      <Toolbar
        volumes={volumes}
        rootPath={activeState && activeState.rootPath !== "" ? activeState.rootPath : null}
        mode={mode}
        onMode={setMode}
        onRefreshVolumes={() => {
          refreshVolumes();
          refreshHealth();
        }}
        knownHealth={knownHealth}
        onHealth={onHealth}
        onScan={(path, inNewTab) => {
          const request = makeRequest("scan", path);
          if (inNewTab) {
            newTab(request);
          } else {
            showHere(request);
          }
        }}
        onPickFolder={pickFolder}
        onHistory={() => {
          setHistoryFor(volumes.find((v) => v.available)?.path ?? "");
        }}
        onPalette={() => {
          setPaletteOpen(true);
        }}
        onSettings={() => {
          if (notice) {
            setSettingsSection("updates");
          }
          setSettingsOpen(true);
        }}
        settingsBadge={<UpdateBadge status={updateStatus} />}
        tabCount={tabs.length}
        locationRef={setBarSlot}
        settingsNotice={notice?.text}
        tabs={
          <TabStrip
            tabs={items}
            activeKey={activeKey}
            memory={memory}
            onSelect={selectTab}
            onClose={closeTab}
            onNew={() => {
              newTab(null);
            }}
          />
        }
      />
      <UpdateBanner status={updateStatus} activeGeneration={activeState?.generation ?? 0} badged />
      <NoteAnnouncer />
      <AnimatePresence>
        {shortcutsOpen && (
          <ShortcutsDialog
            key="shortcuts"
            onClose={() => {
              setShortcutsOpen(false);
            }}
          />
        )}
        {paletteOpen && (
          <CommandPalette
            key="palette"
            volumes={volumes}
            recentScans={recentScans}
            hasScan={!!activeState?.generation}
            canRescan={!!activeState?.generation && !activeState.scanning && !activeState.snapshot?.remote}
            mode={mode}
            theme={settings?.display.theme ?? Theme.ThemeSystem}
            onScan={(path, inNewTab) => {
              const request = makeRequest("scan", path);
              if (inNewTab) {
                newTab(request);
              } else {
                showHere(request);
              }
            }}
            onPickFolder={pickFolder}
            onOpenFile={pickSnapshot}
            onOpenRecent={onOpenInNewTab}
            onNewTab={() => {
              newTab(null);
            }}
            onScanCommand={(cmd) => {
              window.dispatchEvent(new CustomEvent("moraina:cmd", { detail: cmd }));
            }}
            onMode={setMode}
            onTheme={(theme) => {
              void updateSettings((s) => ({ ...s, display: { ...s.display, theme } }));
            }}
            onHistory={() => {
              setHistoryFor(volumes.find((v) => v.available)?.path ?? "");
            }}
            onHealth={() => {
              setHealthFor("");
            }}
            onSettings={() => {
              setSettingsOpen(true);
            }}
            onShortcuts={() => {
              setShortcutsOpen(true);
            }}
            onClose={() => {
              setPaletteOpen(false);
            }}
          />
        )}
      </AnimatePresence>
      {dropError && (
        <div
          role="alert"
          className="flex shrink-0 items-center gap-2 border-b border-line bg-sunken px-3 py-1.5 text-[12px] text-danger-text"
        >
          <span className="min-w-0 flex-1 truncate">{dropError}</span>
          <button
            className="rounded px-1.5 text-fg-muted focus-ring hover:bg-hover hover:text-fg"
            onClick={() => {
              setDropError(null);
            }}
          >
            Dismiss
          </button>
        </div>
      )}
      <main className="relative min-h-0 flex-1">
        {tabs.map((t) => {
          const isActive = t.key === activeKey;
          return (
            <div
              key={t.key}
              id={`scan-panel-${t.key}`}
              role="tabpanel"
              aria-labelledby={`scan-tab-${t.key}`}
              className={`absolute inset-0 flex flex-col ${isActive ? "" : "invisible"}`}
              inert={!isActive}
            >
              <ScanView
                tabKey={t.key}
                active={isActive}
                request={t.request}
                startup={startup}
                prefs={prefs}
                volumes={volumes}
                onRefreshVolumes={refreshVolumes}
                histories={histories}
                recentScans={recentScans}
                otherTabs={otherTabs}
                tabCount={scanTabs}
                onState={onState}
                onOpenInNewTab={onOpenInNewTab}
                onHistory={onHistory}
                onHealth={onHealth}
                knownHealth={knownHealth}
                onOpenSettings={onOpenSettings}
                sameRoot={sameRoot}
                openTabs={tabs.length}
                barSlot={barSlot}
              />
            </div>
          );
        })}
      </main>
      {dragging && (
        <div
          aria-hidden
          className="pointer-events-none fixed inset-x-0 top-(--titlebar-height) bottom-0 z-40 flex items-center justify-center bg-canvas/70 p-6"
        >
          <div className="flex flex-col items-center gap-2 rounded-xl border-2 border-dashed border-accent bg-raised px-10 py-8 text-center shadow-xl">
            <FolderDown className="size-8 text-accent-text" strokeWidth={1.5} />
            <div className="text-[15px] font-semibold">Drop to open</div>
            <div className="text-[12px] text-fg-muted">
              A folder is scanned, a saved scan (.moraina) opens; each in a tab of its own.
            </div>
          </div>
        </div>
      )}
      {historyFor !== null && (
        <HistorySheet
          volumes={volumes}
          initialPath={historyFor || undefined}
          recording={(settings?.integration.historyMinutes ?? 0) > 0}
          onOpenSettings={() => {
            setHistoryFor(null);
            setSettingsSection("history");
            setSettingsOpen(true);
          }}
          onClose={() => {
            setHistoryFor(null);
          }}
        />
      )}
      {healthFor !== null && (
        <HealthSheet
          initialId={healthFor || undefined}
          elevate={elevateOffer}
          onOpenSettings={() => {
            setHealthFor(null);
            setSettingsSection("history");
            setSettingsOpen(true);
          }}
          onClose={() => {
            setHealthFor(null);
          }}
        />
      )}
      {settingsOpen && !settings && (
        <NoticeDialog
          title="The settings could not be loaded"
          actions={[
            {
              label: "Try again",
              onClick: () => {
                void prefs.reload();
              },
            },
          ]}
          onClose={() => {
            setSettingsOpen(false);
          }}
        >
          <p className="[overflow-wrap:anywhere] select-text">{settingsError ?? "Loading…"}</p>
        </NoticeDialog>
      )}
      <AnimatePresence>
        {settingsOpen && settings && (
          <SettingsSheet
            key="settings"
            initialSection={settingsSection}
            activeGeneration={activeState?.generation ?? 0}
            state={{ ...prefs, settings }}
            platform={startup?.platform ?? ""}
            onRescan={
              // A saved scan from another computer cannot be scanned here.
              activeState?.generation && !activeState.scanning && !activeState.snapshot?.remote
                ? () => {
                    setSettingsOpen(false);
                    showHere(makeRequest("scan", activeState.rootPath));
                  }
                : undefined
            }
            onClose={() => {
              setSettingsOpen(false);
              setSettingsSection(undefined);
            }}
          />
        )}
      </AnimatePresence>
    </div>
  );
}
