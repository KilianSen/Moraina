import { useEffect, useRef, useState, type ReactNode } from "react";
import { motion } from "motion/react";
import {
  ChevronDown,
  FolderSearch,
  X,
  HardDrive,
  LineChart,
  LoaderCircle,
  Network,
  Settings,
  TriangleAlert,
} from "lucide-react";
import { type LiveStatus, type Mode, type Progress, type Volume, isMac, volumeName } from "../lib/api";
import { formatBytes, formatCount, formatDuration, middleEllipsis } from "../lib/format";
import { customWindowButtons, titleBarInset, useCompactToolbar, useWindowTitle } from "../lib/window";
import { AppMark, WindowButtons } from "./TitleBar";
import { Segmented } from "./Segmented";
import { LiveIndicator } from "./LiveIndicator";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { baseName, isSnapshotPath } from "../lib/snapshots";
import { PANEL_TRANSITION, POPOVER_TRANSITION } from "../lib/motion";

/**
 * A toolbar button: an icon and a label; `compact` shows only the icon, with
 * the label as its tooltip and accessible name.
 */
export function Button({
  icon,
  label,
  after,
  compact,
  onClick,
  primary,
  title,
  expanded,
}: {
  icon?: ReactNode;
  label: string;
  /** After the label, e.g. a menu's chevron. */
  after?: ReactNode;
  compact?: boolean;
  onClick: (e: React.MouseEvent) => void;
  primary?: boolean;
  title?: string;
  /** For a button that opens a menu. */
  expanded?: boolean;
}) {
  const tooltip = compact ? (title ? `${label}: ${title}` : label) : title;
  return (
    <button
      title={tooltip}
      aria-label={compact ? label : undefined}
      aria-haspopup={expanded === undefined ? undefined : "menu"}
      aria-expanded={expanded}
      onClick={onClick}
      className={`no-drag inline-flex h-7 shrink-0 items-center gap-1.5 rounded-lg text-[12px] font-medium whitespace-nowrap focus-ring transition-colors ${
        compact ? "px-2" : "px-2.5"
      } ${
        primary
          ? "bg-accent text-on-accent hig-pill hover:bg-accent-hover"
          : "text-fg-muted hover:bg-hover hover:text-fg active:bg-pressed"
      }`}
    >
      {icon}
      {!compact && label}
      {after}
    </button>
  );
}

function UsageBar({ total, free, className = "" }: { total: number; free: number; className?: string }) {
  const used = total > 0 ? (total - free) / total : 0;
  // Accent blue, shifting to system red once the drive is nearly full.
  const color = used > 0.9 ? "bg-danger" : "bg-accent";
  return (
    <div className={`h-2 overflow-hidden rounded-full bg-track ${className}`}>
      <div className={`h-full rounded-full transition-[width] ${color}`} style={{ width: `${used * 100}%` }} />
    </div>
  );
}

function VolumeIcon({ volume, className }: { volume: Volume; className: string }) {
  return volume.network ? (
    <Network className={className} strokeWidth={1.5} />
  ) : (
    <HardDrive className={className} strokeWidth={1.5} />
  );
}

/** The size line of a volume, or why it is unavailable. */
function volumeDetail(v: Volume) {
  if (!v.available) {
    return v.reason === "not responding" ? "Not responding" : "Unavailable";
  }
  return `${formatBytes(v.free)} free of ${formatBytes(v.total)}`;
}

// An unavailable volume is not scanned when clicked: the scan would stall
// on the same unresponsive share. Clicking it checks the volumes again.
function volumeHint(v: Volume) {
  if (!v.available) {
    return `${v.reason || "Unavailable"}. Click to check again.`;
  }
  return v.network ? "Network drive: scanning is slower than on a local disk" : undefined;
}

