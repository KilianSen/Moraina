import { useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  ChevronDown,
  CircleCheck,
  CircleHelp,
  Eye,
  EyeOff,
  HardDrive,
  HeartPulse,
  LoaderCircle,
  OctagonAlert,
  RefreshCw,
  ShieldAlert,
  TriangleAlert,
  X,
} from "lucide-react";
import { DriveKind, Health, type HealthReport, type HealthSample, type SmartAttribute } from "../lib/api";
import { niceRange, niceTicks } from "../lib/chart";
import { formatBytes, formatCount } from "../lib/format";
import {
  type HealthStatus,
  type Point,
  STATUS_LABEL,
  formatPowerOn,
  formatReadAgo,
  formatWearRate,
  formatWriteRate,
  healthStatus,
  lifeText,
  protocolLabel,
  seriesOf,
  sourceLabel,
  tempLevel,
  wearSourceLabel,
  writesPerDay,
} from "../lib/health";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import { AdviceList, Chip } from "./Advice";
import { SelfTest } from "./SelfTest";
import { TimeChart } from "./TimeChart";

/** How many days of history the charts cover, and at most how many samples. */
const HISTORY_DAYS = 90;
const HISTORY_POINTS = 200;
/** How often "read N min ago" is brought up to date. */
const TICK_MS = 30_000;
const CHART_H = 150;
const CHART_MARGIN = { top: 10, right: 16, bottom: 26, left: 64 };

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

const nowSeconds = () => Math.floor(Date.now() / 1000);

const day = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });
const dayTime = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
});

/** What restarting as administrator would do, for a drive's volume; null where it is not offered. */
export type ElevateOffer = (volume: string) => { label: string; hint: string; run: () => Promise<void> } | null;

const STATUS_STYLE: Record<HealthStatus, { chip: string; icon: React.ReactNode; small: React.ReactNode }> = {
  good: {
    chip: "border-emerald-600/30 bg-emerald-600/10 text-emerald-700 dark:text-emerald-400",
    icon: <CircleCheck className="size-4" strokeWidth={2} />,
    small: <CircleCheck className="size-3" strokeWidth={2} />,
  },
  warning: {
    chip: "border-warn/40 bg-warn/10 text-warn-text",
    icon: <TriangleAlert className="size-4" strokeWidth={2} />,
    small: <TriangleAlert className="size-3" strokeWidth={2} />,
  },
  failing: {
    chip: "border-danger/40 bg-danger/10 text-danger-text",
    icon: <OctagonAlert className="size-4" strokeWidth={2} />,
    small: <OctagonAlert className="size-3" strokeWidth={2} />,
  },
  unknown: {
    chip: "border-line-strong bg-sunken text-fg-muted",
    icon: <CircleHelp className="size-4" strokeWidth={2} />,
    small: <CircleHelp className="size-3" strokeWidth={2} />,
  },
};

const STATUS_HINT: Record<HealthStatus, string> = {
  good: "The drive reports no problems",
  warning: "Something needs attention: see the advice",
  failing: "The drive reports that it is failing or about to",
  unknown: "Its health data could not be read",
};

function StatusBadge({ status }: { status: HealthStatus }) {
  return (
    <span
      title={STATUS_HINT[status]}
      className={`inline-flex shrink-0 items-center gap-1 rounded-full border px-2 py-0.5 text-[12px] font-semibold ${STATUS_STYLE[status].chip}`}
    >
      {STATUS_STYLE[status].small}
      {STATUS_LABEL[status]}
    </span>
  );
}

/** A drive's name: its model, or its device. */
const driveTitle = (r: HealthReport) => r.health.model || r.drive.model || r.device || "Drive";

/**
 * The disk map's compact health badge for the drive a scan is on: read in
 * the background when the tab is shown, never holding up the map. Nothing
 * shows for a folder on no drive whose health can be read.
 */
