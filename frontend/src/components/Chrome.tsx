import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  ChevronDown,
  FolderSearch,
  X,
  HardDrive,
  LoaderCircle,
  Network,
  RefreshCw,
  Square,
  TriangleAlert,
} from "lucide-react";
import { type Mode, type Progress, type Volume, isMac } from "../lib/api";
import { formatBytes, formatCount, formatDuration, middleEllipsis } from "../lib/format";

export function Button({
  children,
  onClick,
  primary,
  title,
  expanded,
}: {
  children: ReactNode;
  onClick: () => void;
  primary?: boolean;
  title?: string;
  /** For a button that opens a menu. */
  expanded?: boolean;
}) {
  return (
    <button
      title={title}
      aria-haspopup={expanded === undefined ? undefined : "menu"}
      aria-expanded={expanded}
      onClick={onClick}
      className={`no-drag inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 font-medium transition-colors ${
        primary
          ? "bg-sky-600 text-white shadow-sm hover:bg-sky-500"
          : "border border-zinc-300 bg-white text-zinc-700 shadow-xs hover:bg-zinc-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
      }`}
    >
      {children}
    </button>
  );
}

function UsageBar({ total, free, className = "" }: { total: number; free: number; className?: string }) {
  const used = total > 0 ? (total - free) / total : 0;
  const color = used > 0.9 ? "bg-red-500" : used > 0.75 ? "bg-amber-500" : "bg-sky-500";
  return (
    <div className={`h-1.5 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-700 ${className}`}>
      <div className={`h-full rounded-full ${color}`} style={{ width: `${used * 100}%` }} />
    </div>
  );
}

function volumeName(v: Volume) {
  return v.label && v.label !== v.path ? `${v.label} (${v.path.replace(/\\$/, "")})` : v.path;
}

function VolumeIcon({ volume, className }: { volume: Volume; className: string }) {
  return volume.network ? <Network className={className} /> : <HardDrive className={className} />;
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
}: {
  volumes: Volume[];
  onRefresh: () => void;
  onScan: (path: string) => void;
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
        onClick={() => {
          if (!open) {
            onRefresh();
          }
          setOpen(!open);
        }}
      >
        <HardDrive className="size-4" /> Drives <ChevronDown className="size-3.5 opacity-60" />
      </Button>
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
              title={volumeHint(v)}
              className={`flex w-full flex-col gap-1 rounded-md px-2.5 py-2 text-left outline-none hover:bg-zinc-100 focus-visible:bg-zinc-100 dark:hover:bg-zinc-700 dark:focus-visible:bg-zinc-700 ${
                v.available ? "" : "opacity-60"
              }`}
              onClick={() => {
                if (v.available) {
                  setOpen(false);
                  onScan(v.path);
                } else {
                  onRefresh();
                }
              }}
            >
              <div className="flex w-full items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-1.5 font-medium">
                  {v.network && <Network className="size-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />}
                  <span className="truncate">
                    <bdi>{volumeName(v)}</bdi>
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
        </div>
      )}
    </div>
  );
}

interface ToolbarProps {
  volumes: Volume[];
  rootPath: string | null;
  scanning: boolean;
  mode: Mode;
  onMode: (m: Mode) => void;
  onRefreshVolumes: () => void;
  onScan: (path: string) => void;
  onPickFolder: () => void;
  onStop: () => void;
}

export function Toolbar(p: ToolbarProps) {
  const { rootPath } = p;
  return (
    <header
      className={`drag flex h-11 shrink-0 items-center gap-2 border-b border-zinc-200 bg-white/80 pr-3 dark:border-zinc-800 dark:bg-zinc-900 ${
        isMac ? "pl-20" : "pl-3"
      }`}
    >
      <div className="mr-1 flex items-center gap-1.5 font-semibold tracking-tight">
        <span className="grid size-5 grid-cols-2 gap-px overflow-hidden rounded">
          <span className="row-span-2 bg-sky-500" />
          <span className="bg-amber-400" />
          <span className="bg-emerald-500" />
        </span>
        DiskVis
      </div>
      <VolumeMenu volumes={p.volumes} onRefresh={p.onRefreshVolumes} onScan={p.onScan} />
      <Button onClick={p.onPickFolder}>
        <FolderSearch className="size-4" /> Folder…
      </Button>
      {rootPath &&
        (p.scanning ? (
          <Button onClick={p.onStop} title="Stop scanning (keeps what was read)">
            <Square className="size-3.5 fill-current" /> Stop
          </Button>
        ) : (
          <Button
            onClick={() => {
              p.onScan(rootPath);
            }}
            title="Scan this folder again"
          >
            <RefreshCw className="size-3.5" /> Rescan
          </Button>
        ))}
      {p.rootPath && (
        <span
          className="min-w-0 truncate px-1 font-mono text-[12px] text-zinc-600 dark:text-zinc-400"
          title={p.rootPath}
          dir="auto"
        >
          {p.rootPath}
        </span>
      )}
      <div className="flex-1" />
      <div className="no-drag flex rounded-md border border-zinc-300 bg-zinc-100 p-0.5 dark:border-zinc-700 dark:bg-zinc-800">
        {(["size", "alloc"] as const).map((m) => (
          <button
            key={m}
            onClick={() => {
              p.onMode(m);
            }}
            title={m === "size" ? "Logical file size" : "Space actually allocated on disk"}
            className={`rounded px-2.5 py-0.5 font-medium transition-colors ${
              p.mode === m
                ? "bg-white text-zinc-900 shadow-sm dark:bg-zinc-600 dark:text-white"
                : "text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200"
            }`}
          >
            {m === "size" ? "Size" : "On disk"}
          </button>
        ))}
      </div>
    </header>
  );
}

