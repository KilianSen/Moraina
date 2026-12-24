import { useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { motion } from "motion/react";
import {
  ArrowUp,
  CalendarClock,
  ChartPie,
  CopyCheck,
  FileClock,
  Files,
  FolderSearch,
  Globe,
  Grid3x3,
  HardDrive,
  HeartPulse,
  Keyboard,
  LayoutGrid,
  Lightbulb,
  LineChart,
  Moon,
  Network,
  Plus,
  RefreshCw,
  Search,
  Settings,
  Sparkles,
  Sun,
  SunMoon,
  type LucideIcon,
} from "lucide-react";
import { type Mode, type RecentScan, type Volume, isMac, volumeName } from "../lib/api";
import { formatBytes } from "../lib/format";
import { formatTaken } from "../lib/snapshots";
import { displayName } from "../lib/display";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import { altKey } from "../lib/platform";
import { SPRING_PILL, SPRING_SHEET } from "../lib/motion";
import { Theme } from "../lib/settings";

export interface CommandItem {
  id: string;
  group: "Active scan" | "Drives" | "Actions" | "Saved scans";
  label: string;
  detail?: string;
  keywords?: string;
  icon: LucideIcon;
  accent?: boolean;
  run: (newTab: boolean) => void;
}

interface Props {
  volumes: Volume[];
  recentScans: RecentScan[];
  hasScan: boolean;
  canRescan: boolean;
  mode: Mode;
  theme: Theme;
  onScan: (path: string, newTab: boolean) => void;
  onPickFolder: (newTab: boolean) => void;
  onOpenRecent: (path: string) => void;
  onNewTab: () => void;
  onScanCommand: (cmd: string) => void;
  onMode: (mode: Mode) => void;
  onTheme: (theme: Theme) => void;
  onHistory: () => void;
  onHealth: () => void;
  onSettings: () => void;
  onShortcuts: () => void;
  onClose: () => void;
}

const GROUPS: CommandItem["group"][] = ["Active scan", "Drives", "Actions", "Saved scans"];

/**
 * Spotlight / Raycast-style command palette (⌘K / Ctrl+K): jump to any
 * drive, saved scan, or app action in a couple of keystrokes.
 */
export function CommandPalette(p: Props) {
  const { onClose } = p;
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const { ref: modalRef, onKeyDown: onModalKey, closeThen } = useModal({ onClose });

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const all = useMemo<CommandItem[]>(() => {
    const items: CommandItem[] = [];
    if (p.hasScan) {
      if (p.canRescan) {
        items.push({
          id: "scan:rescan",
          group: "Active scan",
          label: "Rescan current folder",
          detail: isMac ? "⌘R" : "F5",
          keywords: "refresh reload scan again",
          icon: RefreshCw,
          run: () => {
            p.onScanCommand("rescan");
          },
        });
      }
      items.push(
        {
          id: "scan:search",
          group: "Active scan",
          label: "Search this scan",
          detail: isMac ? "⌘F" : "Ctrl+F",
          keywords: "find filter query",
          icon: Search,
          run: () => {
            p.onScanCommand("view:search");
          },
        },
        {
          id: "scan:up",
          group: "Active scan",
          label: "Up one level",
          detail: isMac ? "⌘↑" : `${altKey}↑`,
          keywords: "parent folder back",
          icon: ArrowUp,
          run: () => {
            p.onScanCommand("up");
          },
        },
        {
          id: "scan:view-map",
          group: "Active scan",
          label: "View: Treemap",
          detail: `${altKey}1`,
          keywords: "map visual blocks",
          icon: LayoutGrid,
          run: () => {
            p.onScanCommand("view:map");
          },
        },
        {
          id: "scan:view-files",
          group: "Active scan",
          label: "View: Largest files",
          detail: `${altKey}2`,
          keywords: "biggest top files",
          icon: Files,
          run: () => {
            p.onScanCommand("view:files");
          },
        },
        {
          id: "scan:view-types",
          group: "Active scan",
          label: "View: File types",
          detail: `${altKey}3`,
          keywords: "extensions categories",
          icon: ChartPie,
          run: () => {
            p.onScanCommand("view:types");
          },
        },
        {
          id: "scan:view-age",
          group: "Active scan",
          label: "View: Age",
          detail: `${altKey}4`,
          keywords: "old stale modified",
          icon: CalendarClock,
          run: () => {
            p.onScanCommand("view:age");
          },
        },
        {
          id: "scan:view-cleanup",
          group: "Active scan",
          label: "View: Cleanup",
          detail: `${altKey}5`,
          keywords: "delete free space reclaim cache",
          icon: Sparkles,
          run: () => {
            p.onScanCommand("view:cleanup");
          },
        },
        {
          id: "scan:view-patterns",
          group: "Active scan",
          label: "View: Patterns",
          detail: `${altKey}6`,
          keywords: "insights",
          icon: Lightbulb,
          run: () => {
            p.onScanCommand("view:patterns");
          },
        },
        {
          id: "scan:view-dupes",
          group: "Active scan",
          label: "View: Duplicates",
          detail: `${altKey}7`,
          keywords: "identical copies hash",
          icon: CopyCheck,
          run: () => {
            p.onScanCommand("view:dupes");
          },
        },
        {
          id: "scan:view-diskmap",
          group: "Active scan",
          label: "View: Disk map",
          detail: `${altKey}8`,
          keywords: "extents fragmentation",
          icon: Grid3x3,
          run: () => {
            p.onScanCommand("view:diskmap");
          },
        },
      );
    }
    const sorted = [...p.volumes].sort((a, b) => Number(a.network) - Number(b.network));
    for (const v of sorted) {
      if (!v.available) {
        continue;
      }
      const used = v.total > 0 ? Math.round(((v.total - v.free) / v.total) * 100) : 0;
      items.push({
        id: `drive:${v.path}`,
        group: "Drives",
        label: `Scan ${displayName(volumeName(v))}`,
        detail: `${formatBytes(v.free)} free · ${used}% full`,
        keywords: `${v.path} ${v.fs} ${v.network ? "network" : "local"} drive scan`,
        icon: v.network ? Network : HardDrive,
        accent: used > 90,
        run: (newTab) => {
          p.onScan(v.path, newTab);
        },
      });
    }
    items.push(
      {
        id: "action:folder",
        group: "Actions",
        label: "Choose a folder to scan…",
        keywords: "open browse directory path",
        icon: FolderSearch,
        run: (newTab) => {
          p.onPickFolder(newTab);
        },
      },
      {
        id: "action:new-tab",
        group: "Actions",
        label: "New tab",
        detail: isMac ? "⌘T" : "Ctrl+T",
        keywords: "tab welcome start",
        icon: Plus,
        run: () => {
          p.onNewTab();
        },
      },
      {
        id: "action:size-mode",
        group: "Actions",
        label: p.mode === "alloc" ? "Show logical file sizes" : "Show allocated size on disk",
        detail: p.mode === "alloc" ? "Currently: On disk" : "Currently: Size",
        keywords: "size allocated disk logical mode",
        icon: HardDrive,
        run: () => {
          p.onMode(p.mode === "alloc" ? "size" : "alloc");
        },
      },
      {
        id: "action:health",
        group: "Actions",
        label: "Drive health (SMART)",
        keywords: "smart temperature wear ssd hdd health",
        icon: HeartPulse,
        run: () => {
          p.onHealth();
        },
      },
      {
        id: "action:history",
        group: "Actions",
        label: "Free space over time",
        keywords: "history chart trend graph storage",
        icon: LineChart,
        run: () => {
          p.onHistory();
        },
      },
      {
        id: "action:theme-dark",
        group: "Actions",
        label: "Theme: Dark",
        detail: p.theme === Theme.ThemeDark ? "Active" : undefined,
        keywords: "appearance dark mode color",
        icon: Moon,
        run: () => {
          p.onTheme(Theme.ThemeDark);
        },
      },
      {
        id: "action:theme-light",
        group: "Actions",
        label: "Theme: Light",
        detail: p.theme === Theme.ThemeLight ? "Active" : undefined,
        keywords: "appearance light mode color",
        icon: Sun,
        run: () => {
          p.onTheme(Theme.ThemeLight);
        },
      },
      {
        id: "action:theme-system",
        group: "Actions",
        label: "Theme: Follow system",
        detail: p.theme === Theme.ThemeSystem ? "Active" : undefined,
        keywords: "appearance system auto theme",
        icon: SunMoon,
        run: () => {
          p.onTheme(Theme.ThemeSystem);
        },
      },
      {
        id: "action:settings",
        group: "Actions",
        label: "Settings",
        detail: isMac ? "⌘," : "Ctrl+,",
        keywords: "preferences options config",
        icon: Settings,
        run: () => {
          p.onSettings();
        },
      },
      {
        id: "action:shortcuts",
        group: "Actions",
        label: "Keyboard shortcuts",
        detail: isMac ? "⌘/" : "Ctrl+/",
        keywords: "keys hotkeys help",
        icon: Keyboard,
        run: () => {
          p.onShortcuts();
        },
      },
    );
    for (const s of p.recentScans) {
      items.push({
        id: `recent:${s.path}`,
        group: "Saved scans",
        label: displayName(s.rootPath),
        detail: `Saved ${formatTaken(s.takenAt)}`,
        keywords: `${s.path} snapshot saved scan`,
        icon: s.remote ? Globe : FileClock,
        run: () => {
          p.onOpenRecent(s.path);
        },
      });
    }
    return items;
  }, [p]);

  const filtered = useMemo(() => {
    const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (terms.length === 0) {
      return all;
    }
    return all.filter((item) => {
      const hay = `${item.label} ${item.detail ?? ""} ${item.keywords ?? ""} ${item.group}`.toLowerCase();
      return terms.every((t) => hay.includes(t));
    });
  }, [all, query]);

  const clampedIndex = filtered.length > 0 ? Math.min(index, filtered.length - 1) : 0;

  useEffect(() => {
    const el = listRef.current?.querySelector<HTMLElement>(`[data-cmd-index="${clampedIndex}"]`);
    el?.scrollIntoView({ block: "nearest" });
  }, [clampedIndex]);

  const execute = (item: CommandItem | undefined, newTab: boolean) => {
    if (!item) {
      return;
    }
    // Once the palette is gone (after its exit animation) and the app is usable
    // again: a command can then move focus (to the search box, the tree) or
    // open another dialog without the palette's cleanup undoing it.
    closeThen(() => {
      item.run(newTab);
    });
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (filtered.length > 0) {
        setIndex((clampedIndex + 1) % filtered.length);
      }
      return;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      if (filtered.length > 0) {
        setIndex((clampedIndex - 1 + filtered.length) % filtered.length);
      }
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      execute(filtered[clampedIndex], e.ctrlKey || e.metaKey);
      return;
    }
    onModalKey(e);
  };

  const grouped = GROUPS.map((g) => ({
    group: g,
    items: filtered.map((item, flatIdx) => ({ item, flatIdx })).filter((x) => x.item.group === g),
  })).filter((g) => g.items.length > 0);

  return createPortal(
    <motion.div
      ref={modalRef}
      initial={{ opacity: 0 }}
      animate={{ opacity: 1 }}
      exit={{ opacity: 0 }}
      transition={{ duration: 0.14 }}
      className={`${MODAL_OVERLAY} flex items-start justify-center bg-black/25 px-4 pt-[12vh] backdrop-blur-[2px] dark:bg-black/45`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
      onKeyDown={onKeyDown}
    >
      <motion.div
        role="dialog"
        aria-modal="true"
        data-palette=""
        aria-labelledby={titleId}
        initial={{ opacity: 0, scale: 0.96, y: -8 }}
        animate={{ opacity: 1, scale: 1, y: 0 }}
        exit={{ opacity: 0, scale: 0.97, y: -4 }}
        transition={SPRING_SHEET}
        className="flex max-h-[min(520px,72vh)] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-line/80 bg-raised/90 shadow-[0_24px_80px_rgb(0_0_0/0.35)] backdrop-blur-2xl"
      >
        <h2 id={titleId} className="sr-only">
          Command palette
        </h2>
        <div className="flex h-12 shrink-0 items-center gap-2.5 border-b border-line/70 px-4">
          <Search className="size-4 shrink-0 text-fg-subtle" aria-hidden />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setIndex(0);
            }}
            placeholder="Jump to a drive, saved scan, or action…"
            aria-label="Command palette search"
            spellCheck={false}
            autoComplete="off"
            className="min-w-0 flex-1 bg-transparent text-[14px] text-fg outline-none placeholder:text-fg-subtle"
          />
          <kbd className="rounded-md border border-line bg-sunken px-1.5 py-0.5 font-sans text-[11px] text-fg-subtle">
            Esc
          </kbd>
        </div>
        <div ref={listRef} role="listbox" aria-label="Commands" className="min-h-0 flex-1 overflow-y-auto p-2">
          {grouped.length === 0 ? (
            <div className="px-3 py-8 text-center text-[13px] text-fg-muted">No matching commands.</div>
          ) : (
            grouped.map(({ group, items }) => (
              <div key={group} className="mb-2 last:mb-0">
                <div className="px-2.5 py-1 text-[11px] font-semibold text-fg-subtle">{group}</div>
                {items.map(({ item, flatIdx }) => {
                  const active = flatIdx === clampedIndex;
                  const Icon = item.icon;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      role="option"
                      aria-selected={active}
                      data-cmd-index={flatIdx}
                      onMouseEnter={() => {
                        setIndex(flatIdx);
                      }}
                      onClick={(e) => {
                        execute(item, e.ctrlKey || e.metaKey);
                      }}
                      className={`relative flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[13px] transition-colors outline-none ${
                        active ? "text-fg" : "text-fg-muted hover:text-fg"
                      }`}
                    >
                      {active && (
                        <motion.span
                          layoutId="cmd-active-pill"
                          aria-hidden
                          transition={SPRING_PILL}
                          className="absolute inset-0 rounded-lg bg-select"
                        />
                      )}
                      <Icon
                        className={`relative z-10 size-4 shrink-0 ${
                          item.accent ? "text-danger-text" : active ? "text-accent-text" : "text-fg-subtle"
                        }`}
                        strokeWidth={1.75}
                        aria-hidden
                      />
                      <span className="relative z-10 min-w-0 flex-1 truncate font-medium">{item.label}</span>
                      {item.detail && (
                        <span className="tabular relative z-10 shrink-0 text-[11px] text-fg-subtle">{item.detail}</span>
                      )}
                    </button>
                  );
                })}
              </div>
            ))
          )}
        </div>
        <div className="flex h-8 shrink-0 items-center justify-between border-t border-line/70 bg-canvas/50 px-4 text-[11px] text-fg-subtle">
          <span>↑↓ Navigate · ↵ Run</span>
          <span>{isMac ? "⌘↵" : "Ctrl+↵"} Open in new tab</span>
        </div>
      </motion.div>
    </motion.div>,
    document.body,
  );
}
