import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import {
  CircleCheck,
  File,
  Grid3x3,
  HardDrive,
  Info,
  LoaderCircle,
  Play,
  RefreshCw,
  ShieldAlert,
  Square,
  TriangleAlert,
  X,
} from "lucide-react";
import {
  type Advice,
  type CellFile,
  Disk,
  type DiskMapCell,
  type DiskMapProgress,
  type DiskMapStatus,
  type DiskMapSummary,
  DiskmapProgress,
  type DriveInfo,
  DriveKind,
  type FileFrags,
} from "../lib/api";
import {
  CLASSES,
  type CellLayout,
  GAP,
  type Grid,
  NO_NODE,
  cellAt,
  cellRange,
  classColor,
  classLabel,
  decodeBytes,
  formatFragmentation,
  gridFor,
  gridOffset,
  legendClasses,
  mapBackground,
  stepCell,
} from "../lib/diskmap";
import { dirOf } from "../lib/duplicates";
import { formatBytes, formatCount, formatDuration } from "../lib/format";
import { useDarkMode, useDevicePixelRatio, useSize, useThrottled } from "../lib/hooks";
import type { Selection } from "../lib/selection";
import { displayName } from "../lib/display";
import { CommandBlock } from "./Insights";
import { EmptyState } from "./EmptyState";
import { Name } from "./Name";

const isWindows = navigator.userAgent.includes("Windows");
const adminName = isWindows ? "administrator" : "root";

/** The most fragmented files listed. */
const FRAGMENTED_LIMIT = 100;
/** How long the map waits after a resize before it asks for cells again. */
const RESIZE_DEBOUNCE = 200;
/** At most one redraw per this many ms while the pane is being resized. */
const RESIZE_THROTTLE = 100;
/** How long a change of selection waits before the map highlights it. */
const HIGHLIGHT_DEBOUNCE = 80;
/** How often the status is asked for while an analysis started elsewhere runs. */
const POLL_MS = 2000;
const TOOLTIP_WIDTH = 240;

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

const plural = (n: number, one: string, many = `${one}s`) => `${formatCount(n)} ${n === 1 ? one : many}`;

/** What identifies an analysis: the map is fetched again when it changes. */
const summaryKey = (s: DiskMapSummary | null | undefined) =>
  s ? `${s.elapsedMs}|${s.files}|${s.bytes}|${s.fragments}|${s.cancelled}` : "";

/** A cell the user clicked, in the map of `asked` cells it was picked from. */
interface CellRef {
  index: number;
  asked: number;
  cls: number;
  from: number;
  to: number;
}

type Pane = "overview" | "fragmented" | "cell";

interface Props {
  generation: number;
  rootId: number;
  rootPath: string;
  /** The tab is in the front: nothing is fetched while it is not. */
  active: boolean;
  /** True while a scan runs: the disk is mapped for a finished scan. */
  scanning: boolean;
  /** Changes when the tree changed (live refresh, trash): the map may be stale. */
  tick: number;
  sel: Selection;
  /** Offer to rescan as administrator (Windows, not elevated, the offer on). */
  canElevate: boolean;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  onError: (message: string) => void;
}

/**
 * Where the files of the scan lie on their volume, in the manner of a
 * defragmenter's cluster map, how fragmented they are, and what the
 * platform's own tools advise. DiskVis only reads here; it never moves data.
 * The analysis runs on demand and stays in the backend with the scan.
 */