export function ProgressLine({ active }: { active: boolean }) {
  return (
    <div className="relative h-0.5 shrink-0 overflow-hidden bg-transparent">
      {active && <div className="absolute inset-0 origin-left animate-indeterminate bg-sky-500" />}
    </div>
  );
}

export function StatusBar({
  progress,
  mode,
  error,
  badge,
  onDismissError,
}: {
  progress: Progress | null;
  mode: Mode;
  error: string | null;
  /** Shown at the right, e.g. "Administrator" when running elevated. */
  badge?: string | null;
  onDismissError: () => void;
}) {
  let content: ReactNode = "Ready";
  const total = progress && (mode === "alloc" ? `${formatBytes(progress.alloc)} on disk` : formatBytes(progress.bytes));
  if (error) {
    content = (
      <span role="alert" className="flex min-w-0 flex-1 items-center gap-1.5 text-red-600 dark:text-red-400">
        <TriangleAlert className="size-3.5 shrink-0" />
        <span className="min-w-0 flex-1 truncate select-text" title={error}>
          {error}
        </span>
        <button
          className="flex size-5 shrink-0 items-center justify-center rounded text-zinc-500 hover:bg-zinc-200 hover:text-zinc-800 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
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
        <LoaderCircle className="size-3.5 shrink-0 animate-spin text-sky-500" />
        <span className="tabular shrink-0">
          Scanning… {formatCount(progress.files)} files · {formatCount(progress.dirs)} folders · {total} ·{" "}
          {formatDuration(progress.elapsedMs)}
        </span>
        <span className="min-w-0 truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
          {middleEllipsis(progress.current, 120)}
        </span>
      </span>
    );
  } else if (progress) {
    content = (
      <span className="tabular flex min-w-0 items-center gap-1.5 truncate">
        {progress.cancelled ? "Stopped. Partial results:" : "Scanned"} {formatCount(progress.files)} files and{" "}
        {formatCount(progress.dirs)} folders ({total}) in {formatDuration(progress.elapsedMs)}
        {progress.errors > 0 && (
          <span
            className="flex items-center gap-1 text-amber-600 dark:text-amber-400"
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
    <footer className="flex h-7 shrink-0 items-center overflow-hidden border-t border-zinc-200 bg-white/80 px-3 text-[12px] text-zinc-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400">
      {content}
      {badge && (
        <span
          className="ml-auto shrink-0 rounded bg-amber-100 px-1.5 py-px text-[11px] font-semibold text-amber-800 dark:bg-amber-900/60 dark:text-amber-200"
          title="DiskVis runs with elevated rights"
        >
          {badge}
        </span>
      )}
    </footer>
  );
}

export function Welcome({
  volumes,
  onScan,
  onRefresh,
  onPickFolder,
}: {
  volumes: Volume[];
  onScan: (path: string) => void;
  onRefresh: () => void;
  onPickFolder: () => void;
}) {
  return (
    <div className="flex h-full items-center justify-center overflow-auto p-8">
      <div className="w-full max-w-2xl">
        <h1 className="text-2xl font-semibold tracking-tight text-zinc-900 dark:text-white">What's taking up space?</h1>
        <p className="mt-1 text-zinc-500 dark:text-zinc-400">Pick a drive or a folder to scan.</p>
        <div className="mt-6 grid gap-3 sm:grid-cols-2">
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
              className={`group flex flex-col gap-2 rounded-xl border border-zinc-200 bg-white p-4 text-left shadow-xs transition hover:border-sky-400 hover:shadow-md dark:border-zinc-800 dark:bg-zinc-800/60 dark:hover:border-sky-500 ${
                v.available ? "" : "opacity-60"
              }`}
            >
              <div className="flex items-center gap-3">
                <div className="flex size-9 items-center justify-center rounded-lg bg-zinc-100 text-zinc-500 group-hover:bg-sky-500/10 group-hover:text-sky-600 dark:bg-zinc-700/60 dark:text-zinc-300">
                  <VolumeIcon volume={v} className="size-5" />
                </div>
                <div className="min-w-0">
                  <div className="truncate font-medium text-zinc-900 dark:text-zinc-100">
                    <bdi>{volumeName(v)}</bdi>
                  </div>
                  <div
                    className={`tabular text-[12px] ${
                      v.available ? "text-zinc-500 dark:text-zinc-400" : "text-amber-600 dark:text-amber-400"
                    }`}
                  >
                    {volumeDetail(v)}
                    {v.fs && ` · ${v.fs}`}
                    {v.network && " · network, slower to scan"}
                  </div>
                </div>
              </div>
              {v.available && <UsageBar total={v.total} free={v.free} />}
            </button>
          ))}
          <button
            onClick={onPickFolder}
            className="flex items-center gap-3 rounded-xl border border-dashed border-zinc-300 p-4 text-left text-zinc-500 transition hover:border-sky-400 hover:text-sky-600 dark:border-zinc-700 dark:text-zinc-400 dark:hover:border-sky-500 dark:hover:text-sky-400"
          >
            <div className="flex size-9 items-center justify-center rounded-lg bg-zinc-100 dark:bg-zinc-800">
              <FolderSearch className="size-5" />
            </div>
            <span className="font-medium">Choose a folder…</span>
          </button>
        </div>
      </div>
    </div>
  );
}
