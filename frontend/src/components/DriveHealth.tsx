import { Fragment, useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  ArrowDown,
  ArrowUp,
  ChevronRight,
  CircleCheck,
  CircleHelp,
  Clock,
  Eye,
  EyeOff,
  Gauge,
  HardDrive,
  HeartPulse,
  Info,
  LoaderCircle,
  MemoryStick,
  OctagonAlert,
  RefreshCw,
  ShieldAlert,
  Thermometer,
  TriangleAlert,
  Usb,
  X,
} from "lucide-react";
import {
  DriveKind,
  Health,
  HealthProtocol,
  type HealthReport,
  type HealthSample,
  type SmartAttribute,
  VerdictLevel,
  type VerdictReason,
} from "../lib/api";
import { niceRange, niceTicks } from "../lib/chart";
import { formatBytes, formatCount } from "../lib/format";
import {
  type Point,
  VERDICT_LABEL,
  type VerdictKey,
  formatPowerOn,
  formatReadAgo,
  formatWearRate,
  formatWriteRate,
  lifeText,
  protocolLabel,
  seriesOf,
  sourceLabel,
  tempLevel,
  verdictKey,
  wearSourceLabel,
  writesPerDay,
} from "../lib/health";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import { ATA_ATTRS, BETTER_TEXT, type Better, formatHours, formatRaw, nvmeFields, rawWarns } from "../lib/smartInfo";
import { AdviceList, Chip } from "./Advice";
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

/** The look of each verdict: chip colors, its icon, the edge of its panel. */
const VERDICT_STYLE: Record<VerdictKey, { chip: string; panel: string; text: string; Icon: typeof CircleCheck }> = {
  good: {
    chip: "border-emerald-600/30 bg-emerald-600/10 text-emerald-800 dark:text-emerald-300",
    panel: "border-emerald-600/30 bg-emerald-600/5",
    text: "text-emerald-800 dark:text-emerald-300",
    Icon: CircleCheck,
  },
  watch: {
    chip: "border-warn/40 bg-warn/10 text-warn-text",
    panel: "border-warn/40 bg-warn/5",
    text: "text-warn-text",
    Icon: TriangleAlert,
  },
  replace: {
    chip: "border-danger/40 bg-danger/10 text-danger-text",
    panel: "border-danger/40 bg-danger/5",
    text: "text-danger-text",
    Icon: OctagonAlert,
  },
  unknown: {
    chip: "border-line-strong bg-sunken text-fg-muted",
    panel: "border-line-strong bg-sunken/60",
    text: "text-fg-muted",
    Icon: CircleHelp,
  },
};

function VerdictChip({ verdict, title }: { verdict: VerdictKey; title?: string }) {
  const { chip, Icon } = VERDICT_STYLE[verdict];
  return (
    <span
      title={title}
      className={`inline-flex shrink-0 items-center gap-1 rounded-full border px-2 py-0.5 text-[12px] font-semibold whitespace-nowrap ${chip}`}
    >
      <Icon className="size-3" strokeWidth={2} aria-hidden />
      {VERDICT_LABEL[verdict]}
    </span>
  );
}

/** A drive's name: its model, or its device. */
const driveTitle = (r: HealthReport) => r.health.model || r.drive.model || r.device || "Drive";

/** The drive's volumes, short: "C:, D:" or "/, /home". */
const volumeText = (r: HealthReport) => (r.volumes ?? []).map((v) => v.replace(/\\$/, "")).join(", ");

/** The key of a drive in lists. */
const driveKey = (r: HealthReport) => r.id || r.device;

/** The interface as shown: the bus, else the protocol. */
function interfaceText(r: HealthReport): string {
  return r.drive.bus || protocolLabel(r.health.protocol);
}