export function DiskMap(props: Props) {
  const { generation, rootId, active, scanning, tick, sel, onError } = props;
  const [status, setStatus] = useState<DiskMapStatus | null>(null);
  // An AnalyzeDiskMap call of this view is running.
  const [own, setOwn] = useState(false);
  const [progress, setProgress] = useState<DiskMapProgress["progress"] | null>(null);
  const [pane, setPane] = useState<Pane>("overview");
  const [cell, setCell] = useState<CellRef | null>(null);
  const [fragmented, setFragmented] = useState<{ key: string; list: FileFrags[] } | null>(null);
  // False once unmounted: the parent remounts this for every scan (key).
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const refresh = useCallback(() => {
    Disk.DiskMapStatus(generation)
      .then((st) => {
        if (alive.current) {
          setStatus(st);
        }
      })
      .catch((e: unknown) => {
        if (alive.current) {
          onError(errorText(e));
        }
      });
  }, [generation, onError]);

  // When shown, when the scan finishes (mapping waits for it), and when the
  // tree changed (the map may be stale).
  useEffect(() => {
    if (active) {
      refresh();
    }
  }, [active, scanning, tick, refresh]);

  useEffect(
    () =>
      Events.On(DiskmapProgress, (ev) => {
        const p = ev.data;
        if (p.generation !== generation) {
          return;
        }
        setProgress(p.progress);
        if (p.progress.phase === "done") {
          refresh();
        }
      }),
    [generation, refresh],
  );

  // An analysis started before this view was shown: follow it until it ends.
  const elsewhere = !!status?.running && !own;
  useEffect(() => {
    if (!elsewhere || !active) {
      return;
    }
    const id = window.setInterval(refresh, POLL_MS);
    return () => {
      window.clearInterval(id);
    };
  }, [elsewhere, active, refresh]);

  const summary = status?.summary ?? null;
  const key = summaryKey(summary);
  // Again when the tree changed: files gone from it are left out.
  useEffect(() => {
    if (!active || !key) {
      return;
    }
    let live = true;
    Disk.DiskMapFragmented(generation, FRAGMENTED_LIMIT)
      .then((list) => {
        if (live) {
          setFragmented({ key, list: list ?? [] });
        }
      })
      .catch(console.error);
    return () => {
      live = false;
    };
  }, [generation, key, active, tick]);
  const fragList = fragmented?.key === key ? fragmented.list : null;

  const analyze = () => {
    setOwn(true);
    setProgress(null);
    setCell(null);
    Disk.AnalyzeDiskMap(generation)
      .then((st) => {
        if (alive.current) {
          setStatus(st);
        }
      })
      .catch((e: unknown) => {
        if (alive.current) {
          onError(errorText(e));
          refresh();
        }
      })
      .finally(() => {
        if (alive.current) {
          setOwn(false);
        }
      });
  };
  const stop = () => {
    void Disk.CancelDiskMap(generation);
  };

  // The selection, highlighted on the map; the root alone (nothing picked
  // yet) would light up every file.
  const highlight = useMemo(
    () =>
      [...sel.ids]
        .filter((id) => id !== rootId)
        .sort((a, b) => a - b)
        .join(","),
    [sel.ids, rootId],
  );

  const running = own || !!status?.running;
  const supported = status?.supported ?? true;
  const blocked = scanning ? "Wait for the scan to finish." : undefined;
  const advice = status?.advice ?? [];
  const showMap = supported && !!summary;
  // Btrfs: the fragmentation figures, but no map (the positions are no places on the disk).
  const noMapReason = summary?.noMapReason ?? "";
  const cellShown = cell && showMap && !noMapReason ? cell : null;

  return (
    <div className="flex h-full flex-col bg-canvas">
      <div className="shrink-0 space-y-2.5 border-b border-line bg-surface px-4 py-3">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          {supported &&
            status &&
            (running ? (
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
                title={blocked ?? "Read where the files of the scan lie on the disk. Nothing is moved."}
                onClick={analyze}
              >
                {summary ? <RefreshCw className="size-3.5" /> : <Play className="size-3.5" />}
                {summary ? "Analyze again" : "Analyze"}
              </button>
            ))}
          {status && <VolumeLine status={status} />}
        </div>
        {running && <ProgressLine progress={progress} />}
        {!running && showMap && status?.stale && (
          <div
            role="status"
            className="flex items-center gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-1.5 text-[12px] text-fg"
          >
            <TriangleAlert className="size-4 shrink-0 text-warn-text" />
            <span className="min-w-0 flex-1">
              <span className="font-medium">The folder changed since the analysis.</span>{" "}
              <span className="opacity-80">The map shows its files as they were then.</span>
            </span>
            <button
              className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 font-medium focus-ring hover:bg-sunken active:bg-pressed disabled:opacity-45"
              disabled={!!blocked}
              onClick={analyze}
            >
              <RefreshCw className="size-3.5" /> Refresh
            </button>
          </div>
        )}
      </div>

      {!status ? null : showMap ? (
        <>
          {noMapReason ? (
            <div className="min-h-0 flex-1 overflow-auto px-4 py-3">
              <div role="note" className="flex gap-3 rounded-lg border border-line bg-raised px-4 py-3">
                <Info className="mt-0.5 size-5 shrink-0 text-accent-text" strokeWidth={1.75} />
                <div>
                  <div className="font-semibold">No map for this filesystem</div>
                  <div className="mt-0.5 text-fg-muted">{noMapReason}</div>
                </div>
              </div>
            </div>
          ) : (
            <MapCanvas
              generation={generation}
              mapKey={key}
              hasBitmap={summary.hasBitmap}
              active={active}
              highlight={highlight}
              selectedCell={cellShown}
              onCell={(c) => {
                setCell(c);
                setPane("cell");
              }}
            />
          )}
          <div className="flex h-[42%] min-h-44 shrink-0 flex-col border-t border-line bg-surface">
            <PaneSwitch pane={pane} onPane={setPane} fragmentedCount={fragList?.length ?? null} hasCell={!!cellShown} />
            <div className="min-h-0 flex-1 overflow-auto">
              {pane === "overview" && (
                <div className="space-y-3 px-4 py-3">
                  <SummaryBlock
                    summary={summary}
                    elevated={status.elevated}
                    canElevate={props.canElevate}
                    generation={generation}
                    onError={onError}
                  />
                  <AdviceList advice={advice} onError={onError} />
                </div>
              )}
              {pane === "fragmented" && <FragmentedList list={fragList} summary={summary} {...props} />}
              {pane === "cell" &&
                (cellShown ? (
                  <CellPanel
                    key={`${cellShown.asked}:${cellShown.index}:${key}`}
                    cell={cellShown}
                    onClose={() => {
                      setCell(null);
                      setPane("overview");
                    }}
                    {...props}
                  />
                ) : (
                  <EmptyState icon={Grid3x3} title="Click a cell of the map" hint="Its files are listed here." />
                ))}
            </div>
          </div>
        </>
      ) : (
        <div className="min-h-0 flex-1 overflow-auto">
          <div className="space-y-3 px-4 py-4">
            {!supported ? (
              <div role="status" className="flex gap-3 rounded-lg border border-line bg-raised px-4 py-3">
                <Info className="mt-0.5 size-5 shrink-0 text-accent-text" strokeWidth={1.75} />
                <div>
                  <div className="font-semibold">No disk map for this volume</div>
                  <div className="mt-0.5 text-fg-muted">{status.reason}</div>
                </div>
              </div>
            ) : running ? (
              <div className="py-6 text-center text-fg-muted">Reading where the files lie on the disk…</div>
            ) : (
              <div className="py-2">
                <EmptyState
                  icon={Grid3x3}
                  title="See where the files lie on the disk"
                  hint="Analyze reads where each file of the scan is stored on the volume and how many pieces it is in, like a defragmenter's cluster map. DiskVis only reads; it never moves data."
                />
              </div>
            )}
            <AdviceList advice={advice} onError={onError} />
          </div>
        </div>
      )}
    </div>
  );
}

