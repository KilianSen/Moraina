import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { motion } from "motion/react";
import {
  ChevronDown,
  Command,
  FolderSearch,
  X,
  HardDrive,
  LineChart,
  LoaderCircle,
  Network,
  Settings,
  TriangleAlert,
} from "lucide-react";
import {
  type DriveVerdict,
  type LiveStatus,
  type Mode,
  type Progress,
  type Volume,
  isMac,
  volumeName,
} from "../lib/api";
import { VERDICT_LABEL, type VolumeHealth, healthAlerts, volumeHealth } from "../lib/health";
import { VERDICT_STYLE } from "../lib/verdictStyle";
import { HealthMark } from "./HealthMark";
import { formatBytes, formatCount, formatDuration, middleEllipsis } from "../lib/format";
import { COMPACT_TOOLBAR, customWindowButtons, useTitleBarInset, useToolbarRoom, useWindowTitle } from "../lib/window";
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
  notice,
}: {
  icon?: ReactNode;
  label: string;
  /** What a badge on the button says (the badge itself is in `icon`), for its name and tooltip. */
  notice?: string;
  /** After the label, e.g. a menu's chevron. */
  after?: ReactNode;
  compact?: boolean;
  onClick: (e: React.MouseEvent) => void;
  primary?: boolean;
  title?: string;
  /** For a button that opens a menu. */
  expanded?: boolean;
}) {
  const base = compact ? (title ? `${label}: ${title}` : label) : title;
  const tooltip = notice ? (base ? `${base}\n${notice}` : notice) : base;
  return (
    <button
      title={tooltip}
      aria-label={notice ? `${label} — ${notice}` : compact ? label : undefined}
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
  // Muted precision bar, shifting to refined crimson once the drive is nearly full.
  const color = used > 0.9 ? "bg-danger" : "bg-bar";
  return (
    <div className={`h-1.5 overflow-hidden rounded-full bg-track ${className}`}>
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

/**
 * The Drives button's badge: a dot on its icon, red when a drive should be
 * replaced soon, amber when one is to be watched; with what it says, for
 * the button's name and tooltip (the dot is hidden from screen readers).
 */
function healthBadge(volumes: Volume[], known: readonly DriveVerdict[]) {
  const alerts = healthAlerts(volumes, known);
  if (!alerts) {
    return null;
  }
  const notice = `Drive health: ${alerts.volumes
    .map(({ volume, health }) => `${volumeName(volume)} ${VERDICT_LABEL[health.level]}`)
    .join(", ")}`;
  return { level: alerts.level, notice };
}

function VolumeMenu({
  volumes,
  onRefresh,
  onScan,
  onHistory,
  onPickFolder,
  compact,
  knownHealth = [],
  onHealth,
}: {
  volumes: Volume[];
  compact: boolean;
  /** The drive health verdicts known (lib/knownHealth.ts): each drive shows its own. */
  knownHealth?: readonly DriveVerdict[];
  /** Opens Drive health at a drive's ID. */
  onHealth?: (id: string) => void;
  onRefresh: () => void;
  /** newTab: Ctrl-click (Cmd-click) or middle-click opens a new tab. */
  onScan: (path: string, newTab: boolean) => void;
  /** Opens "Free space over time". */
  onHistory?: () => void;
  /** In the menu too ("Choose a folder…") when the title bar has no room for a button of its own. */
  onPickFolder?: (newTab: boolean) => void;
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
    const items = [...(listRef.current?.querySelectorAll<HTMLButtonElement>("button[role=menuitem]") ?? [])];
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

  const healthOf = (v: Volume): VolumeHealth | null =>
    onHealth && v.available ? volumeHealth(v.path, knownHealth) : null;
  // A column for the marks when any drive has one, so that the rows line up.
  const marks = volumes.some((v) => healthOf(v));
  const badge = onHealth ? healthBadge(volumes, knownHealth) : null;

  return (
    <div ref={ref} className="relative" onKeyDown={onKeyDown}>
      <Button
        expanded={open}
        compact={compact}
        icon={
          <span className="relative flex">
            <HardDrive className="size-4" />
            {badge && (
              <span
                aria-hidden
                data-testid="drives-health-badge"
                className={`pointer-events-none absolute -top-1 -right-1 size-2 rounded-full ring-2 ring-(--dv-titlebar) ${
                  badge.level === "replace" ? "bg-danger" : "bg-warn"
                }`}
              />
            )}
          </span>
        }
        notice={badge?.notice}
        label="Drives"
        after={<ChevronDown className="size-3.5 opacity-60" />}
        title={onPickFolder ? "Scan a drive or a folder" : "Scan a drive"}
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
          className="no-drag absolute top-8 right-0 z-20 max-h-[min(28rem,calc(100vh-4rem))] w-80 origin-top-right overflow-y-auto rounded-xl border border-line/80 bg-raised/88 p-1 shadow-xl backdrop-blur-xl"
        >
          {volumes.length === 0 && <div className="px-2.5 py-2 text-fg-muted">No drives found.</div>}
          {volumes.map((v) => {
            const health = healthOf(v);
            const flagged = health && health.level !== "good";
            return (
              <div key={v.path} role="none" className="relative">
                <button
                  role="menuitem"
                  title={
                    v.available
                      ? `${volumeHint(v) ?? `Scan ${v.path}`} · ${isMac ? "⌘" : "Ctrl"}+click: in a new tab`
                      : volumeHint(v)
                  }
                  className={`flex w-full flex-col gap-1 rounded-md py-2 pl-2.5 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)] ${
                    marks ? "pr-9" : "pr-2.5"
                  } ${v.available ? "" : "opacity-60"}`}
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
                      {flagged && (
                        <span className={`shrink-0 text-[11px] font-semibold ${VERDICT_STYLE[health.level].text}`}>
                          · {VERDICT_LABEL[health.level]}
                        </span>
                      )}
                    </span>
                    <span
                      className={`tabular shrink-0 text-[11px] ${v.available ? "text-fg-muted" : "text-warn-text"}`}
                    >
                      {volumeDetail(v)}
                    </span>
                  </div>
                  {v.available && <UsageBar total={v.total} free={v.free} />}
                </button>
                {health && onHealth && (
                  <HealthMark
                    role="menuitem"
                    health={health}
                    name={volumeName(v)}
                    variant="icon"
                    className="absolute top-1/2 right-1.5 -translate-y-1/2"
                    onOpen={(id) => {
                      setOpen(false);
                      onHealth(id);
                    }}
                  />
                )}
              </div>
            );
          })}
          {(onPickFolder ?? onHistory) && <div role="separator" className="my-1 h-px bg-line" />}
          {onPickFolder && (
            <button
              role="menuitem"
              title={`Choose a folder to scan · ${isMac ? "⌘" : "Ctrl"}+click: in a new tab`}
              className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)]"
              onClick={(e) => {
                setOpen(false);
                onPickFolder(e.ctrlKey || e.metaKey);
              }}
            >
              <FolderSearch className="size-4 shrink-0 text-fg-muted" strokeWidth={1.75} />
              Choose a folder…
            </button>
          )}
          {onHistory && (
            <>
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
  /** The drive health verdicts known (lib/knownHealth.ts), for the Drives menu's marks and badge. */
  knownHealth?: readonly DriveVerdict[];
  /** Opens Drive health at a drive's ID. */
  onHealth?: (id: string) => void;
  /** Opens the Command Palette (⌘K / Ctrl+K). */
  onPalette?: () => void;
  onSettings: () => void;
  /** Shown on the settings button: an update is ready (UpdateBanner.tsx). */
  settingsBadge?: ReactNode;
  /** What the badge says, for the button's name and tooltip. */
  settingsNotice?: string;
  /** The tab strip (TabStrip.tsx): the open scans, between the app mark and the global controls. */
  tabs: ReactNode;
  /** How many tabs are open: they take room the buttons' labels then do without. */
  tabCount?: number;
  /**
   * Gets the place after the tabs where the tab shown puts its location
   * and actions (ScanView); null when it goes.
   */
  locationRef?: (el: HTMLElement | null) => void;
}

/**
 * The window's title bar (see TitleBar.tsx), and its only toolbar, in one
 * row as in Safari or Arc: the app mark, the tabs, the location of the tab
 * shown with its own actions (rescan, the Scans menu, search; ScanView puts
 * them here), then what applies to every tab (scan a drive or a folder, the
 * size mode, the palette, the settings) and the caption buttons.
 *
 * Narrower, or with more tabs, the labels go first (lib/window.ts: the tab's
 * actions, then the global buttons, leaving icons with tooltips), then the
 * tabs shrink and scroll and the path collapses its middle; the caption
 * buttons and the folder shown always stay. Empty space drags the window.
 */
export function Toolbar({ tabs, tabCount = 1, locationRef, ...p }: ToolbarProps) {
  useWindowTitle(p.rootPath);
  const compact = useToolbarRoom(tabCount) < COMPACT_TOOLBAR;
  const inset = useTitleBarInset();
  return (
    <header className={`drag titlebar relative flex h-(--titlebar-height) shrink-0 ${inset}`}>
      {/* The bar's bottom line; the tab shown covers it, joining its content. */}
      <div aria-hidden className="absolute inset-x-0 bottom-0 h-px bg-line" />
      <div className="flex min-w-0 flex-1 items-stretch gap-1 overflow-x-clip">
        <div className="flex shrink-0 items-center pr-1.5" title="Moraina">
          <AppMark />
          <span className="sr-only">Moraina</span>
        </div>
        {tabs}
        {/* The tab shown's location and actions; its empty space drags the window. */}
        <div
          ref={locationRef}
          className="flex min-w-64 flex-[1_1000_24rem] items-center pl-1 empty:min-w-0 empty:basis-0 min-[1200px]:min-w-96"
        />
        <div
          role="group"
          aria-label="All tabs"
          className={`flex shrink-0 items-center gap-1.5 pl-1.5 ${customWindowButtons ? "pr-2" : "pr-3"}`}
        >
          <span aria-hidden className="mr-0.5 h-4 w-px shrink-0 bg-line" />
          <VolumeMenu
            volumes={p.volumes}
            compact={compact}
            onRefresh={p.onRefreshVolumes}
            onScan={p.onScan}
            onHistory={p.onHistory}
            onPickFolder={compact ? p.onPickFolder : undefined}
            knownHealth={p.knownHealth}
            onHealth={p.onHealth}
          />
          {!compact && (
            <Button
              icon={<FolderSearch className="size-4" />}
              label="Folder…"
              onClick={(e) => {
                p.onPickFolder(e.ctrlKey || e.metaKey);
              }}
              title={`Choose a folder to scan · ${isMac ? "⌘" : "Ctrl"}+click: in a new tab`}
            />
          )}
          <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-line" />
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
          <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-line" />
          {p.onPalette && (
            <button
              className="no-drag flex size-7 shrink-0 items-center justify-center rounded-lg text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
              title={`Command palette (${isMac ? "⌘K" : "Ctrl+K"})`}
              aria-label="Command palette"
              aria-haspopup="dialog"
              onClick={p.onPalette}
            >
              <Command className="size-3.5" />
            </button>
          )}
          <button
            className="no-drag relative flex size-7 shrink-0 items-center justify-center rounded-lg text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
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
              title={`Usually folders you have no permission to read.${
                isMac ? " On macOS, most open up with Full Disk Access (System Settings > Privacy & Security)." : ""
              }${onShowErrors ? " Click to list them (is:error)." : ""}`}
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
            title="Moraina runs with elevated rights"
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

/**
 * A drive on the start screen. The drive's name is the button that scans
 * it, stretched over the whole card; the health mark lies above it, a
 * button of its own.
 */
function DriveCard({
  volume: v,
  hero,
  onScan,
  onRefresh,
  extra,
  health,
  onHealth,
}: {
  volume: Volume;
  /** The only local drive: a larger card. */
  hero: boolean;
  onScan: (path: string) => void;
  onRefresh: () => void;
  extra?: ReactNode;
  health: VolumeHealth | null;
  onHealth?: (id: string) => void;
}) {
  const detailId = useId();
  const used = v.available && v.total > 0 ? (v.total - v.free) / v.total : 0;
  const nearlyFull = used > 0.9;
  const scan = () => {
    if (v.available) {
      onScan(v.path);
    } else {
      onRefresh();
    }
  };
  const name = (className: string) => (
    <button
      title={volumeHint(v)}
      aria-describedby={detailId}
      onClick={scan}
      className={`drive-main min-w-0 truncate text-left outline-none after:absolute after:inset-0 after:rounded-xl ${className}`}
    >
      <Name text={volumeName(v)} />
    </button>
  );
  const mark = health && onHealth && (
    <HealthMark health={health} name={volumeName(v)} variant="chip" className="relative z-[1]" onOpen={onHealth} />
  );
  // Above the stretched button, so that its tooltip shows; a click on it scans all the same.
  const extraSlot = v.available && extra && (
    <span className="relative z-[1] flex shrink-0" onClick={scan}>
      {extra}
    </span>
  );
  const card =
    "relative rounded-xl border text-left transition-colors has-[.drive-main:active]:bg-pressed has-[.drive-main:focus-visible]:outline-2 has-[.drive-main:focus-visible]:outline-offset-[-2px] has-[.drive-main:focus-visible]:outline-accent";
  if (hero) {
    return (
      <div className={`${card} flex flex-col gap-2.5 border-line bg-raised p-4 hover:border-line-strong sm:col-span-2`}>
        <div className="flex items-center gap-3.5">
          <VolumeIcon volume={v} className={`size-5 shrink-0 ${v.available ? "text-fg-muted" : "text-fg-subtle"}`} />
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              {name("text-[14px] font-semibold")}
              {nearlyFull && (
                <span className="shrink-0 text-[11px] font-medium text-danger-text">
                  · {Math.round(used * 100)}% full
                </span>
              )}
              {mark}
            </div>
            <div id={detailId} className="tabular mt-0.5 text-[12px] text-fg-subtle">
              {v.available ? `${formatBytes(v.total - v.free)} used of ${formatBytes(v.total)}` : volumeDetail(v)}
              {v.fs && ` · ${v.fs}`}
            </div>
          </div>
          {v.available && (
            <div className="tabular shrink-0 text-right">
              <div className="text-[16px] leading-tight font-semibold text-fg">{formatBytes(v.free)}</div>
              <div className="text-[11px] text-fg-subtle">available</div>
            </div>
          )}
          {extraSlot}
        </div>
        {v.available && <UsageBar total={v.total} free={v.free} />}
      </div>
    );
  }
  return (
    <div
      className={`${card} flex items-center gap-3 px-4 py-3 ${
        v.network
          ? "border-line/60 bg-raised/50 hover:border-line-strong hover:bg-raised"
          : "border-line bg-raised hover:border-line-strong"
      }`}
    >
      <VolumeIcon volume={v} className={`size-4.5 shrink-0 ${v.available ? "text-fg-muted" : "text-fg-subtle"}`} />
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <div className="flex min-w-0 flex-1">{name(`font-medium ${v.available ? "text-fg" : "text-fg-muted"}`)}</div>
          {nearlyFull && (
            <span className="shrink-0 text-[11px] font-medium text-danger-text">{Math.round(used * 100)}%</span>
          )}
          {extraSlot}
        </div>
        {v.available ? <UsageBar total={v.total} free={v.free} className="my-1.5" /> : <div className="my-1.5 h-1.5" />}
        <div className="flex h-5 items-center gap-2">
          <div
            id={detailId}
            className={`tabular min-w-0 flex-1 truncate text-[12px] ${v.available ? "text-fg-subtle" : "text-warn-text"}`}
          >
            {volumeDetail(v)}
            {v.fs && ` · ${v.fs}`}
            {v.network && " · Network"}
          </div>
          {mark}
        </div>
      </div>
    </div>
  );
}

export function Welcome({
  volumes,
  onScan,
  onRefresh,
  onPickFolder,
  recent,
  volumeExtra,
  drivesAction,
  knownHealth = [],
  onHealth,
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
  /** The drive health verdicts known (lib/knownHealth.ts): each card shows its drive's. */
  knownHealth?: readonly DriveVerdict[];
  /** Opens Drive health at a drive's ID. */
  onHealth?: (id: string) => void;
}) {
  const local = volumes.filter((v) => !v.network);
  const network = volumes.filter((v) => v.network);
  const renderDrive = (v: Volume, hero = false) => (
    <DriveCard
      key={v.path}
      volume={v}
      hero={hero}
      onScan={onScan}
      onRefresh={onRefresh}
      extra={volumeExtra?.(v)}
      health={v.available ? volumeHealth(v.path, knownHealth) : null}
      onHealth={onHealth}
    />
  );
  return (
    <div className="flex h-full overflow-auto bg-canvas">
      <div className="m-auto w-full max-w-3xl px-8 py-6">
        <motion.div
          initial={{ opacity: 0, y: 4 }}
          animate={{ opacity: 1, y: 0 }}
          transition={PANEL_TRANSITION}
          className="flex flex-wrap items-baseline justify-between gap-2"
        >
          <div>
            <h1 className="text-[18px] leading-tight font-semibold tracking-[-0.015em]">Select a drive or folder</h1>
            <p className="mt-1 text-[12px] text-fg-subtle">
              Drop a folder or saved scan (.moraina) onto the window, or press{" "}
              <kbd className="rounded border border-line bg-sunken px-1 py-px font-sans text-[11px] text-fg-muted">
                {isMac ? "⌘K" : "Ctrl+K"}
              </kbd>{" "}
              for commands.
            </p>
          </div>
          <button
            onClick={onPickFolder}
            className="inline-flex h-7 items-center gap-1.5 rounded-lg border border-line bg-raised px-2.5 text-[12px] font-medium text-fg focus-ring transition-colors hover:border-line-strong hover:bg-hover active:bg-pressed"
          >
            <FolderSearch className="size-3.5 text-fg-muted" strokeWidth={1.75} /> Choose a folder…
          </button>
        </motion.div>
        <div className="mt-5 mb-2 flex items-center gap-2">
          <h2 className="text-[12px] font-semibold text-fg-muted">
            {network.length > 0 ? "Local drives" : "Devices and drives"}
          </h2>
          <div className="flex-1" />
          {drivesAction}
        </div>
        <div className="grid gap-2.5 sm:grid-cols-2">{local.map((v) => renderDrive(v, local.length === 1))}</div>
        {network.length > 0 && (
          <>
            <h2 className="mt-5 mb-2 text-[12px] font-semibold text-fg-muted">Network drives</h2>
            <div className="grid gap-2.5 sm:grid-cols-2">{network.map((v) => renderDrive(v))}</div>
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