function VolumeMenu({
  volumes,
  onRefresh,
  onScan,
  onHistory,
  compact,
}: {
  volumes: Volume[];
  compact: boolean;
  onRefresh: () => void;
  /** newTab: Ctrl-click (Cmd-click) or middle-click opens a new tab. */
  onScan: (path: string, newTab: boolean) => void;
  /** Opens "Free space over time". */
  onHistory?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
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
    // Keyboard users land on the first drive.
    listRef.current?.querySelector<HTMLButtonElement>("button")?.focus();
    return () => {
      window.removeEventListener("mousedown", close);
    };
  }, [open]);

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (!open) {
      return;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      setOpen(false);
      ref.current?.querySelector<HTMLButtonElement>("button")?.focus();
      return;
    }
    if (e.key === "Tab") {
      setOpen(false); // focus moves on: the menu goes, as native menus do
      return;
    }
    const items = [...(listRef.current?.querySelectorAll<HTMLButtonElement>("button") ?? [])];
    const i = items.findIndex((b) => b === document.activeElement);
    const next =
      e.key === "ArrowDown"
        ? items[(i + 1) % items.length]
        : e.key === "ArrowUp"
          ? items[(i - 1 + items.length) % items.length]
          : e.key === "Home"
            ? items[0]
            : e.key === "End"
              ? items[items.length - 1]
              : undefined;
    if (next) {
      e.preventDefault();
      next.focus();
    }
  };

  return (
    <div ref={ref} className="relative" onKeyDown={onKeyDown}>
      <Button
        expanded={open}
        compact={compact}
        icon={<HardDrive className="size-4" />}
        label="Drives"
        after={<ChevronDown className="size-3.5 opacity-60" />}
        title="Scan a drive"
        onClick={() => {
          if (!open) {
            onRefresh();
          }
          setOpen(!open);
        }}
      />
      {open && (
        <motion.div
          ref={listRef}
          role="menu"
          initial={{ opacity: 0, y: -4, scale: 0.98 }}
          animate={{ opacity: 1, y: 0, scale: 1 }}
          transition={POPOVER_TRANSITION}
          className="no-drag absolute top-8 right-0 z-20 max-h-[min(28rem,calc(100vh-4rem))] w-80 origin-top-right overflow-y-auto rounded-xl border border-line bg-raised p-1 shadow-xl"
        >
          {volumes.length === 0 && <div className="px-2.5 py-2 text-fg-muted">No drives found.</div>}
          {volumes.map((v) => (
            <button
              key={v.path}
              role="menuitem"
              title={v.available ? `${volumeHint(v) ?? `Scan ${v.path}`} · Ctrl+click: in a new tab` : volumeHint(v)}
              className={`flex w-full flex-col gap-1 rounded-md px-2.5 py-2 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)] ${
                v.available ? "" : "opacity-60"
              }`}
              onClick={(e) => {
                if (v.available) {
                  setOpen(false);
                  onScan(v.path, e.ctrlKey || e.metaKey);
                } else {
                  onRefresh();
                }
              }}
              onAuxClick={(e) => {
                if (e.button === 1 && v.available) {
                  e.preventDefault();
                  setOpen(false);
                  onScan(v.path, true);
                }
              }}
            >
              <div className="flex w-full items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-1.5 font-medium">
                  {v.network && <Network className="size-3.5 shrink-0 text-fg-muted" />}
                  <span className="truncate">
                    <Name text={volumeName(v)} />
                  </span>
                </span>
                <span className={`tabular shrink-0 text-[11px] ${v.available ? "text-fg-muted" : "text-warn-text"}`}>
                  {volumeDetail(v)}
                </span>
              </div>
              {v.available && <UsageBar total={v.total} free={v.free} />}
            </button>
          ))}
          {onHistory && (
            <>
              <div role="separator" className="my-1 h-px bg-line" />
              <button
                role="menuitem"
                className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)]"
                onClick={() => {
                  setOpen(false);
                  onHistory();
                }}
              >
                <LineChart className="size-4 shrink-0 text-fg-muted" strokeWidth={1.75} />
                Free space over time…
              </button>
            </>
          )}
        </motion.div>
      )}
    </div>
  );
}

interface ToolbarProps {
  volumes: Volume[];
  /** The folder of the tab shown, for the window title. */
  rootPath: string | null;
  mode: Mode;
  onMode: (m: Mode) => void;
  onRefreshVolumes: () => void;
  /** Scans a drive in the tab shown, or in a new tab. */
  onScan: (path: string, newTab: boolean) => void;
  onPickFolder: (newTab: boolean) => void;
  /** Opens "Free space over time" (History.tsx). */
  onHistory?: () => void;
  onSettings: () => void;
  /** Shown on the settings button: an update is ready (UpdateBanner.tsx). */
  settingsBadge?: ReactNode;
  /** What the badge says, for the button's name and tooltip. */
  settingsNotice?: string;
  /** The tab strip (TabStrip.tsx): the open scans, between the app mark and the global controls. */
  tabs: ReactNode;
}

/**
 * The window's title bar (see TitleBar.tsx), browser-style: the app mark,
 * the tabs, then what applies to every tab (scan a drive or a folder, the
 * size mode, the settings) and the caption buttons. What belongs to one tab
 * (rescan, the Scans menu, search) is in that tab's own toolbar (ScanView).
 * The global controls shrink to icons in a narrow window, and the tabs
 * scroll, so the caption buttons are never pushed out of it.
 */