/** The volume, its filesystem and what is known about its drive. */
function VolumeLine({ status }: { status: DiskMapStatus }) {
  return (
    <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
      <HardDrive className="size-4 shrink-0 text-fg-subtle" strokeWidth={1.75} />
      <span className="font-semibold" title={displayName(status.volume)}>
        <Name text={status.volume || "Volume"} />
      </span>
      {status.fs && <span className="text-fg-muted">{status.fs}</span>}
      {status.network && <Chip>Network</Chip>}
      <DriveBadges drive={status.drive} error={status.driveError} />
    </div>
  );
}

function DriveBadges({ drive, error }: { drive: DriveInfo; error: string }) {
  const kind = drive.kind === DriveKind.KindSSD ? "SSD" : drive.kind === DriveKind.KindHDD ? "HDD" : "Unknown drive";
  const unknown = drive.kind !== DriveKind.KindSSD && drive.kind !== DriveKind.KindHDD;
  let trim: React.ReactNode = null;
  if (drive.trimLayer) {
    trim = (
      <Chip warn title={`The drive takes TRIM, but ${drive.trimLayer} does not pass it on`}>
        TRIM blocked
      </Chip>
    );
  } else if (drive.trimEnabled === false) {
    trim = (
      <Chip warn title="Windows does not send TRIM to this drive (DisableDeleteNotify)">
        TRIM off
      </Chip>
    );
  } else if (drive.trimEnabled === true) {
    trim = <Chip title="The system tells the drive which blocks are free">TRIM on</Chip>;
  } else if (drive.trimSupported === true) {
    trim = <Chip title="The drive accepts TRIM">TRIM supported</Chip>;
  } else if (drive.trimSupported === false && drive.kind === DriveKind.KindSSD) {
    trim = (
      <Chip warn title="The drive does not accept TRIM">
        No TRIM
      </Chip>
    );
  }
  return (
    <>
      <Chip
        strong={!unknown}
        title={unknown ? error || "The system does not say what kind of drive this is" : drive.device || undefined}
      >
        {kind}
      </Chip>
      {drive.bus && <Chip>{drive.bus}</Chip>}
      {drive.removable && <Chip>Removable</Chip>}
      {trim}
      {drive.model && (
        <span className="min-w-0 truncate text-[12px] text-fg-subtle" title={drive.device || undefined}>
          {drive.model}
        </span>
      )}
    </>
  );
}

function Chip({
  children,
  title,
  warn,
  strong,
}: {
  children: React.ReactNode;
  title?: string;
  warn?: boolean;
  strong?: boolean;
}) {
  return (
    <span
      title={title}
      className={`inline-flex shrink-0 items-center gap-1 rounded-full border px-1.5 text-[11px] leading-4 ${
        warn
          ? "border-warn/40 bg-warn/10 text-warn-text"
          : strong
            ? "border-line-strong font-medium text-fg"
            : "border-line-strong text-fg-muted"
      }`}
    >
      {children}
    </span>
  );
}

function ProgressLine({ progress: p }: { progress: DiskMapProgress["progress"] | null }) {
  const files = p?.phase === "files" || p?.phase === "done";
  const mft = p?.phase === "mft";
  const counted = files || (mft && p.filesTotal > 0);
  const frac = p && counted && p.filesTotal > 0 ? p.filesDone / p.filesTotal : 0;
  return (
    <div aria-live="polite">
      <div
        className="h-1 overflow-hidden rounded-full bg-track"
        role="progressbar"
        aria-label="Mapping the disk"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(frac * 100)}
      >
        {counted ? (
          <div className="h-full rounded-full bg-accent transition-[width]" style={{ width: `${frac * 100}%` }} />
        ) : (
          <div className="h-full w-1/3 animate-indeterminate rounded-full bg-accent" />
        )}
      </div>
      <div className="tabular mt-1.5 text-[12px] text-fg-muted">
        {p && files
          ? `Files ${formatCount(p.filesDone)} of ${formatCount(p.filesTotal)}`
          : p && mft
            ? `Reading the master file table: ${formatCount(p.filesDone)} of ${formatCount(p.filesTotal)} records`
            : p?.phase === "bitmap"
              ? "Reading volume bitmap…"
              : "Starting…"}
      </div>
    </div>
  );
}

