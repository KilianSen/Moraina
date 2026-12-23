import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, FolderSearch, X, HardDrive, LoaderCircle, Network, Settings, TriangleAlert } from "lucide-react";
import { type LiveStatus, type Mode, type Progress, type RecentScan, type Volume, isMac, volumeName } from "../lib/api";
import { formatBytes, formatCount, formatDuration, middleEllipsis } from "../lib/format";
import { customWindowButtons, titleBarInset, useCompactToolbar, useWindowTitle } from "../lib/window";
import { AppMark, WindowButtons } from "./TitleBar";
import { RecentScansMenuItems } from "./RecentScans";
import { LiveIndicator } from "./LiveIndicator";
import { Name } from "./Name";
import { displayName } from "../lib/display";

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
      className={`no-drag inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md font-medium whitespace-nowrap focus-ring transition-colors ${
        compact ? "px-1.5" : "px-2.5"
      } ${
        primary
          ? "bg-accent text-on-accent shadow-sm hover:bg-accent-hover"
          : "border border-line-strong bg-raised text-fg shadow-xs hover:bg-hover active:bg-pressed"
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
  // Like Explorer: the accent color, red once the drive is nearly full.
  const color = used > 0.9 ? "bg-danger" : "bg-accent";
  return (
    <div className={`h-1.5 overflow-hidden rounded-full bg-track ${className}`}>
      <div className={`h-full rounded-full ${color}`} style={{ width: `${used * 100}%` }} />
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
  recentScans,
  onOpenScan,
  compact,
}: {
  volumes: Volume[];
  compact: boolean;
  onRefresh: () => void;
  /** newTab: Ctrl-click (Cmd-click) or middle-click opens a new tab. */
  onScan: (path: string, newTab: boolean) => void;
  recentScans?: RecentScan[];
  onOpenScan?: (path: string) => void;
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
        title="Scan a drive, or open a recent scan"
        onClick={() => {
          if (!open) {
            onRefresh();
          }
          setOpen(!open);
        }}
      />
      {open && (
        <div
          ref={listRef}
          role="menu"
          className="no-drag absolute top-8 left-0 z-20 max-h-[min(28rem,calc(100vh-4rem))] w-80 overflow-y-auto rounded-lg border border-zinc-200 bg-white p-1 shadow-xl dark:border-zinc-700 dark:bg-zinc-800"
        >
          {volumes.length === 0 && <div className="px-2.5 py-2 text-zinc-500">No drives found.</div>}
          {volumes.map((v) => (
            <button
              key={v.path}
              role="menuitem"
              title={v.available ? `${volumeHint(v) ?? `Scan ${v.path}`} · Ctrl+click: in a new tab` : volumeHint(v)}
              className={`flex w-full flex-col gap-1 rounded-md px-2.5 py-2 text-left outline-none hover:bg-zinc-100 focus-visible:bg-zinc-100 dark:hover:bg-zinc-700 dark:focus-visible:bg-zinc-700 ${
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
                  {v.network && <Network className="size-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />}
                  <span className="truncate">
                    <Name text={volumeName(v)} />
                  </span>
                </span>
                <span
                  className={`tabular shrink-0 text-[11px] ${
                    v.available ? "text-zinc-500 dark:text-zinc-400" : "text-amber-600 dark:text-amber-400"
                  }`}
                >
                  {volumeDetail(v)}
                </span>
              </div>
              {v.available && <UsageBar total={v.total} free={v.free} />}
            </button>
          ))}
          {recentScans && onOpenScan && (
            <RecentScansMenuItems
              scans={recentScans}
              onOpen={(path) => {
                setOpen(false);
                onOpenScan(path);
              }}
            />
          )}
        </div>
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
  /** Saved scans, listed in the Drives menu. */
  recentScans?: RecentScan[];
  onOpenScan?: (path: string) => void;
  onSettings: () => void;
  /**
   * Where the tab shown puts its own controls (stop or rescan, the Scans
   * menu, its path) and its search box: each tab keeps their state.
   */
  scanSlot: (el: HTMLElement | null) => void;
  searchSlot: (el: HTMLElement | null) => void;
}

/**
 * The toolbar is also the window's title bar (see TitleBar.tsx). Its controls
 * shrink to icons in a narrow window, and never push the caption buttons
 * out of it.
 */