export function DriveHealthBadge({
  path,
  active,
  onOpen,
}: {
  path: string;
  active: boolean;
  /** Opens the drive health panel at this drive. */
  onOpen?: (id: string) => void;
}) {
  const [report, setReport] = useState<{ path: string; r: HealthReport | null } | null>(null);
  // The path last answered for: asked once, not each time the tab is shown.
  const done = useRef("");
  // The latest request: only its answer counts, so that a late answer for
  // a path left meanwhile neither shows nor marks that path as done. (An
  // answer for the same path, arriving after the tab was hidden, is
  // still right and is kept.)
  const request = useRef(0);
  useEffect(() => {
    if (!active || !path || done.current === path) {
      return;
    }
    const id = ++request.current;
    const answer = (r: HealthReport | null) => {
      if (id !== request.current) {
        return;
      }
      done.current = path;
      setReport({ path, r });
    };
    Health.DriveHealth(path)
      .then((r) => {
        answer(r);
      })
      .catch(() => {
        // Not on a drive whose health can be read: no badge.
        answer(null);
      });
  }, [path, active]);

  const r = report?.path === path ? report.r : null;
  if (!r) {
    return null;
  }
  const status = healthStatus(r.health, r.advice);
  const h = r.health;
  const facts = [
    h.temperature !== null && `${h.temperature} °C`,
    h.percentUsed !== null && `${h.percentUsed}% of rated endurance used`,
  ].filter(Boolean);
  const title = `Drive health: ${STATUS_LABEL[status]} (${driveTitle(r)})${facts.length ? `\n${facts.join(" · ")}` : ""}${
    onOpen ? "\nClick for the details" : ""
  }`;
  const className = `inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border px-2 text-[12px] font-medium ${STATUS_STYLE[status].chip}`;
  const body = (
    <>
      <HeartPulse className="size-3.5" strokeWidth={2} />
      Health: {STATUS_LABEL[status]}
    </>
  );
  return onOpen ? (
    <button
      title={title}
      className={`${className} focus-ring hover:brightness-95 active:brightness-90`}
      onClick={() => {
        onOpen(r.id);
      }}
    >
      {body}
    </button>
  ) : (
    <span title={title} className={className}>
      {body}
    </span>
  );
}

/**
 * "Drive health": a dialog with every physical drive, what it says about
 * itself, advice, its SMART attributes and the history of its wear.
 * initialId, a drive's ID, opens with that drive expanded.
 */