function PaneSwitch({
  pane,
  onPane,
  fragmentedCount,
  hasCell,
}: {
  pane: Pane;
  onPane: (p: Pane) => void;
  fragmentedCount: number | null;
  hasCell: boolean;
}) {
  const panes: { id: Pane; label: string; disabled?: boolean }[] = [
    { id: "overview", label: "Overview" },
    {
      id: "fragmented",
      label: fragmentedCount ? `Most fragmented (${formatCount(fragmentedCount)})` : "Most fragmented",
    },
    { id: "cell", label: "Cell", disabled: !hasCell },
  ];
  return (
    <div className="flex h-9 shrink-0 items-center border-b border-line px-3">
      <div role="radiogroup" aria-label="Details" className="flex rounded-md border border-line-strong bg-sunken p-px">
        {panes.map((p) => {
          const on = p.id === pane;
          return (
            <button
              key={p.id}
              role="radio"
              aria-checked={on}
              disabled={p.disabled}
              onClick={() => {
                onPane(p.id);
              }}
              className={`h-[22px] rounded-[5px] px-2.5 text-[12px] font-medium whitespace-nowrap focus-ring disabled:opacity-40 ${
                on ? "bg-surface text-fg shadow-sm" : "text-fg-muted enabled:hover:text-fg"
              }`}
            >
              {p.label}
            </button>
          );
        })}
      </div>
    </div>
  );
}