export function Toolbar({ tabs, ...p }: ToolbarProps) {
  useWindowTitle(p.rootPath);
  const compact = useCompactToolbar();
  return (
    <header className={`drag titlebar relative flex h-(--titlebar-height) shrink-0 ${titleBarInset}`}>
      {/* The bar's bottom line; the tab shown covers it, joining its content. */}
      <div aria-hidden className="absolute inset-x-0 bottom-0 h-px bg-line" />
      <div className="flex min-w-0 flex-1 items-stretch gap-1 overflow-x-clip">
        <div className="flex shrink-0 items-center pr-1.5" title="DiskVis">
          <AppMark />
          <span className="sr-only">DiskVis</span>
        </div>
        {tabs}
        <div
          role="group"
          aria-label="All tabs"
          className={`flex shrink-0 items-center gap-1.5 pl-2 ${customWindowButtons ? "pr-2" : "pr-3"}`}
        >
          <VolumeMenu
            volumes={p.volumes}
            compact={compact}
            onRefresh={p.onRefreshVolumes}
            onScan={p.onScan}
            onHistory={p.onHistory}
          />
          <Button
            compact={compact}
            icon={<FolderSearch className="size-4" />}
            label="Folder…"
            onClick={(e) => {
              p.onPickFolder(e.ctrlKey || e.metaKey);
            }}
            title="Choose a folder to scan · Ctrl+click: in a new tab"
          />
          <Segmented
            label="Sizes"
            className="no-drag"
            value={p.mode}
            options={[
              ["size", "Size", "Logical file size"],
              ["alloc", "On disk", "Space actually allocated on disk"],
            ]}
            onChange={p.onMode}
          />
          <button
            className="no-drag relative flex size-7 shrink-0 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
            title={`Settings (${isMac ? "⌘" : "Ctrl+"},)${p.settingsNotice ? ` · ${p.settingsNotice}` : ""}`}
            aria-label={p.settingsNotice ? `Settings — ${p.settingsNotice}` : "Settings"}
            aria-haspopup="dialog"
            onClick={p.onSettings}
          >
            <Settings className="size-4" />
            {p.settingsBadge}
          </button>
        </div>
      </div>
      <WindowButtons />
    </header>
  );
}

export function ProgressLine({ active }: { active: boolean }) {
  return (
    <div className="relative h-0.5 shrink-0 overflow-hidden bg-transparent">
      {active && <div className="absolute inset-0 origin-left animate-indeterminate bg-accent" />}
    </div>
  );
}