export function Toolbar({ scanSlot, searchSlot, ...p }: ToolbarProps) {
  useWindowTitle(p.rootPath);
  const compact = useCompactToolbar();
  return (
    <header className={`drag titlebar flex h-(--titlebar-height) shrink-0 border-b border-line ${titleBarInset}`}>
      <div
        className={`flex min-w-0 flex-1 items-center gap-2 overflow-x-clip ${customWindowButtons ? "pr-2" : "pr-3"}`}
      >
        <div className="mr-1 flex shrink-0 items-center gap-1.5 font-semibold tracking-tight" title="DiskVis">
          <AppMark />
          {!compact && "DiskVis"}
        </div>
        <VolumeMenu
          volumes={p.volumes}
          compact={compact}
          onRefresh={p.onRefreshVolumes}
          onScan={p.onScan}
          recentScans={p.recentScans}
          onOpenScan={p.onOpenScan}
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
        <div ref={scanSlot} className="contents" />
        {/* Always some empty space to drag the window by. */}
        <div className="min-w-8 flex-1 self-stretch" />
        <div ref={searchSlot} className="contents" />
        <div
          role="radiogroup"
          aria-label="Sizes"
          className="no-drag flex shrink-0 rounded-md border border-line-strong bg-sunken p-0.5"
        >
          {(["size", "alloc"] as const).map((m) => (
            <button
              key={m}
              role="radio"
              aria-checked={p.mode === m}
              onClick={() => {
                p.onMode(m);
              }}
              onKeyDown={(e) => {
                if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
                  e.preventDefault();
                  const other = m === "size" ? "alloc" : "size";
                  p.onMode(other);
                  (
                    e.currentTarget.parentElement?.querySelector(`[data-mode="${other}"]`) as HTMLElement | null
                  )?.focus();
                }
              }}
              data-mode={m}
              tabIndex={p.mode === m ? 0 : -1}
              title={m === "size" ? "Logical file size" : "Space actually allocated on disk"}
              className={`rounded px-2.5 py-0.5 font-medium whitespace-nowrap focus-ring transition-colors ${
                p.mode === m ? "bg-raised text-fg shadow-sm" : "text-fg-muted hover:text-fg"
              }`}
            >
              {m === "size" ? "Size" : "On disk"}
            </button>
          ))}
        </div>
        <button
          className="no-drag flex size-7 shrink-0 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
          title={`Settings (${isMac ? "⌘" : "Ctrl+"},)`}
          aria-label="Settings"
          aria-haspopup="dialog"
          onClick={p.onSettings}
        >
          <Settings className="size-4" />
        </button>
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
          <span
            className="flex items-center gap-1 text-warn-text"
            title="Usually folders you have no permission to read"
          >
            · <TriangleAlert className="size-3.5" /> {formatCount(progress.errors)}{" "}
            {progress.errors === 1 ? "folder" : "folders"} could not be read
          </span>
        )}
      </span>
    );
  }
  return (
    <footer className="flex h-7 shrink-0 items-center overflow-hidden border-t border-line bg-canvas px-3 text-[12px] text-fg-muted">
      {content}
      <span className="ml-auto flex shrink-0 items-center gap-2 pl-3">
        {progress?.done && <LiveIndicator live={live ?? null} onStopWatching={onStopWatching} />}
        {badge && (
          <span
            className="shrink-0 rounded bg-amber-100 px-1.5 py-px text-[11px] font-semibold text-amber-800 dark:bg-amber-900/60 dark:text-amber-200"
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
  return (
    <div className="flex h-full overflow-auto bg-canvas">
      <div className="m-auto w-full max-w-3xl px-8 py-10">
        <h1 className="text-[28px] leading-tight font-semibold tracking-tight">What's taking up space?</h1>
        <p className="mt-1.5 text-[14px] text-fg-muted">Pick a drive or a folder to scan.</p>
        <div className="mt-8 mb-2 flex items-center gap-2">
          <h2 className="text-[12px] font-semibold text-fg-muted">Devices and drives</h2>
          <div className="flex-1" />
          {drivesAction}
        </div>
        <div className="grid gap-2 sm:grid-cols-2">
          {volumes.map((v) => (
            <button
              key={v.path}
              title={volumeHint(v)}
              onClick={() => {
                if (v.available) {
                  onScan(v.path);
                } else {
                  onRefresh();
                }
              }}
              className="flex items-center gap-3.5 rounded-lg border border-line bg-raised px-4 py-3.5 text-left focus-ring transition-colors hover:border-line-strong hover:bg-sunken active:bg-pressed"
            >
              <VolumeIcon
                volume={v}
                className={`size-8 shrink-0 ${v.available ? "text-fg-muted" : "text-fg-subtle"}`}
              />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <div className={`min-w-0 flex-1 truncate font-semibold ${v.available ? "" : "text-fg-muted"}`}>
                    <Name text={volumeName(v)} />
                  </div>
                  {v.available && volumeExtra?.(v)}
                </div>
                {v.available ? (
                  <UsageBar total={v.total} free={v.free} className="my-1.5" />
                ) : (
                  <div className="my-1.5 h-1.5" />
                )}
                <div className={`tabular truncate text-[12px] ${v.available ? "text-fg-subtle" : "text-warn-text"}`}>
                  {volumeDetail(v)}
                  {v.fs && ` · ${v.fs}`}
                  {v.network && " · network, slower to scan"}
                </div>
              </div>
            </button>
          ))}
          <button
            onClick={onPickFolder}
            className="flex min-h-[74px] items-center gap-3.5 rounded-lg border border-dashed border-line-strong px-4 py-3.5 text-left text-fg-muted focus-ring transition-colors hover:border-accent hover:bg-hover hover:text-accent-text active:bg-pressed"
          >
            <FolderSearch className="size-8 shrink-0" strokeWidth={1.5} />
            <span className="font-semibold">Choose a folder…</span>
          </button>
        </div>
        {recent}
      </div>
    </div>
  );
}