function SummaryBlock({
  summary: s,
  elevated,
  canElevate,
  generation,
  onError,
}: {
  summary: DiskMapSummary;
  elevated: boolean;
  canElevate: boolean;
  generation: number;
  onError: (message: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const skipped = [
    s.resident > 0 && `${plural(s.resident, "small file")} stored inside the file table (nothing to map)`,
    s.unreadable > 0 && `${formatCount(s.unreadable)} that could not be read (in use or access denied)`,
  ].filter(Boolean);
  return (
    <div className="space-y-1">
      <div className="tabular text-[15px] text-fg">
        <span className="font-semibold">{formatFragmentation(s.percent)}</span>
        <span className="text-fg-muted">
          {" "}
          fragmented · {formatCount(s.fragmented)} of {plural(s.files, "file")} in pieces ·{" "}
          {plural(s.fragments, "fragment")}
        </span>
      </div>
      <div className="space-y-0.5 text-[12px] text-fg-subtle">
        {s.cancelled && (
          <div className="font-medium text-warn-text">Stopped early: the map shows the files read so far.</div>
        )}
        <div>
          {formatBytes(s.bytes)} of files mapped on a {formatBytes(s.total)} volume
          {s.hasBitmap && s.used > 0 && ` (${formatBytes(s.used)} in use)`}
          {s.clusterSize > 0 && ` · ${formatBytes(s.clusterSize)} clusters`} · in {formatDuration(s.elapsedMs)}
          {s.method === "mft" && " from the master file table"}.
          {s.fragmentedBytes > 0 && ` ${formatBytes(s.fragmentedBytes)} are in fragmented files.`}
        </div>
        {skipped.length > 0 && <div>Skipped: {skipped.join(", ")}.</div>}
      </div>
      {!s.hasBitmap && isWindows && !elevated && (
        <div className="mt-2 flex items-start gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-fg">
          <ShieldAlert className="mt-0.5 size-4 shrink-0 text-warn-text" />
          <span className="min-w-0 flex-1">
            <span className="font-medium">Free space is not shown.</span>{" "}
            <span className="opacity-80">
              Without administrator rights Windows does not tell where free space is, nor where files outside this scan
              lie: those cells show as “Free or other”. As administrator, the map shows both.
            </span>
          </span>
          {canElevate && (
            <button
              disabled={busy}
              onClick={() => {
                setBusy(true);
                Disk.RescanElevatedTabs(generation)
                  .catch((e: unknown) => {
                    onError(errorText(e));
                  })
                  .finally(() => {
                    setBusy(false);
                  });
              }}
              className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md bg-accent px-2.5 font-medium text-on-accent shadow-sm focus-ring hover:bg-accent-hover disabled:opacity-60"
            >
              {busy ? <LoaderCircle className="size-3.5 animate-spin" /> : <ShieldAlert className="size-3.5" />}
              Rescan as administrator
            </button>
          )}
        </div>
      )}
    </div>
  );
}

const ADVICE_ICONS = {
  ok: <CircleCheck className="size-4 text-emerald-600 dark:text-emerald-400" strokeWidth={1.75} />,
  info: <Info className="size-4 text-accent-text" strokeWidth={1.75} />,
  warn: <TriangleAlert className="size-4 text-warn-text" strokeWidth={1.75} />,
};

/** What the platform's own tools would do about the volume. */
function AdviceList({ advice, onError }: { advice: Advice[]; onError: (message: string) => void }) {
  if (advice.length === 0) {
    return null;
  }
  return (
    <section aria-label="Advice" className="space-y-2">
      <h3 className="text-[12px] font-semibold text-fg-muted">Advice</h3>
      {advice.map((a) => (
        <div key={`${a.level}:${a.title}`} className="flex gap-2.5 rounded-lg border border-line bg-raised px-3 py-2.5">
          <span className="mt-0.5 shrink-0">
            {a.level === "ok" || a.level === "warn" ? ADVICE_ICONS[a.level] : ADVICE_ICONS.info}
          </span>
          <div className="min-w-0 flex-1 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-semibold">{a.title}</span>
              {a.admin && (
                <Chip title={`Run it in a terminal opened as ${adminName}`}>
                  <ShieldAlert className="size-3" /> needs {adminName}
                </Chip>
              )}
            </div>
            <div className="text-[12px] text-fg-muted">{a.text}</div>
            {a.command && <CommandBlock command={a.command} onError={onError} />}
          </div>
        </div>
      ))}
    </section>
  );
}

/** Asks for the map in as many cells as fit, draws them and the highlight. */
function MapCanvas({
  generation,
  mapKey,
  hasBitmap,
  active,
  highlight,
  selectedCell,
  onCell,
}: {
  generation: number;
  /** Changes with every analysis. */
  mapKey: string;
  hasBitmap: boolean;
  active: boolean;
  /** The selected node IDs, comma-separated; "" for none. */
  highlight: string;
  selectedCell: CellRef | null;
  onCell: (c: CellRef) => void;
}) {
  const [boxRef, liveSize] = useSize<HTMLDivElement>();
  const { width, height } = useThrottled(liveSize, RESIZE_THROTTLE);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const overlayRef = useRef<HTMLCanvasElement>(null);
  const dark = useDarkMode();
  const dpr = useDevicePixelRatio();
  const want = gridFor(width, height);
  const { cols, rows, pitch } = want;

  // The cells, for the grid they were asked for.
  const [data, setData] = useState<{
    key: string;
    asked: number;
    grid: Grid;
    cells: Uint8Array;
    bytesPerCell: number;
    layout: CellLayout;
  } | null>(null);
  const hasData = useRef(false);
  useEffect(() => {
    const count = cols * rows;
    if (!active || count === 0 || !mapKey) {
      return;
    }
    let live = true;
    // The first map at once; after a resize, once it settles.
    const id = window.setTimeout(
      () => {
        Disk.DiskMapCells(generation, count)
          .then((r) => {
            if (live) {
              hasData.current = true;
              setData({
                key: mapKey,
                asked: count,
                grid: { cols, rows, count, pitch },
                cells: decodeBytes(r.cells).subarray(0, r.count),
                bytesPerCell: r.bytesPerCell,
                layout: { count: r.count, buckets: r.buckets, bucketBytes: r.bucketBytes, total: r.total },
              });
            }
          })
          .catch(console.error);
      },
      hasData.current ? RESIZE_DEBOUNCE : 0,
    );
    return () => {
      live = false;
      window.clearTimeout(id);
    };
  }, [generation, mapKey, active, cols, rows, pitch]);

  // The cells where the selection's data lies.
  const [lit, setLit] = useState<{ data: typeof data; highlight: string; bits: Uint8Array } | null>(null);
  useEffect(() => {
    if (!active || !data || !highlight) {
      return;
    }
    let live = true;
    const ids = highlight.split(",").map(Number);
    const id = window.setTimeout(() => {
      Disk.DiskMapHighlight(generation, ids, data.asked)
        .then((b) => {
          if (live) {
            setLit({ data, highlight, bits: decodeBytes(b) });
          }
        })
        .catch(console.error);
    }, HIGHLIGHT_DEBOUNCE);
    return () => {
      live = false;
      window.clearTimeout(id);
    };
  }, [generation, data, highlight, active]);
  const bits = highlight && lit?.data === data && lit.highlight === highlight ? lit.bits : null;
  const litCount = useMemo(() => (bits ? bits.reduce((n, b) => n + (b ? 1 : 0), 0) : 0), [bits]);

  const [hover, setHover] = useState<{ index: number; x: number; y: number } | null>(null);
  const hoverIndex = hover && data && hover.index < data.cells.length ? hover.index : -1;
  // The keyboard cursor: a cell of the grid it was moved in, shown while the map has the focus.
  const [cursor, setCursor] = useState<{ asked: number; index: number } | null>(null);
  const [focused, setFocused] = useState(false);
  // After a resize the map has another number of cells: the cursor keeps its place on the volume.
  const cursorIndex = !data
    ? 0
    : cursor
      ? Math.min(data.cells.length - 1, Math.floor((cursor.index * data.asked) / cursor.asked))
      : selectedCell?.asked === data.asked && selectedCell.index < data.cells.length
        ? selectedCell.index
        : 0;
  const keyboardIndex = focused && data && data.cells.length > 0 ? cursorIndex : -1;

  // The cells.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) {
      return;
    }
    const ctx = setupCanvas(canvas, width, height, dpr);
    if (!ctx) {
      return;
    }
    ctx.fillStyle = mapBackground(dark);
    ctx.fillRect(0, 0, width, height);
    if (!data) {
      return;
    }
    const { grid, cells } = data;
    const off = gridOffset(grid, cells.length, width, height);
    const side = grid.pitch - GAP;
    let last = -1;
    for (let i = 0; i < cells.length; i++) {
      const c = cells[i] ?? 0;
      if (c !== last) {
        ctx.fillStyle = classColor(c, dark);
        last = c;
      }
      ctx.fillRect(off.x + (i % grid.cols) * grid.pitch, off.y + Math.floor(i / grid.cols) * grid.pitch, side, side);
    }
  }, [data, width, height, dark, dpr]);

  // The highlight, the hovered and the clicked cell, drawn over the cells.
  useEffect(() => {
    const canvas = overlayRef.current;
    if (!canvas) {
      return;
    }
    const ctx = setupCanvas(canvas, width, height, dpr);
    if (!ctx || !data) {
      return;
    }
    const { grid, cells } = data;
    const off = gridOffset(grid, cells.length, width, height);
    const side = grid.pitch - GAP;
    const at = (i: number) => ({
      x: off.x + (i % grid.cols) * grid.pitch,
      y: off.y + Math.floor(i / grid.cols) * grid.pitch,
    });
    if (bits) {
      // Dim the rest, ring the selection's cells.
      ctx.fillStyle = dark ? "rgba(26,26,26,0.62)" : "rgba(235,235,235,0.68)";
      for (let i = 0; i < cells.length; i++) {
        if (!bits[i]) {
          const p = at(i);
          ctx.fillRect(p.x, p.y, side, side);
        }
      }
      ctx.strokeStyle = dark ? "#ffffff" : "#000000";
      ctx.lineWidth = 1;
      for (let i = 0; i < cells.length; i++) {
        if (bits[i]) {
          const p = at(i);
          ctx.strokeRect(p.x + 0.5, p.y + 0.5, side - 1, side - 1);
        }
      }
    }
    const ring = (i: number, color: string, w: number) => {
      const p = at(i);
      ctx.strokeStyle = color;
      ctx.lineWidth = w;
      ctx.strokeRect(p.x - w / 2, p.y - w / 2, side + w, side + w);
    };
    if (selectedCell?.asked === data.asked && selectedCell.index < cells.length) {
      ring(selectedCell.index, dark ? "#ffffff" : "#000000", 3);
      ring(selectedCell.index, dark ? "#60cdff" : "#0067c0", 2);
    }
    if (hoverIndex >= 0) {
      ring(hoverIndex, dark ? "rgba(255,255,255,0.9)" : "rgba(0,0,0,0.75)", 1);
    }
    if (keyboardIndex >= 0) {
      // The focus ring: wider than the clicked cell's, the accent on a contrasting edge.
      ring(keyboardIndex, dark ? "#ffffff" : "#000000", 5);
      ring(keyboardIndex, dark ? "#60cdff" : "#0067c0", 3);
    }
  }, [data, bits, selectedCell, hoverIndex, keyboardIndex, width, height, dark, dpr]);

  const cellUnder = (e: React.MouseEvent) => {
    if (!data) {
      return null;
    }
    const r = e.currentTarget.getBoundingClientRect();
    const x = e.clientX - r.left;
    const y = e.clientY - r.top;
    const off = gridOffset(data.grid, data.cells.length, width, height);
    return { index: cellAt(data.grid, data.cells.length, x - off.x, y - off.y), x, y };
  };
  const refOf = (index: number): CellRef | null =>
    data
      ? {
          index,
          asked: data.asked,
          cls: data.cells[index] ?? 0,
          ...cellRange(data.layout, index),
        }
      : null;
  // The tooltip: of the hovered cell, else of the keyboard cursor's.
  const cellPos = (index: number) => {
    if (!data) {
      return { x: 0, y: 0 };
    }
    const off = gridOffset(data.grid, data.cells.length, width, height);
    return {
      x: off.x + (index % data.grid.cols) * data.grid.pitch + data.grid.pitch - GAP,
      y: off.y + Math.floor(index / data.grid.cols) * data.grid.pitch + data.grid.pitch - GAP,
    };
  };
  const tip =
    hoverIndex >= 0 && hover
      ? { index: hoverIndex, x: hover.x, y: hover.y }
      : keyboardIndex >= 0
        ? { index: keyboardIndex, ...cellPos(keyboardIndex) }
        : null;
  const hovered = tip ? refOf(tip.index) : null;
  const describe = (c: CellRef) =>
    `Cell ${formatCount(c.index + 1)} of ${formatCount(data?.cells.length ?? 0)}: ${classLabel(c.cls)}, ` +
    `${formatBytes(c.from)} to ${formatBytes(c.to)} into the volume` +
    (bits?.[c.index] ? ", holds data of the selection" : "");
  const cursorRef = data && data.cells.length > 0 ? refOf(cursorIndex) : null;
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (!data || data.cells.length === 0) {
      return;
    }
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      const c = refOf(cursorIndex);
      if (c) {
        onCell(c);
      }
      return;
    }
    const page = Math.max(1, Math.floor(height / data.grid.pitch) - 1);
    const next = stepCell(cursorIndex, e.key, data.grid.cols, data.cells.length, page, e.ctrlKey || e.metaKey);
    if (next === null) {
      return;
    }
    e.preventDefault();
    setHover(null);
    setCursor({ asked: data.asked, index: next });
  };

  return (
    <div className="flex min-h-32 flex-1 flex-col">
      <div ref={boxRef} className="relative min-h-0 flex-1 overflow-hidden">
        <canvas ref={canvasRef} className="absolute inset-0" />
        <canvas
          ref={overlayRef}
          className="absolute inset-0 outline-none"
          tabIndex={0}
          role="application"
          aria-roledescription="disk map"
          aria-label={
            cursorRef
              ? `Disk map. ${describe(cursorRef)}. Arrow keys move between cells, Enter lists the files of the cell.`
              : "Disk map: where the files lie on the volume"
          }
          onFocus={() => {
            setFocused(true);
          }}
          onBlur={() => {
            setFocused(false);
          }}
          onKeyDown={onKeyDown}
          onMouseMove={(e) => {
            const hit = cellUnder(e);
            setHover(hit && hit.index >= 0 ? hit : null);
          }}
          onMouseLeave={() => {
            setHover(null);
          }}
          onClick={(e) => {
            const hit = cellUnder(e);
            const c = hit && hit.index >= 0 ? refOf(hit.index) : null;
            if (c) {
              setCursor({ asked: c.asked, index: c.index });
              onCell(c);
            }
          }}
        />
        {/* Announces the cell the keyboard moves to. */}
        <div className="sr-only" aria-live="polite">
          {keyboardIndex >= 0 && cursorRef ? describe(cursorRef) : ""}
        </div>
        {hovered && tip && (
          <div
            className="pointer-events-none absolute z-10 rounded-lg border border-line bg-raised px-3 py-2 shadow-[0_8px_24px_rgb(0_0_0/0.14)]"
            style={{ ...tooltipPosition(tip.x, tip.y, width, height), width: TOOLTIP_WIDTH }}
            aria-hidden="true"
          >
            <div className="flex items-center gap-1.5 font-semibold">
              <span className="size-3 shrink-0 rounded-[3px]" style={{ background: classColor(hovered.cls, dark) }} />
              {classLabel(hovered.cls)}
            </div>
            <div className="tabular mt-1.5 border-t border-line pt-1.5 text-[12px] text-fg-muted">
              {formatBytes(hovered.from)} – {formatBytes(hovered.to)} into the volume
            </div>
            {bits?.[hovered.index] ? (
              <div className="mt-0.5 text-[12px] text-accent-text">Holds data of the selection</div>
            ) : null}
            <div className="mt-0.5 text-[12px] text-fg-subtle">
              {hoverIndex >= 0 ? "Click to list its files" : "Enter lists its files"}
            </div>
          </div>
        )}
      </div>
      <div className="flex h-7 shrink-0 items-center gap-4 border-t border-line bg-canvas px-3 text-[12px] whitespace-nowrap text-fg-muted">
        <div className="flex min-w-0 flex-1 items-center gap-4 overflow-hidden">
          {legendClasses(hasBitmap).map((id) => {
            const c = CLASSES.find((x) => x.id === id);
            return (
              <span key={id} className="flex items-center gap-1.5" title={c?.hint}>
                <span
                  className="size-3 shrink-0 rounded-[3px] border border-line-strong"
                  style={{ background: classColor(id, dark) }}
                />
                {c?.label}
              </span>
            );
          })}
          {bits && (
            <span className="flex items-center gap-1.5">
              <span className="size-3 shrink-0 rounded-[3px] border border-fg" />
              Selection ({plural(litCount, "cell")})
            </span>
          )}
        </div>
        {data && data.bytesPerCell > 0 && (
          <span className="tabular hidden shrink-0 lg:inline">1 cell ≈ {formatBytes(data.bytesPerCell)}</span>
        )}
      </div>
    </div>
  );
}