export function StatusBar({
  progress,
  mode,
  error,
  badge,
  live,
  onStopWatching,
  onDismissError,
  onShowErrors,
  onOpenLiveSettings,
  onRescan,
}: {
  progress: Progress | null;
  mode: Mode;
  error: string | null;
  /** Shown at the right, e.g. "Administrator" when running elevated. */
  badge?: string | null;
  /** Whether the finished scan is kept up to date (LiveIndicator). */
  live?: LiveStatus | null;
  /** Stops live refresh (LiveIndicator's menu). */
  onStopWatching?: () => void;
  onDismissError: () => void;
  /** Lists the folders that could not be read (a search for is:error). */
  onShowErrors?: () => void;
  /** Opens Settings › Scanning (live refresh is off). */
  onOpenLiveSettings?: () => void;
  /** Scans the folder again (live refresh stopped). */
  onRescan?: () => void;
}) {
  let content: ReactNode = "Ready";
  const total = progress && (mode === "alloc" ? `${formatBytes(progress.alloc)} on disk` : formatBytes(progress.bytes));
  if (error) {
    content = (
      <span role="alert" className="flex min-w-0 flex-1 items-center gap-1.5 text-danger-text">
        <TriangleAlert className="size-3.5 shrink-0" />
        <span className="min-w-0 flex-1 truncate select-text" title={displayName(error)}>
          {displayName(error)}
        </span>
        <button
          className="flex size-5 shrink-0 items-center justify-center rounded text-fg-subtle focus-ring hover:bg-hover hover:text-fg"
          title="Dismiss"
          aria-label="Dismiss error"
          onClick={onDismissError}
        >
          <X className="size-3.5" />
        </button>
      </span>
    );
  } else if (progress && !progress.done) {
    content = (
      <span className="flex min-w-0 items-center gap-2">
        <LoaderCircle className="size-3.5 shrink-0 animate-spin text-accent" />
        {/* Fixed-width numbers: the line does not wobble while they count up. */}
        <span className="tabular flex shrink-0 items-baseline gap-1 whitespace-nowrap">
          <span className="font-medium text-fg">{progress.method === "mft" ? "Fast scan (MFT)" : "Scanning"}</span>
          <Count value={formatCount(progress.files)} width="min-w-[7ch]" /> files ·
          <Count value={formatCount(progress.dirs)} width="min-w-[6ch]" /> folders ·
          <Count value={total ?? ""} width="min-w-[7ch]" /> ·
          <Count value={formatDuration(progress.elapsedMs)} width="min-w-[6ch]" />
        </span>
        <span className="min-w-0 truncate font-mono text-[11px] text-fg-subtle">
          {middleEllipsis(displayName(progress.current), 120)}
        </span>
      </span>
    );
  } else if (progress) {
    content = (
      <span className="tabular flex min-w-0 items-center gap-1.5 truncate">
        {progress.cancelled ? "Stopped. Partial results:" : "Scanned"} {formatCount(progress.files)} files and{" "}
        {formatCount(progress.dirs)} folders ({total}) in {formatDuration(progress.elapsedMs)}
        {progress.method === "mft" && <span title="Read from the NTFS master file table">· Fast scan (MFT)</span>}
        {progress.errors > 0 && (
          <>
            ·
            <button
              className="flex items-center gap-1 rounded px-0.5 text-warn-text focus-ring enabled:hover:underline"
              title={
                onShowErrors
                  ? "Usually folders you have no permission to read. Click to list them (is:error)."
                  : "Usually folders you have no permission to read"
              }
              disabled={!onShowErrors}
              onClick={onShowErrors}
            >
              <TriangleAlert className="size-3.5" /> {formatCount(progress.errors)}{" "}
              {progress.errors === 1 ? "folder" : "folders"} could not be read
            </button>
          </>
        )}
      </span>
    );
  }
  return (
    <footer className="flex h-6 shrink-0 items-center overflow-hidden border-t border-line/70 bg-canvas px-3 text-[11px] text-fg-subtle">
      {content}
      <span className="ml-auto flex shrink-0 items-center gap-2 pl-3">
        {progress?.done && (
          <LiveIndicator
            live={live ?? null}
            onStopWatching={onStopWatching}
            onOpenSettings={onOpenLiveSettings}
            onRescan={onRescan}
          />
        )}
        {badge && (
          <span
            className="shrink-0 rounded-md bg-rebuild-bg px-1.5 py-px text-[11px] font-semibold text-rebuild"
            title="DiskVis runs with elevated rights"
          >
            {badge}
          </span>
        )}
      </span>
    </footer>
  );
}

/** A number in the status line, right-aligned in a fixed minimum width. */
function Count({ value, width }: { value: string; width: string }) {
  return <span className={`inline-block text-right text-fg ${width}`}>{value}</span>;
}