/** "SSD", "HDD" or null. */
function kindText(r: HealthReport): string | null {
  return r.drive.kind === DriveKind.KindSSD ? "SSD" : r.drive.kind === DriveKind.KindHDD ? "HDD" : null;
}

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
  const verdict = verdictKey(r.verdict.level);
  const h = r.health;
  const facts = [
    h.temperature !== null && `${h.temperature} °C`,
    h.percentUsed !== null && `${h.percentUsed}% of rated endurance used`,
  ].filter(Boolean);
  const title = `Drive health: ${VERDICT_LABEL[verdict]} (${driveTitle(r)})\n${r.verdict.summary}${
    facts.length ? `\n${facts.join(" · ")}` : ""
  }${onOpen ? "\nClick for the details" : ""}`;
  const className = `inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border px-2 text-[12px] font-medium ${VERDICT_STYLE[verdict].chip}`;
  const body = (
    <>
      <HeartPulse className="size-3.5" strokeWidth={2} />
      Health: {VERDICT_LABEL[verdict]}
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
 * "Drive health": a dialog with every physical drive. At the top, one card
 * per drive with its verdict and key figures (a tab list); below, the
 * selected drive in detail: why the verdict, its figures, what to do, the
 * attribute table with explanations, its history, and its identity.
 * initialId, a drive's ID, opens with that drive selected.
 */
export function HealthSheet({
  initialId,
  elevate,
  onOpenSettings,
  onClose,
}: {
  initialId?: string;
  elevate: ElevateOffer | null;
  /** Opens Settings > Disk history & alerts: the history and the health limits. */
  onOpenSettings: () => void;
  onClose: () => void;
}) {
  const titleId = useId();
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({ onClose });
  const [reports, setReports] = useState<HealthReport[] | null>(null);
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<string | null>(initialId ?? null);
  const [now, setNow] = useState(nowSeconds);

  const load = (fresh: boolean) => {
    setBusy(true);
    setError(null);
    (fresh ? Health.RefreshHealth() : Health.DrivesHealth())
      .then((list) => {
        setReports(list ?? []);
        setNow(nowSeconds());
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

  const list = reports ?? [];
  // The drive shown: the one picked, else the first.
  const current = list.find((r) => driveKey(r) === selected) ?? list[0];
  const readAt = list.length > 0 ? Math.min(...list.map((r) => r.readAt)) : 0;

  return createPortal(
    <div
      ref={modalRef}
      className={`${MODAL_OVERLAY} flex items-center justify-center bg-black/25 p-3 sm:p-6 dark:bg-black/45`}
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
        className="flex h-full w-[min(1120px,100%)] flex-col overflow-hidden rounded-xl border border-line bg-canvas shadow-[0_8px_48px_rgb(0_0_0/0.25)]"
      >
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-line bg-surface px-4">
          <HeartPulse className="size-4 text-fg-muted" aria-hidden />
          <h2 id={titleId} className="text-[15px] font-semibold">
            Drive health
          </h2>
          {readAt > 0 && (
            <span
              className="tabular ml-1 hidden text-[12px] text-fg-subtle sm:inline"
              title={dayTime.format(new Date(readAt * 1000))}
            >
              {formatReadAgo(readAt, now)}
            </span>
          )}
          <div className="flex-1" />
          <button
            onClick={onOpenSettings}
            title="Temperature and wear limits, health notifications (Settings › Disk history & alerts)"
            className="inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 font-medium text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
          >
            Limits…
          </button>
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
        <div className="min-h-0 flex-1 overflow-y-auto">
          {error && (
            <div role="alert" className="flex items-center gap-1.5 px-5 pt-3 text-[12px] font-medium text-danger-text">
              <TriangleAlert className="size-3.5 shrink-0" /> {error}
            </div>
          )}
          {reports === null ? (
            <div className="flex h-48 flex-col items-center justify-center gap-2 text-center text-fg-muted">
              {busy && <LoaderCircle className="size-5 animate-spin text-fg-subtle" />}
              <span>{busy ? "Reading the drives… this can take a few seconds." : "The drives could not be read."}</span>
            </div>
          ) : list.length === 0 || !current ? (
            <div className="flex h-48 items-center justify-center text-center text-fg-muted">
              No local drive whose health can be read was found.
            </div>
          ) : (
            <>
              <DriveOverview idBase={titleId} reports={list} selected={driveKey(current)} onSelect={setSelected} />
              <DriveDetail
                key={driveKey(current)}
                id={`${titleId}-panel`}
                labelledBy={`${titleId}-tab-${driveKey(current)}`}
                report={current}
                now={now}
                elevate={elevate}
                onOpenSettings={onOpenSettings}
                onError={setError}
              />
            </>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}

const VERDICT_ORDER: VerdictKey[] = ["replace", "watch", "good", "unknown"];

/**
 * The summary of all drives: how many of each verdict, and one card per
 * drive. The cards are a tab list (arrow keys, Home and End move between
 * them); the selected drive's details follow below.
 */
function DriveOverview({
  idBase,
  reports,
  selected,
  onSelect,
}: {
  idBase: string;
  reports: HealthReport[];
  selected: string;
  onSelect: (key: string) => void;
}) {
  const refs = useRef(new Map<string, HTMLButtonElement>());
  const counts = new Map<VerdictKey, number>();
  for (const r of reports) {
    const v = verdictKey(r.verdict.level);
    counts.set(v, (counts.get(v) ?? 0) + 1);
  }
  const move = (to: number) => {
    const r = reports[(to + reports.length) % reports.length];
    if (r) {
      onSelect(driveKey(r));
      refs.current.get(driveKey(r))?.focus();
    }
  };
  const onKeyDown = (e: React.KeyboardEvent) => {
    const i = reports.findIndex((r) => driveKey(r) === selected);
    const keys: Record<string, number> = {
      ArrowRight: i + 1,
      ArrowDown: i + 1,
      ArrowLeft: i - 1,
      ArrowUp: i - 1,
      Home: 0,
      End: reports.length - 1,
    };
    const to = keys[e.key];
    if (to !== undefined) {
      e.preventDefault();
      move(to);
    }
  };
  return (
    <section aria-label="All drives" className="space-y-2 border-b border-line bg-surface/60 px-5 pt-3 pb-4">
      <p className="text-[12px] text-fg-muted">
        {reports.length === 1 ? "1 drive" : `${formatCount(reports.length)} drives`}
        {VERDICT_ORDER.filter((v) => counts.has(v)).map((v) => (
          <Fragment key={v}>
            <span aria-hidden> · </span>
            <span className={v === "good" || v === "unknown" ? undefined : `font-medium ${VERDICT_STYLE[v].text}`}>
              {formatCount(counts.get(v) ?? 0)} {VERDICT_LABEL[v].toLowerCase()}
            </span>
          </Fragment>
        ))}
      </p>
      <div
        role="tablist"
        aria-label="Drives"
        onKeyDown={onKeyDown}
        className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,168px),1fr))] gap-2"
      >
        {reports.map((r) => (
          <DriveCard
            key={driveKey(r)}
            ref={(el) => {
              if (el) {
                refs.current.set(driveKey(r), el);
              } else {
                refs.current.delete(driveKey(r));
              }
            }}
            id={`${idBase}-tab-${driveKey(r)}`}
            panel={`${idBase}-panel`}
            report={r}
            selected={driveKey(r) === selected}
            onSelect={() => {
              onSelect(driveKey(r));
            }}
          />
        ))}
      </div>
    </section>
  );
}

/** A small figure on a drive's card: an icon and a value. */
function CardFact({
  icon,
  label,
  children,
  tone,
}: {
  icon: React.ReactNode;
  label: string;
  children: React.ReactNode;
  tone?: Tone;
}) {
  return (
    <span
      className={`inline-flex min-w-0 items-center gap-1 ${tone && tone !== "ok" ? TONE_TEXT[tone] : ""}`}
      title={label}
    >
      <span className="shrink-0 text-fg-subtle" aria-hidden>
        {icon}
      </span>
      <span className="sr-only">{label}: </span>
      <span className="truncate">{children}</span>
    </span>
  );
}

function DriveIcon({ report: r, className }: { report: HealthReport; className: string }) {
  if (r.drive.bus === "USB" || r.drive.removable) {
    return <Usb className={className} strokeWidth={1.5} aria-hidden />;
  }
  if (r.health.protocol === HealthProtocol.ProtocolNVMe || r.drive.kind === DriveKind.KindSSD) {
    return <MemoryStick className={className} strokeWidth={1.5} aria-hidden />;
  }
  return <HardDrive className={className} strokeWidth={1.5} aria-hidden />;
}

/** One drive in the overview: where it is, what it is, its verdict and key figures. */
function DriveCard({
  ref,
  id,
  panel,
  report: r,
  selected,
  onSelect,
}: {
  ref: React.Ref<HTMLButtonElement>;
  id: string;
  panel: string;
  report: HealthReport;
  selected: boolean;
  onSelect: () => void;
}) {
  const h = r.health;
  const verdict = verdictKey(r.verdict.level);
  const vols = volumeText(r);
  const kind = kindText(r);
  const iface = interfaceText(r);
  const hdd = r.drive.kind === DriveKind.KindHDD;
  const temp = h.temperature;
  const tLevel = temp !== null ? tempLevel(temp, h.tempWarning, h.tempCritical, hdd) : "ok";
  const stale = h.staleAt > 0;
  const facts = [h.capacity > 0 ? formatBytes(h.capacity) : null, iface || null, kind].filter((x): x is string => !!x);
  return (
    <button
      ref={ref}
      id={id}
      role="tab"
      aria-selected={selected}
      aria-controls={panel}
      tabIndex={selected ? 0 : -1}
      onClick={onSelect}
      className={`flex max-w-80 min-w-0 flex-col gap-1 rounded-lg border px-3 py-2.5 text-left outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
        selected
          ? "border-accent bg-select-focus shadow-[inset_0_0_0_1px_var(--color-accent)]"
          : "border-line bg-raised hover:border-line-strong hover:bg-hover"
      }`}
    >
      <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <DriveIcon report={r} className="size-4 shrink-0 text-fg-muted" />
        <span className="min-w-8 flex-1 truncate font-semibold">{vols || h.device || r.device}</span>
        <VerdictChip verdict={verdict} />
      </span>
      <span className="truncate text-[12px] text-fg" title={driveTitle(r)}>
        {driveTitle(r)}
      </span>
      <span className="truncate text-[11px] text-fg-muted">{facts.join(" · ") || "Unknown interface"}</span>
      <span className="tabular flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 text-[12px]">
        {temp !== null && (
          <CardFact
            icon={<Thermometer className="size-3.5" />}
            label="Temperature"
            tone={tLevel === "critical" ? "danger" : tLevel === "warn" ? "warn" : "ok"}
          >
            {temp} °C
          </CardFact>
        )}
        {h.percentUsed !== null && (
          <CardFact
            icon={<Gauge className="size-3.5" />}
            label="Rated endurance used"
            tone={h.percentUsed >= 100 ? "danger" : h.percentUsed >= 80 ? "warn" : "ok"}
          >
            {h.percentUsed}% used
          </CardFact>
        )}
        {h.powerOnHours !== null && (
          <CardFact icon={<Clock className="size-3.5" />} label="Powered on">
            {formatPowerOn(h.powerOnHours)}
          </CardFact>
        )}
        {h.notWoken && !stale && <span className="text-fg-muted">Not woken</span>}
        {h.asleep && !stale && <span className="text-fg-muted">Asleep</span>}
        {stale && (
          <span className="text-fg-muted" title={`Figures from ${dayTime.format(new Date(h.staleAt * 1000))}`}>
            {h.notWoken ? "Not woken · last known" : "Last known"}
          </span>
        )}
      </span>
    </button>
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
      <div className="truncate text-[11px] font-medium text-fg-muted">{label}</div>
      <div className={`tabular truncate text-[15px] font-semibold ${TONE_TEXT[tone]}`}>{value}</div>
      {children}
      {sub && <div className="text-[11px] leading-snug text-fg-muted">{sub}</div>}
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

/** The key figures of a drive, those it told. */
function keyFigures(r: HealthReport): React.ReactNode[] {
  const h = r.health;
  const hdd = r.drive.kind === DriveKind.KindHDD;
  const figures: React.ReactNode[] = [];
  if (h.temperature !== null) {
    const level = tempLevel(h.temperature, h.tempWarning, h.tempCritical, hdd);
    const limits = [
      h.tempWarning !== null && h.tempWarning > 0 && `warning ${h.tempWarning}`,
      h.tempCritical !== null && h.tempCritical > 0 && `critical ${h.tempCritical}`,
    ].filter(Boolean);
    figures.push(
      <Figure
        key="temp"
        label="Temperature"
        value={`${h.temperature} °C`}
        tone={level === "critical" ? "danger" : level === "warn" ? "warn" : "ok"}
        sub={limits.length > 0 ? `${limits.join(" · ")} °C` : undefined}
      />,
    );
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
  if (h.powerOnHours !== null) {
    figures.push(
      <Figure
        key="poh"
        label="Powered on"
        value={formatPowerOn(h.powerOnHours)}
        title={formatHours(h.powerOnHours)}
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
  return figures.filter(Boolean);
}

const REASON_ICON: Record<string, React.ReactNode> = {
  replace: <OctagonAlert className="size-4 text-danger-text" strokeWidth={1.75} aria-hidden />,
  watch: <TriangleAlert className="size-4 text-warn-text" strokeWidth={1.75} aria-hidden />,
  info: <Info className="size-4 text-fg-subtle" strokeWidth={1.75} aria-hidden />,
};

const REASON_LABEL: Record<string, string> = { replace: "Serious", watch: "Worth watching", info: "Note" };

/** The verdict in large, what to do, and each reason. */
function VerdictPanel({ report: r }: { report: HealthReport }) {
  const v = r.verdict;
  const key = verdictKey(v.level);
  const { panel, text, Icon } = VERDICT_STYLE[key];
  const reasons: VerdictReason[] = v.reasons ?? [];
  return (
    <section aria-label="Verdict" className={`rounded-lg border px-4 py-3 ${panel}`}>
      <div className="flex items-start gap-3">
        <Icon className={`mt-0.5 size-6 shrink-0 ${text}`} strokeWidth={1.75} aria-hidden />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-baseline gap-x-2">
            <span className={`text-[16px] font-semibold ${text}`}>{VERDICT_LABEL[key]}</span>
            <span className="text-[13px] text-fg">{v.summary}</span>
          </div>
          {reasons.length > 0 && (
            <ul className="mt-2 space-y-1.5">
              {reasons.map((x) => (
                <li key={x.text} className="flex gap-2 text-[13px] leading-snug">
                  <span className="mt-px shrink-0" title={REASON_LABEL[x.level]}>
                    {REASON_ICON[x.level] ?? REASON_ICON.info}
                  </span>
                  <span className="sr-only">{REASON_LABEL[x.level] ?? "Note"}: </span>
                  <span className={x.level === VerdictLevel.ReasonInfo ? "text-fg-muted" : "text-fg"}>{x.text}</span>
                </li>
              ))}
            </ul>
          )}
          {v.staleAt > 0 && (
            <p className="mt-2 text-[12px] text-fg-muted">
              Last known figures, from {dayTime.format(new Date(v.staleAt * 1000))}.
            </p>
          )}
        </div>
      </div>
    </section>
  );
}

/** A heading of a part of the details. */
function SectionTitle({ children }: { children: React.ReactNode }) {
  return <h4 className="text-[12px] font-semibold text-fg-muted">{children}</h4>;
}

/**
 * The selected drive in detail: the tab panel of the overview. Each other
 * feature drops in at its slot below with one line.
 */
function DriveDetail({
  id,
  labelledBy,
  report: r,
  now,
  elevate,
  onOpenSettings,
  onError,
}: {
  id: string;
  labelledBy: string;
  report: HealthReport;
  now: number;
  elevate: ElevateOffer | null;
  onOpenSettings: () => void;
  onError: (message: string) => void;
}) {
  const h = r.health;
  const volumes = r.volumes ?? [];
  const attrs = h.attributes ?? [];
  const nvme = nvmeFields(h);
  const figures = keyFigures(r);
  const kind = kindText(r);
  const iface = interfaceText(r);
  const offer = h.needsAdmin && !r.elevated && elevate && volumes[0] ? elevate(volumes[0]) : null;
  // What the verdict's reasons do not already say: steps with a command to run.
  const tips = (r.advice ?? []).filter((a) => !!a.command || a.admin);

  return (
    <div id={id} role="tabpanel" aria-labelledby={labelledBy} className="space-y-4 px-5 py-4">
      <div className="flex min-w-0 items-start gap-3">
        <DriveIcon report={r} className="mt-0.5 size-6 shrink-0 text-fg-muted" />
        <div className="min-w-0 flex-1 space-y-1">
          <h3 className="truncate text-[15px] font-semibold">{driveTitle(r)}</h3>
          <div className="flex flex-wrap items-center gap-1.5 text-[12px] text-fg-muted">
            {volumes.length > 0 && <span className="font-medium text-fg">{volumeText(r)}</span>}
            {h.capacity > 0 && <span className="tabular">{formatBytes(h.capacity)}</span>}
            {kind && <Chip strong>{kind}</Chip>}
            {iface && <Chip>{iface}</Chip>}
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
          </div>
        </div>
      </div>

      <VerdictPanel report={r} />

      {offer && (
        <div className="flex flex-wrap items-start gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-fg">
          <ShieldAlert className="mt-0.5 size-4 shrink-0 text-warn-text" aria-hidden />
          <span className="min-w-0 flex-1">
            <span className="font-medium">More can be read as administrator.</span>{" "}
            <span className="text-fg-muted">{offer.hint}</span>
          </span>
          <ElevateButton label={offer.label} run={offer.run} onError={onError} />
        </div>
      )}

      {figures.length > 0 && (
        <section aria-label="Key figures" className="space-y-2">
          <SectionTitle>Key figures</SectionTitle>
          <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,150px),1fr))] gap-2">{figures}</div>
        </section>
      )}

      <AdviceList advice={tips} onError={onError} title="What you can do" />

      {nvme.length > 0 && <NVMeTable drive={r} />}
      {attrs.length > 0 && <AttributeTable attrs={attrs} health={h} />}

      {/* slot: trends */}
      <HistorySection report={r} now={now} onOpenSettings={onOpenSettings} onError={onError} />

      {/* slot: selftest */}

      <section aria-label="About this drive" className="space-y-1.5 border-t border-line pt-3">
        <SectionTitle>About this drive</SectionTitle>
        <SourceLine report={r} />
        {(h.notes ?? []).length > 0 && (
          <ul className="list-disc space-y-0.5 pl-5 text-[12px] text-fg-muted">
            {(h.notes ?? []).map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        )}
        <p className="text-[11px] text-fg-muted">
          Moraina only reads what the drives say about themselves; it never writes to them.
        </p>
      </section>
    </div>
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

/** "Lower is better" with an arrow. */
function BetterHint({ better }: { better: Better }) {
  return (
    <span className="inline-flex items-center gap-1 text-fg-muted">
      {better === "lower" ? (
        <ArrowDown className="size-3" aria-hidden />
      ) : better === "higher" ? (
        <ArrowUp className="size-3" aria-hidden />
      ) : null}
      {BETTER_TEXT[better]}
    </span>
  );
}

/** A row of an explained table: its cells, and the explanation shown when it is opened. */
interface ExplainedRow {
  key: string;
  cells: React.ReactNode[];
  explanation: React.ReactNode;
  tone?: Tone;
  /** Says why the row is highlighted. */
  toneHint?: string;
}

/**
 * A table whose rows open to explain themselves: the first cell holds the
 * button that opens the row (aria-expanded), the explanation spans the row
 * below.
 */
function ExplainedTable({
  label,
  title,
  intro,
  columns,
  rows,
}: {
  label: string;
  /** The heading, shown beside the button that opens every row. */
  title: React.ReactNode;
  /** A line under the heading. */
  intro?: string;
  /** The column headers, and whether each is aligned right. */
  columns: { title: string; right?: boolean; className?: string }[];
  rows: ExplainedRow[];
}) {
  const [open, setOpen] = useState<Set<string>>(() => new Set());
  const allOpen = rows.length > 0 && rows.every((r) => open.has(r.key));
  const toggle = (key: string) => {
    setOpen((o) => {
      const next = new Set(o);
      if (!next.delete(key)) {
        next.add(key);
      }
      return next;
    });
  };
  return (
    <div className="space-y-1.5">
      <div className="flex items-end justify-between gap-3">
        {title}
        <button
          onClick={() => {
            setOpen(allOpen ? new Set() : new Set(rows.map((r) => r.key)));
          }}
          className="shrink-0 rounded px-1.5 text-[12px] font-medium text-accent-text focus-ring hover:underline"
        >
          {allOpen ? "Hide all explanations" : "Explain all"}
        </button>
      </div>
      {intro && <p className="text-[12px] text-fg-muted">{intro}</p>}
      <div className="overflow-x-auto rounded-md border border-line bg-surface">
        <table className="w-full min-w-[520px] text-[12px]" aria-label={label}>
          <thead className="bg-sunken text-left text-fg-muted">
            <tr>
              {columns.map((c) => (
                <th
                  key={c.title}
                  scope="col"
                  className={`px-3 py-1.5 font-medium whitespace-nowrap ${c.right ? "w-px text-right" : ""} ${c.className ?? ""}`}
                >
                  {c.title}
                </th>
              ))}
            </tr>
          </thead>
          <tbody className="tabular select-text">
            {rows.map((r) => {
              const isOpen = open.has(r.key);
              const tone =
                r.tone === "danger"
                  ? "bg-danger/10 text-danger-text"
                  : r.tone === "warn"
                    ? "text-warn-text"
                    : undefined;
              return (
                <Fragment key={r.key}>
                  <tr className={`border-t border-line ${tone ?? ""}`} title={r.toneHint}>
                    {columns.map((col, i) => (
                      <td
                        key={col.title}
                        className={`px-3 py-1 align-top ${col.right ? "text-right whitespace-nowrap" : ""} ${col.className ?? ""}`}
                      >
                        {i === 0 ? (
                          <button
                            aria-expanded={isOpen}
                            onClick={() => {
                              toggle(r.key);
                            }}
                            className="-mx-1 inline-flex items-center gap-1 rounded px-1 text-left focus-ring hover:underline"
                          >
                            <ChevronRight
                              className={`size-3 shrink-0 text-fg-subtle transition-transform ${isOpen ? "rotate-90" : ""}`}
                              aria-hidden
                            />
                            {r.cells[i]}
                          </button>
                        ) : (
                          r.cells[i]
                        )}
                      </td>
                    ))}
                  </tr>
                  {isOpen && (
                    <tr className="bg-sunken/50">
                      <td colSpan={columns.length} className="px-3 pt-1 pb-2 pl-8 text-[12px] leading-relaxed text-fg">
                        {r.explanation}
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}

/** The ATA SMART attribute table, each row explained; failing rows and bad counts highlighted. */
function AttributeTable({ attrs, health: h }: { attrs: SmartAttribute[]; health: HealthReport["health"] }) {
  const failing = attrs.filter((a) => a.failing).length;
  const rows: ExplainedRow[] = attrs.map((a) => {
    const info = ATA_ATTRS[a.id];
    const warns = rawWarns(a);
    return {
      key: String(a.id),
      tone: a.failing ? "danger" : warns ? "warn" : undefined,
      toneHint: a.failing
        ? "At or below its threshold: the drive counts this as failing"
        : warns
          ? "A count that should be 0"
          : undefined,
      cells: [
        <span key="n" className="inline-flex flex-col">
          <span className="font-medium">
            {info?.name ?? (a.name ? a.name.replace(/_/g, " ") : "Unknown attribute")}
            {a.failing && <span className="ml-1.5 font-semibold">failing</span>}
          </span>
          {a.name && <span className="text-[11px] text-fg-muted">{a.name}</span>}
        </span>,
        a.id,
        a.value,
        a.worst,
        a.thresh,
        formatRaw(a, h),
      ],
      explanation: (
        <span className="block space-y-1">
          <span className="block">
            {info?.what ?? "A vendor-specific attribute: its maker does not say what it means."}
          </span>
          <span className="flex flex-wrap gap-x-3 gap-y-0.5 text-fg-muted">
            {info && <BetterHint better={info.better} />}
            <span>
              {`Normalized ${a.value} (worst ${a.worst}), ${a.thresh > 0 ? `failing at or below ${a.thresh}` : "no failure threshold"}: the drive’s own scale, where lower is worse.`}
            </span>
          </span>
          {info?.caveat && <span className="block text-fg-muted">{info.caveat}</span>}
        </span>
      ),
    };
  });
  return (
    <section aria-label="SMART attributes">
      <ExplainedTable
        intro="The normalized value is the drive’s own score (usually 100 or 200 when new, failing at or below the threshold); the raw value is the actual count, hours or degrees. Open a row to see what it means."
        label="SMART attributes"
        title={
          <SectionTitle>
            SMART attributes ({formatCount(attrs.length)})
            {failing > 0 && <span className="ml-2 font-medium text-danger-text">{formatCount(failing)} failing</span>}
          </SectionTitle>
        }
        columns={[
          { title: "Attribute" },
          { title: "ID", right: true },
          { title: "Value", right: true },
          { title: "Worst", right: true },
          { title: "Threshold", right: true },
          { title: "Raw", right: true },
        ]}
        rows={rows}
      />
    </section>
  );
}

/** The NVMe health log, each field explained. */
function NVMeTable({ drive: r }: { drive: HealthReport }) {
  const rows: ExplainedRow[] = nvmeFields(r.health).map((f) => ({
    key: f.key,
    tone: f.bad ? "danger" : undefined,
    cells: [
      <span key="n" className="font-medium">
        {f.name}
      </span>,
      f.value,
    ],
    explanation: (
      <span className="block space-y-1">
        <span className="block">{f.what}</span>
        <BetterHint better={f.better} />
      </span>
    ),
  }));
  return (
    <section aria-label="NVMe health log">
      <ExplainedTable
        label="NVMe health log"
        title={<SectionTitle>NVMe health log</SectionTitle>}
        columns={[{ title: "Field" }, { title: "Value", right: true }]}
        rows={rows}
      />
    </section>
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
      <h4 className="text-[12px] font-semibold text-fg-muted">History</h4>
      {facts.length > 0 && <p className="text-[13px]">{facts.join(" · ")}</p>}
      {!on && (
        <div className="flex flex-wrap items-center gap-3 rounded-md border border-dashed border-line-strong px-3 py-2 text-[12px] text-fg-muted">
          <span className="min-w-0 flex-1">
            The health history is off{(samples?.length ?? 0) > 0 ? ": what is shown was recorded before" : ""}. It is
            recorded along with the free space, every 6 hours while Moraina runs, when Disk history is on (Settings ›
            Disk history & alerts).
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