function tooltipPosition(x: number, y: number, width: number, height: number) {
  const left = x + 16 + TOOLTIP_WIDTH > width ? x - 16 - TOOLTIP_WIDTH : x + 16;
  const top = Math.min(y + 16, height - 96);
  return { left: Math.max(4, left), top: Math.max(4, top) };
}

function setupCanvas(canvas: HTMLCanvasElement, width: number, height: number, dpr: number) {
  const w = Math.round(width * dpr);
  const h = Math.round(height * dpr);
  if (canvas.width !== w || canvas.height !== h) {
    canvas.width = w;
    canvas.height = h;
    canvas.style.width = `${width}px`;
    canvas.style.height = `${height}px`;
  }
  const ctx = canvas.getContext("2d");
  if (!ctx) {
    return null;
  }
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, width, height);
  return ctx;
}

/** A file of the map: selectable in the tree unless it is not a scan node. */
interface Row {
  id: number;
  path: string;
  right: React.ReactNode;
}

/** A list of files; clicking one selects it in the tree. */
function FileList({
  rows,
  rootPath,
  label,
  sel,
  onSelect,
  onContextMenu,
}: {
  rows: Row[];
  rootPath: string;
  label: string;
  sel: Selection;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
}) {
  const selectable = rows.filter((r) => r.id !== NO_NODE);
  const onKeyDown = (e: React.KeyboardEvent) => {
    const step = e.key === "ArrowDown" ? 1 : e.key === "ArrowUp" ? -1 : 0;
    if (!step || selectable.length === 0) {
      return;
    }
    e.preventDefault();
    const i = selectable.findIndex((r) => r.id === sel.cursor);
    const next = selectable[i < 0 ? 0 : Math.max(0, Math.min(selectable.length - 1, i + step))];
    if (next) {
      onSelect(next.id);
    }
  };
  return (
    <div role="listbox" tabIndex={0} aria-label={label} className="py-1 outline-none" onKeyDown={onKeyDown}>
      {rows.map((r) => {
        const node = r.id !== NO_NODE;
        const selected = node && sel.ids.has(r.id);
        const dir = dirOf(r.path);
        const rel = dir.startsWith(rootPath) ? dir.slice(rootPath.length).replace(/^[\\/]/, "") : dir;
        return (
          <div
            // A file outside the scan has no node id, but its path is unique.
            key={node ? r.id : r.path}
            role="option"
            aria-selected={selected}
            aria-disabled={!node}
            title={node ? displayName(r.path) : `${displayName(r.path)}\nNot part of the scan`}
            className={`flex h-11 cursor-default items-center gap-2 px-3 ${
              selected ? "bg-select" : node ? "hover:bg-hover" : "opacity-70"
            }`}
            onClick={() => {
              if (node) {
                onSelect(r.id);
              }
            }}
            onContextMenu={(e) => {
              if (node) {
                onSelect(r.id);
                onContextMenu(e, r.id);
              } else {
                e.preventDefault();
              }
            }}
          >
            <File className="size-4 shrink-0 text-fg-subtle" strokeWidth={1.75} />
            <div className="min-w-0 flex-1">
              <div className="truncate">
                <Name text={r.path.slice(dir.length).replace(/^[\\/]/, "") || r.path} />
              </div>
              <div className="truncate text-[12px] text-fg-subtle">
                {node ? <Name text={rel || dir} /> : "Filesystem metadata, not part of the scan"}
              </div>
            </div>
            {r.right}
          </div>
        );
      })}
    </div>
  );
}