export function Welcome({
  volumes,
  onScan,
  onRefresh,
  onPickFolder,
  recent,
  volumeExtra,
  drivesAction,
}: {
  volumes: Volume[];
  onScan: (path: string) => void;
  onRefresh: () => void;
  onPickFolder: () => void;
  /** Saved scans to open without scanning (RecentScansSection). */
  recent?: ReactNode;
  /** Shown at the end of a drive card's size line (its free space history). */
  volumeExtra?: (v: Volume) => ReactNode;
  /** Shown beside the drives heading (a link to the history). */
  drivesAction?: ReactNode;
}) {
  const local = volumes.filter((v) => !v.network);
  const network = volumes.filter((v) => v.network);
  const renderDrive = (v: Volume, index: number) => {
    const used = v.available && v.total > 0 ? (v.total - v.free) / v.total : 0;
    const nearlyFull = used > 0.9;
    return (
      <motion.button
        key={v.path}
        initial={{ opacity: 0, y: 6 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ ...PANEL_TRANSITION, delay: Math.min(index * 0.03, 0.18) }}
        whileHover={{ y: -1 }}
        whileTap={{ scale: 0.99 }}
        title={volumeHint(v)}
        onClick={() => {
          if (v.available) {
            onScan(v.path);
          } else {
            onRefresh();
          }
        }}
        className={`flex items-center gap-3.5 rounded-xl border px-4 py-3.5 text-left focus-ring transition-colors ${
          v.network
            ? "border-line/55 bg-raised/60 hover:border-line-strong hover:bg-raised"
            : "border-line/80 bg-raised hig-card hover:border-line-strong"
        }`}
      >
        <div
          className={`flex size-10 shrink-0 items-center justify-center rounded-lg bg-sunken ${
            nearlyFull ? "text-danger-text" : v.available ? "text-accent-text" : "text-fg-subtle"
          }`}
        >
          <VolumeIcon volume={v} className="size-5" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <div className={`min-w-0 flex-1 truncate font-semibold ${v.available ? "" : "text-fg-muted"}`}>
              <Name text={volumeName(v)} />
            </div>
            {nearlyFull && (
              <span className="shrink-0 rounded-full bg-danger/12 px-2 py-0.5 text-[11px] font-medium text-danger-text">
                {Math.round(used * 100)}% full
              </span>
            )}
            {v.available && volumeExtra?.(v)}
          </div>
          {v.available ? <UsageBar total={v.total} free={v.free} className="my-2" /> : <div className="my-2 h-2" />}
          <div className={`tabular truncate text-[12px] ${v.available ? "text-fg-subtle" : "text-warn-text"}`}>
            {volumeDetail(v)}
            {v.fs && ` · ${v.fs}`}
            {v.network && " · Network"}
          </div>
        </div>
      </motion.button>
    );
  };
  return (
    <div className="flex h-full overflow-auto bg-canvas">
      <div className="m-auto w-full max-w-3xl px-8 py-10">
        <motion.div initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={PANEL_TRANSITION}>
          <h1 className="text-[28px] leading-tight font-semibold tracking-[-0.025em]">What&apos;s taking up space?</h1>
          <p className="mt-1.5 text-[14px] text-fg-muted">
            Pick a drive or folder to scan, or drop a folder or saved scan (.diskvis) onto the window.
          </p>
        </motion.div>
        <div className="mt-8 mb-2.5 flex items-center gap-2">
          <h2 className="text-[12px] font-semibold text-fg-muted">
            {network.length > 0 ? "Local drives" : "Devices and drives"}
          </h2>
          <div className="flex-1" />
          {drivesAction}
        </div>
        <div className="grid gap-2.5 sm:grid-cols-2">
          {local.map((v, i) => renderDrive(v, i))}
          <motion.button
            initial={{ opacity: 0, y: 6 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ ...PANEL_TRANSITION, delay: Math.min(local.length * 0.03, 0.18) }}
            whileHover={{ y: -1 }}
            whileTap={{ scale: 0.99 }}
            onClick={onPickFolder}
            className="flex min-h-[78px] items-center gap-3.5 rounded-xl border border-dashed border-line-strong/70 px-4 py-3.5 text-left text-fg-muted focus-ring transition-colors hover:border-accent hover:bg-hover hover:text-accent-text active:bg-pressed"
          >
            <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-sunken/70">
              <FolderSearch className="size-5" strokeWidth={1.5} />
            </div>
            <div>
              <div className="font-semibold">Choose a folder…</div>
              <div className="text-[12px] text-fg-subtle">Scan any directory on disk</div>
            </div>
          </motion.button>
        </div>
        {network.length > 0 && (
          <>
            <h2 className="mt-6 mb-2.5 text-[12px] font-semibold text-fg-muted">Network drives</h2>
            <div className="grid gap-2.5 sm:grid-cols-2">
              {network.map((v, i) => renderDrive(v, local.length + 1 + i))}
            </div>
          </>
        )}
        {recent}
      </div>
    </div>
  );
}

/**
 * A tab between asking for a scan (or a saved scan) and its first answer,
 * and the window before it knows what to show: what is happening, and the
 * rough shape of what comes, instead of an empty window.
 */
export function Opening({ path }: { path: string | null }) {
  return (
    <div className="flex h-full bg-canvas">
      <div className="m-auto w-full max-w-3xl px-8 py-10">
        <div role="status" className="flex items-center gap-2.5 text-[14px] text-fg-muted">
          <LoaderCircle className="size-4 shrink-0 animate-spin text-accent" aria-hidden />
          <span className="min-w-0 truncate">
            {!path ? (
              "Starting…"
            ) : isSnapshotPath(path) ? (
              <>
                Opening the saved scan <Name text={baseName(path)} />…
              </>
            ) : (
              <>
                Starting the scan of <Name text={path} />…
              </>
            )}
          </span>
        </div>
        <div aria-hidden className="mt-8 grid gap-2 motion-safe:animate-pulse sm:grid-cols-2">
          {[0, 1, 2, 3].map((i) => (
            <div key={i} className="flex h-[74px] items-center gap-3.5 rounded-lg border border-line bg-raised px-4">
              <div className="size-8 rounded-md bg-track" />
              <div className="flex-1 space-y-2">
                <div className="h-2.5 w-1/2 rounded bg-track" />
                <div className="h-1.5 rounded bg-track" />
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