export function HealthSheet({
  initialId,
  elevate,
  onOpenSettings,
  onClose,
}: {
  initialId?: string;
  elevate: ElevateOffer | null;
  /** Opens Settings > Integration, where the disk history is turned on. */
  onOpenSettings: () => void;
  onClose: () => void;
}) {
  const titleId = useId();
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({ onClose });
  const [reports, setReports] = useState<HealthReport[] | null>(null);
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState<Set<string>>(() => new Set(initialId ? [initialId] : []));
  const [now, setNow] = useState(nowSeconds);

  const load = (fresh: boolean) => {
    setBusy(true);
    setError(null);
    (fresh ? Health.RefreshHealth() : Health.DrivesHealth())
      .then((list) => {
        const rs = list ?? [];
        setReports(rs);
        setNow(nowSeconds());
        // A single drive is shown with its details.
        const only = rs.length === 1 ? rs[0] : undefined;
        if (only) {
          setOpen((o) => (o.has(only.id) ? o : new Set([...o, only.id])));
        }
      })
      .catch((e: unknown) => {
        setError(errorText(e));
      })
      .finally(() => {
        setBusy(false);
      });
  };
  const loadRef = useRef(load);
  useEffect(() => {
    loadRef.current(false);
  }, []);

  useEffect(() => {
    const id = window.setInterval(() => {
      setNow(nowSeconds());
    }, TICK_MS);
    return () => {
      window.clearInterval(id);
    };
  }, []);

  // Bring the drive asked for into view once it is listed.
  const scrolled = useRef(false);
  useEffect(() => {
    if (!initialId || !reports || scrolled.current) {
      return;
    }
    scrolled.current = true;
    document.getElementById(`${titleId}-${initialId}`)?.scrollIntoView({ block: "start" });
  }, [initialId, reports, titleId]);

  const readAt = reports && reports.length > 0 ? Math.min(...reports.map((r) => r.readAt)) : 0;

  return createPortal(
    <div
      ref={modalRef}
      className={`${MODAL_OVERLAY} flex items-center justify-center bg-black/25 p-6 dark:bg-black/45`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
      onKeyDown={onModalKey}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="flex max-h-full w-[min(860px,100%)] flex-col overflow-hidden rounded-xl border border-line bg-canvas shadow-[0_8px_48px_rgb(0_0_0/0.25)]"
      >
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-line bg-surface px-4">
          <HeartPulse className="size-4 text-fg-muted" />
          <h2 id={titleId} className="text-[15px] font-semibold">
            Drive health
          </h2>
          {readAt > 0 && (
            <span className="tabular ml-1 text-[12px] text-fg-subtle" title={dayTime.format(new Date(readAt * 1000))}>
              {formatReadAgo(readAt, now)}
            </span>
          )}
          <div className="flex-1" />
          <button
            disabled={busy}
            onClick={() => {
              load(true);
            }}
            title="Read every drive again"
            className="inline-flex h-7 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed disabled:opacity-60"
          >
            {busy ? <LoaderCircle className="size-3.5 animate-spin" /> : <RefreshCw className="size-3.5" />}
            Refresh
          </button>
          <button
            className="flex size-8 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
            title="Close (Esc)"
            aria-label="Close"
            onClick={onClose}
          >
            <X className="size-4" />
          </button>
        </header>
        <div className="min-h-0 space-y-3 overflow-y-auto px-5 py-4">
          {error && (
            <div role="alert" className="flex items-center gap-1.5 text-[12px] font-medium text-danger-text">
              <TriangleAlert className="size-3.5 shrink-0" /> {error}
            </div>
          )}
          {reports === null ? (
            <div className="flex h-48 flex-col items-center justify-center gap-2 text-center text-fg-muted">
              {busy && <LoaderCircle className="size-5 animate-spin text-fg-subtle" />}
              <span>{busy ? "Reading the drives… this can take a few seconds." : "The drives could not be read."}</span>
            </div>
          ) : reports.length === 0 ? (
            <div className="flex h-48 items-center justify-center text-center text-fg-muted">
              No local drive whose health can be read was found.
            </div>
          ) : (
            reports.map((r) => (
              <DriveCard
                key={r.id || r.device}
                anchor={`${titleId}-${r.id}`}
                report={r}
                now={now}
                expanded={open.has(r.id)}
                onToggle={() => {
                  setOpen((o) => {
                    const next = new Set(o);
                    if (!next.delete(r.id)) {
                      next.add(r.id);
                    }
                    return next;
                  });
                }}
                elevate={elevate}
                onOpenSettings={onOpenSettings}
                onError={setError}
              />
            ))
          )}
          {reports && reports.length > 0 && (
            <p className="pt-1 text-[11px] text-fg-subtle">
              Moraina only reads what the drives say about themselves; it never writes to them.
            </p>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}

type Tone = "ok" | "warn" | "danger";

const TONE_TEXT: Record<Tone, string> = { ok: "text-fg", warn: "text-warn-text", danger: "text-danger-text" };

/** One figure of a drive: a label, its value with units, and a line under it. */
function Figure({
  label,
  value,
  sub,
  tone = "ok",
  title,
  children,
}: {
  label: string;
  value: React.ReactNode;
  sub?: React.ReactNode;
  tone?: Tone;
  title?: string;
  children?: React.ReactNode;
}) {
  return (
    <div title={title} className="min-w-0 rounded-md border border-line bg-surface px-3 py-2">
      <div className="truncate text-[11px] font-medium text-fg-subtle">{label}</div>
      <div className={`tabular truncate text-[15px] font-semibold ${TONE_TEXT[tone]}`}>{value}</div>
      {children}
      {sub && <div className="truncate text-[11px] text-fg-muted">{sub}</div>}
    </div>
  );
}

/** A count that should be zero: warns when it is not. */
function counterFigure(label: string, v: number | null, hint: string, tone: Tone = "warn") {
  if (v === null) {
    return null;
  }
  return <Figure key={label} label={label} value={formatCount(v)} tone={v > 0 ? tone : "ok"} title={hint} />;
}

function DriveCard({
  anchor,
  report: r,
  now,
  expanded,
  onToggle,
  elevate,
  onOpenSettings,
  onError,
}: {
  anchor: string;
  report: HealthReport;
  now: number;
  expanded: boolean;
  onToggle: () => void;
  elevate: ElevateOffer | null;
  onOpenSettings: () => void;
  onError: (message: string) => void;
}) {
  const h = r.health;
  const status = healthStatus(h, r.advice);
  const hdd = r.drive.kind === DriveKind.KindHDD;
  const kind = r.drive.kind === DriveKind.KindSSD ? "SSD" : hdd ? "HDD" : null;
  const proto = protocolLabel(h.protocol);
  const volumes = r.volumes ?? [];
  const attrs = h.attributes ?? [];
  const detailsId = `${anchor}-details`;

  const figures: React.ReactNode[] = [];
  if (h.temperature !== null) {
    const level = tempLevel(h.temperature, h.tempWarning, h.tempCritical, hdd);
    const limits = [
      h.tempWarning !== null && h.tempWarning > 0 && `warning at ${h.tempWarning} °C`,
      h.tempCritical !== null && h.tempCritical > 0 && `critical at ${h.tempCritical} °C`,
    ].filter(Boolean);
    figures.push(
      <Figure
        key="temp"
        label="Temperature"
        value={`${h.temperature} °C`}
        tone={level === "critical" ? "danger" : level === "warn" ? "warn" : "ok"}
        sub={limits.length > 0 ? limits.join(" · ") : undefined}
      />,
    );
  }
  if (h.powerOnHours !== null) {
    figures.push(
      <Figure
        key="poh"
        label="Powered on"
        value={formatPowerOn(h.powerOnHours)}
        title={`${formatCount(h.powerOnHours)} hours`}
        sub={h.powerCycles !== null ? `${formatCount(h.powerCycles)} power cycles` : undefined}
      />,
    );
  }
  if (h.dataWritten !== null) {
    figures.push(
      <Figure
        key="written"
        label="Data written"
        value={formatBytes(h.dataWritten)}
        sub={r.summary.writeRate !== null ? formatWriteRate(r.summary.writeRate) : undefined}
      />,
    );
  }
  if (h.dataRead !== null) {
    figures.push(<Figure key="read" label="Data read" value={formatBytes(h.dataRead)} />);
  }
  if (h.percentUsed !== null) {
    const p = h.percentUsed;
    const tone: Tone = p >= 100 ? "danger" : p >= 80 ? "warn" : "ok";
    figures.push(
      <Figure
        key="wear"
        label="Wear"
        value={`${p}% used`}
        tone={tone}
        title="How much of the rated endurance (the data its maker rates it to write) is used"
        sub={h.wearSource ? `From ${wearSourceLabel(h.wearSource)}` : undefined}
      >
        <div
          className="my-1 h-1.5 overflow-hidden rounded-full bg-track"
          role="meter"
          aria-label="Rated endurance used"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.min(p, 100)}
        >
          <div
            className={`h-full rounded-full ${tone === "danger" ? "bg-danger" : tone === "warn" ? "bg-warn" : "bg-accent"}`}
            style={{ width: `${Math.min(Math.max(p, 0), 100)}%` }}
          />
        </div>
      </Figure>,
    );
  }
  if (h.availableSpare !== null) {
    const t = h.availableSpareThreshold;
    figures.push(
      <Figure
        key="spare"
        label="Available spare"
        value={`${h.availableSpare}%`}
        tone={t !== null && t > 0 && h.availableSpare < t ? "danger" : "ok"}
        sub={t !== null && t > 0 ? `limit ${t}%` : undefined}
        title="Replacement blocks left; below the limit the drive may switch to read-only"
      />,
    );
  }
  figures.push(
    counterFigure("Media errors", h.mediaErrors, "Data the drive could not read back correctly"),
    counterFigure("Reallocated sectors", h.reallocated, "Sectors replaced with spares (SMART 5)"),
    counterFigure("Pending sectors", h.pending, "Unreadable sectors waiting to be replaced (SMART 197)"),
    counterFigure("Uncorrectable", h.uncorrectable, "Sectors the drive's own scan could not read (SMART 198)"),
    counterFigure(
      "Reported errors",
      h.reportedUncorrectable,
      "Reads the drive could not correct and reported as failed (SMART 187, device statistics)",
    ),
    counterFigure("CRC errors", h.crcErrors, "Data garbled in the cable or connector (SMART 199)", "ok"),
    counterFigure("Unsafe shutdowns", h.unsafeShutdowns, "Power lost without the drive being told first", "ok"),
  );
  const shownFigures = figures.filter(Boolean);

  const offer = h.needsAdmin && !r.elevated && elevate && volumes[0] ? elevate(volumes[0]) : null;

  return (
    <article
      id={anchor}
      aria-label={driveTitle(r)}
      className="scroll-mt-2 space-y-3 rounded-lg border border-line bg-raised px-4 py-3"
    >
      <div className="flex items-start gap-3">
        <HardDrive className="mt-0.5 size-6 shrink-0 text-fg-muted" strokeWidth={1.5} />
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="min-w-0 truncate text-[14px] font-semibold">{driveTitle(r)}</span>
            {h.capacity > 0 && <span className="tabular text-fg-muted">{formatBytes(h.capacity)}</span>}
            <StatusBadge status={status} />
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {kind && <Chip strong>{kind}</Chip>}
            {r.drive.bus && <Chip>{r.drive.bus}</Chip>}
            {proto && proto.toLowerCase() !== r.drive.bus.toLowerCase() && <Chip>{proto}</Chip>}
            {r.drive.removable && <Chip>Removable</Chip>}
            {h.virtual && <Chip>Virtual</Chip>}
            {h.asleep && <Chip title="Left in standby rather than woken up">Asleep</Chip>}
            {h.notWoken && (
              <Chip title="May be in standby: not read, so as not to spin it up (read while in use, or as administrator)">
                Not woken
              </Chip>
            )}
            {h.staleAt > 0 && (
              <Chip
                title={`The drive gave no figures now; these are from ${dayTime.format(new Date(h.staleAt * 1000))}`}
              >
                Last known
              </Chip>
            )}
            {volumes.length > 0 && (
              <span className="text-[12px] text-fg-subtle">{volumes.map((v) => v.replace(/\\$/, "")).join(", ")}</span>
            )}
          </div>
        </div>
        <button
          aria-expanded={expanded}
          aria-controls={detailsId}
          onClick={onToggle}
          className="inline-flex h-7 shrink-0 items-center gap-1 rounded-md px-2 text-[12px] font-medium text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
        >
          {expanded ? "Less" : "Details"}
          <ChevronDown className={`size-3.5 transition-transform ${expanded ? "rotate-180" : ""}`} />
        </button>
      </div>

      {shownFigures.length > 0 && <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">{shownFigures}</div>}

      <SourceLine report={r} />

      {offer && (
        <div className="flex items-start gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-fg">
          <ShieldAlert className="mt-0.5 size-4 shrink-0 text-warn-text" />
          <span className="min-w-0 flex-1">
            <span className="font-medium">More can be read as administrator.</span>{" "}
            <span className="opacity-80">{offer.hint}</span>
          </span>
          <ElevateButton label={offer.label} run={offer.run} onError={onError} />
        </div>
      )}

      <AdviceList advice={r.advice ?? []} onError={onError} />

      {expanded && (
        <div id={detailsId} className="space-y-3 border-t border-line pt-3">
          <HistorySection report={r} now={now} onOpenSettings={onOpenSettings} onError={onError} />
          {!h.virtual && <SelfTest report={r} elevate={elevate} onError={onError} />}
          {attrs.length > 0 && <AttributeTable attrs={attrs} />}
          {(h.notes ?? []).length > 0 && (
            <section aria-label="Notes" className="space-y-1">
              <h3 className="text-[12px] font-semibold text-fg-muted">Notes</h3>
              <ul className="list-disc space-y-0.5 pl-5 text-[12px] text-fg-muted">
                {(h.notes ?? []).map((n) => (
                  <li key={n}>{n}</li>
                ))}
              </ul>
            </section>
          )}
        </div>
      )}
    </article>
  );
}

function ElevateButton({
  label,
  run,
  onError,
}: {
  label: string;
  run: () => Promise<void>;
  onError: (message: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  return (
    <button
      disabled={busy}
      onClick={() => {
        setBusy(true);
        run()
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
      {label}
    </button>
  );
}

/** Who gave the data, the device, firmware and the serial number (hidden until asked for). */
function SourceLine({ report: r }: { report: HealthReport }) {
  const h = r.health;
  const [showSerial, setShowSerial] = useState(false);
  // Asked for only when the user wants to see it: the reports leave it out.
  const [serial, setSerial] = useState<{ id: string; value: string } | null>(null);
  const shownSerial = showSerial && serial?.id === r.id ? serial.value : null;
  const toggleSerial = () => {
    if (showSerial) {
      setShowSerial(false);
      return;
    }
    setShowSerial(true);
    if (serial?.id === r.id) {
      return;
    }
    const id = r.id;
    Health.DriveSerial(id)
      .then((value) => {
        setSerial({ id, value });
      })
      .catch(() => {
        setSerial({ id, value: "unavailable" });
      });
  };
  const usedSmartctl = h.source === "smartctl" || h.source === "native+smartctl";
  const sourceTitle = [
    usedSmartctl && h.smartctl
      ? `smartctl: ${h.smartctl}`
      : !usedSmartctl && h.smartctl
        ? `smartctl found: ${h.smartctl}`
        : "",
    (h.methods ?? []).length > 0 ? `Methods: ${(h.methods ?? []).join(", ")}` : "",
  ]
    .filter(Boolean)
    .join("\n");
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-fg-subtle">
      <span title={sourceTitle || undefined} className={sourceTitle ? "cursor-help" : undefined}>
        {sourceLabel(h.source)}
      </span>
      {(h.device || r.device) && (
        <>
          <span aria-hidden>·</span>
          <span className="font-mono select-text">{h.device || r.device}</span>
        </>
      )}
      {h.firmware && (
        <>
          <span aria-hidden>·</span>
          <span>Firmware {h.firmware}</span>
        </>
      )}
      {h.hasSerial && (
        <>
          <span aria-hidden>·</span>
          <span className="inline-flex items-center gap-1">
            Serial{" "}
            {shownSerial !== null ? (
              <span className="font-mono text-fg-muted select-text">{shownSerial}</span>
            ) : (
              <>
                <span aria-hidden="true">••••••••</span>
                <span className="sr-only">hidden</span>
              </>
            )}
            <button
              onClick={toggleSerial}
              title={showSerial ? "Hide the serial number" : "Show the serial number"}
              aria-label={showSerial ? "Hide the serial number" : "Show the serial number"}
              aria-pressed={showSerial}
              className="flex size-5 items-center justify-center rounded text-fg-subtle focus-ring hover:bg-hover hover:text-fg"
            >
              {showSerial ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
            </button>
          </span>
        </>
      )}
    </div>
  );
}

/** The ATA SMART attribute table, collapsed; failing rows highlighted. */
function AttributeTable({ attrs }: { attrs: SmartAttribute[] }) {
  const failing = attrs.filter((a) => a.failing).length;
  return (
    <details className="text-[12px]">
      <summary className="cursor-default font-semibold text-fg-muted focus-ring hover:text-fg">
        SMART attributes ({formatCount(attrs.length)})
        {failing > 0 && <span className="ml-2 font-medium text-danger-text">{formatCount(failing)} failing</span>}
      </summary>
      <div className="mt-2 max-h-72 overflow-y-auto rounded-md border border-line">
        <table className="w-full">
          <thead className="sticky top-0 bg-sunken text-left text-fg-muted">
            <tr>
              <th className="px-3 py-1 text-right font-medium">ID</th>
              <th className="px-3 py-1 font-medium">Attribute</th>
              <th className="px-3 py-1 text-right font-medium">Value</th>
              <th className="px-3 py-1 text-right font-medium">Worst</th>
              <th className="px-3 py-1 text-right font-medium">Threshold</th>
              <th className="px-3 py-1 text-right font-medium">Raw</th>
            </tr>
          </thead>
          <tbody className="tabular divide-y divide-line select-text">
            {attrs.map((a) => (
              <tr
                key={a.id}
                className={a.failing ? "bg-danger/10 text-danger-text" : undefined}
                title={a.failing ? "At or below its threshold: the drive counts this as failing" : undefined}
              >
                <td className="px-3 py-1 text-right">{a.id}</td>
                <td className="px-3 py-1">
                  {a.name || "Unknown"}
                  {a.failing && <span className="ml-1.5 font-semibold">failing</span>}
                </td>
                <td className="px-3 py-1 text-right">{a.value}</td>
                <td className="px-3 py-1 text-right">{a.worst}</td>
                <td className="px-3 py-1 text-right">{a.thresh}</td>
                <td className="px-3 py-1 text-right">{a.rawString?.length ? a.rawString : formatCount(a.raw)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  );
}

/** The history of a drive: rates, the life estimate and charts, fetched when shown. */
function HistorySection({
  report: r,
  now,
  onOpenSettings,
  onError,
}: {
  report: HealthReport;
  now: number;
  onOpenSettings: () => void;
  onError: (message: string) => void;
}) {
  const [loaded, setLoaded] = useState<HealthSample[] | null>(null);
  const id = r.id;
  const on = r.historyOn;
  const readAt = r.readAt;
  useEffect(() => {
    if (!id) {
      return;
    }
    let live = true;
    Health.HealthHistory(id, HISTORY_DAYS, HISTORY_POINTS)
      .then((s) => {
        if (live) {
          setLoaded(s ?? []);
        }
      })
      .catch((e: unknown) => {
        if (live) {
          setLoaded([]);
          onError(errorText(e));
        }
      });
    return () => {
      live = false;
    };
    // Again after a refresh: a new sample may have been taken.
  }, [id, readAt, onError]);

  // A drive without an ID (no model nor serial) has no history.
  const samples = id ? loaded : [];
  const s = r.summary;
  const life = lifeText(s, r.health.percentUsed, now);
  const facts = [
    s.writeRate !== null && `${formatWriteRate(s.writeRate)} written`,
    s.wearRate !== null && `wear ${formatWearRate(s.wearRate)}`,
    life,
  ].filter((x): x is string => !!x);

  return (
    <section aria-label="History" className="space-y-2">
      <h3 className="text-[12px] font-semibold text-fg-muted">History</h3>
      {facts.length > 0 && <p className="text-[13px]">{facts.join(" · ")}</p>}
      {!on && (
        <div className="flex flex-wrap items-center gap-3 rounded-md border border-dashed border-line-strong px-3 py-2 text-[12px] text-fg-muted">
          <span className="min-w-0 flex-1">
            The health history is off{(samples?.length ?? 0) > 0 ? ": what is shown was recorded before" : ""}. It is
            recorded along with the free space, every 6 hours while Moraina runs, when Disk history is on (Settings ›
            Integration).
          </span>
          <button
            onClick={onOpenSettings}
            className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed"
          >
            Turn it on in Settings
          </button>
        </div>
      )}
      {samples === null ? (
        <div className="py-4 text-center text-[12px] text-fg-muted">Loading…</div>
      ) : samples.length < 2 ? (
        on && (
          <div className="text-[12px] text-fg-muted">
            Recorded every 6 hours while Moraina runs: the charts appear after a few readings.
          </div>
        )
      ) : (
        <HealthCharts samples={samples} report={r} />
      )}
    </section>
  );
}

function HealthCharts({ samples, report: r }: { samples: HealthSample[]; report: HealthReport }) {
  const writes = useMemo(() => writesPerDay(samples), [samples]);
  const wear = useMemo(() => seriesOf(samples, "u"), [samples]);
  const temp = useMemo(() => seriesOf(samples, "c"), [samples]);
  const first = samples[0]?.t ?? 0;
  const t1 = Math.max(samples[samples.length - 1]?.t ?? 0, r.readAt);
  const t0 = Math.min(first, t1 - 86400);
  const h = r.health;
  const tempLines = [
    h.tempWarning !== null && h.tempWarning > 0
      ? { v: h.tempWarning, label: `warning ${h.tempWarning} °C`, tone: "warn" as const }
      : null,
    h.tempCritical !== null && h.tempCritical > 0
      ? { v: h.tempCritical, label: `critical ${h.tempCritical} °C`, tone: "danger" as const }
      : null,
  ].filter((x): x is { v: number; label: string; tone: "warn" | "danger" } => x !== null);

  return (
    <div className="space-y-3">
      {writes.length > 0 && (
        <SmallChart
          title="Data written per day"
          points={writes}
          t0={t0}
          t1={t1}
          axis={(_lo, hi) => niceTicks(0, Math.max(hi * 1.1, 1), 3)}
          formatY={(v) => formatBytes(v)}
          tipValue={(v) => `${formatBytes(v)} per day`}
        />
      )}
      {wear.length > 0 && (
        <SmallChart
          title="Wear (rated endurance used)"
          points={wear}
          t0={t0}
          t1={t1}
          axis={(lo, hi) => niceRange(Math.max(0, lo - 1), hi + 1, 3)}
          formatY={(v) => `${v}%`}
          tipValue={(v) => `${v}% used`}
        />
      )}
      {temp.length > 0 && (
        <SmallChart
          title="Temperature"
          points={temp}
          t0={t0}
          t1={t1}
          axis={(lo, hi) => niceRange(lo - 3, hi + 3, 3)}
          formatY={(v) => `${v} °C`}
          tipValue={(v) => `${v} °C`}
          refLines={tempLines}
        />
      )}
    </div>
  );
}

function SmallChart({
  title,
  points,
  t0,
  t1,
  axis,
  formatY,
  tipValue,
  refLines,
}: {
  title: string;
  points: Point[];
  t0: number;
  t1: number;
  axis: (lo: number, hi: number) => { lo: number; hi: number; ticks: number[] };
  formatY: (v: number) => string;
  tipValue: (v: number) => string;
  refLines?: { v: number; label: string; tone: "warn" | "danger" }[];
}) {
  let min = Infinity;
  let max = -Infinity;
  for (const p of points) {
    min = Math.min(min, p.v);
    max = Math.max(max, p.v);
  }
  const { lo, hi, ticks } = axis(min, max);
  return (
    <div>
      <div className="mb-1 text-[12px] font-medium text-fg-muted">{title}</div>
      <div className="rounded-lg border border-line bg-surface py-1">
        <TimeChart
          points={points}
          t0={t0}
          t1={t1}
          height={CHART_H}
          lo={lo}
          hi={hi}
          ticks={ticks}
          formatY={formatY}
          xLabel={(t) => day.format(new Date(t * 1000))}
          label={title}
          margin={CHART_MARGIN}
          refLines={refLines}
          // Samples are taken every 6 hours: a day without one is a gap.
          minGap={36 * 3600}
          tip={(i) => {
            const p = points[i];
            return (
              p && (
                <>
                  <div className="text-fg-muted">{dayTime.format(new Date(p.t * 1000))}</div>
                  <div className="tabular font-semibold">{tipValue(p.v)}</div>
                </>
              )
            );
          }}
        />
      </div>
    </div>
  );
}