function FragmentedList({
  list,
  summary,
  rootPath,
  sel,
  onSelect,
  onContextMenu,
}: Props & { list: FileFrags[] | null; summary: DiskMapSummary }) {
  if (!list) {
    return null;
  }
  if (list.length === 0 || summary.fragmented === 0) {
    return <EmptyState icon={CircleCheck} title="No fragmented files" hint="Every mapped file is in one piece." />;
  }
  const rows: Row[] = list
    .filter((f) => f.fragments > 1)
    .map((f) => ({
      id: f.id,
      path: f.path,
      right: (
        <>
          <span className="tabular w-24 shrink-0 text-right text-[12px] text-fg-muted">
            {plural(f.fragments, "piece")}
          </span>
          <span className="tabular w-20 shrink-0 text-right font-semibold">{formatBytes(f.bytes)}</span>
        </>
      ),
    }));
  return (
    <FileList
      rows={rows}
      rootPath={rootPath}
      label="Most fragmented files"
      sel={sel}
      onSelect={onSelect}
      onContextMenu={onContextMenu}
    />
  );
}

/** The files with data in a cell, the most bytes in it first. */
function CellPanel({
  generation,
  tick,
  cell,
  rootPath,
  sel,
  onSelect,
  onContextMenu,
  onClose,
}: Props & { cell: CellRef; onClose: () => void }) {
  const dark = useDarkMode();
  const [info, setInfo] = useState<DiskMapCell | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Again when the tree changed: files gone from it are left out.
  useEffect(() => {
    let live = true;
    Disk.DiskMapCell(generation, cell.index, cell.asked)
      .then((d) => {
        if (live) {
          setInfo(d);
        }
      })
      .catch((e: unknown) => {
        if (live) {
          setError(errorText(e));
        }
      });
    return () => {
      live = false;
    };
  }, [generation, cell, tick]);
  const files: CellFile[] = info?.files ?? [];
  const more = info ? info.total - files.length : 0;
  const rows: Row[] = files.map((f) => ({
    id: f.id,
    path: f.path,
    right: (
      <>
        {f.fragments > 1 && (
          <span className="tabular w-20 shrink-0 text-right text-[12px] text-danger-text">
            {plural(f.fragments, "piece")}
          </span>
        )}
        <span
          className="tabular w-24 shrink-0 text-right text-[12px] text-fg-muted"
          title={`${formatBytes(f.inCell)} of its ${formatBytes(f.bytes)} lie in this cell`}
        >
          {formatBytes(f.inCell)} here
        </span>
      </>
    ),
  }));
  return (
    <div>
      <div className="flex items-center gap-2 px-4 pt-2.5 pb-1.5">
        <span className="size-3 shrink-0 rounded-[3px]" style={{ background: classColor(cell.cls, dark) }} />
        <span className="font-semibold">{classLabel(cell.cls)}</span>
        <span className="tabular min-w-0 truncate text-[12px] text-fg-muted">
          {formatBytes(info?.from ?? cell.from)} – {formatBytes(info?.to ?? cell.to)} into the volume
        </span>
        <button
          className="ml-auto flex size-6 shrink-0 items-center justify-center rounded-md text-fg-subtle focus-ring hover:bg-hover hover:text-fg"
          title="Close"
          aria-label="Close"
          onClick={onClose}
        >
          <X className="size-3.5" />
        </button>
      </div>
      {error ? (
        <div className="px-4 py-2 text-[12px] text-danger-text">{error}</div>
      ) : !info ? null : files.length === 0 ? (
        <div className="px-4 py-2 text-[12px] text-fg-subtle">No file of the scan has data here.</div>
      ) : (
        <>
          <FileList
            rows={rows}
            rootPath={rootPath}
            label="Files in this cell"
            sel={sel}
            onSelect={onSelect}
            onContextMenu={onContextMenu}
          />
          {more > 0 && (
            <div className="flex h-8 items-center px-4 text-[12px] text-fg-subtle">
              …and {plural(more, "more file")}
            </div>
          )}
        </>
      )}
    </div>
  );
}
