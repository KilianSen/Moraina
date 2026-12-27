import { useCallback, useEffect, useId, useRef, useState } from "react";
import {
  CircleCheck,
  ClipboardCopy,
  Info,
  LoaderCircle,
  Moon,
  OctagonAlert,
  Play,
  ShieldAlert,
  Square,
  Stethoscope,
} from "lucide-react";
import {
  Health,
  HealthProtocol,
  type HealthReport,
  SelfTestKind,
  SelfTestResult,
  type SelfTestEntry,
  type SelfTestStatus,
} from "../lib/api";
import { formatCount } from "../lib/format";
import { isWindows } from "../lib/platform";
import {
  SELFTEST_POLL_MS,
  durationText,
  formatMinutes,
  kindLabel,
  lastFinished,
  minutesLeft,
  resultLabel,
  summaryLine,
  testAgo,
  verdict,
} from "../lib/selftest";

/** Restarting as administrator, as drive health offers it for a volume (Windows); null where it is not offered. */
type ElevateOffer = (volume: string) => { label: string; hint: string; run: () => Promise<void> } | null;

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

const nowSeconds = () => Math.floor(Date.now() / 1000);

const BUTTON =
  "inline-flex h-7 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed disabled:opacity-60";
const PRIMARY =
  "inline-flex h-7 items-center gap-1.5 rounded-md bg-accent px-2.5 font-medium text-on-accent shadow-sm focus-ring hover:bg-accent-hover disabled:opacity-60";

const VERDICT_STYLE = {
  ok: "border-emerald-600/30 bg-emerald-600/10 text-emerald-800 dark:text-emerald-300",
  danger: "border-danger/40 bg-danger/10 text-danger-text",
  neutral: "border-line-strong bg-sunken text-fg",
} as const;

/**
 * A drive's SMART self-test: start a short or extended test, watch its
 * progress, abort it, and read the drive's log of earlier tests. The test
 * runs in the drive's firmware; Moraina only starts and watches it.
 */
export function SelfTest({
  report,
  elevate,
  onError,
  onStatus,
}: {
  report: HealthReport;
  elevate?: ElevateOffer | null;
  onError?: (message: string) => void;
  /** Told each status read, for the drive's card in the overview. */
  onStatus?: (st: SelfTestStatus) => void;
}) {
  const device = report.device;
  const headingId = useId();
  const [st, setSt] = useState<SelfTestStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<SelfTestKind | null>(null);
  const [error, setError] = useState<string | null>(null);
  // A test asked for on a sleeping drive (or one whose power mode is not
  // known), waiting for the go-ahead to wake it.
  const [confirmWake, setConfirmWake] = useState<SelfTestKind | null>(null);
  const [now, setNow] = useState(nowSeconds);
  const request = useRef(0);
  const statusRef = useRef(onStatus);
  useEffect(() => {
    statusRef.current = onStatus;
  });

  const load = useCallback((): Promise<void> => {
    const id = ++request.current;
    return Health.SelfTestStatus(device)
      .then((s) => {
        if (id === request.current) {
          setSt(s);
          statusRef.current?.(s);
          setNow(nowSeconds());
          setError(null);
        }
      })
      .catch((e: unknown) => {
        if (id === request.current) {
          setError(errorText(e));
        }
      })
      .finally(() => {
        if (id === request.current) {
          setLoading(false);
        }
      });
  }, [device]);

  useEffect(() => {
    const req = request;
    void load();
    return () => {
      // Answers for a drive left meanwhile are dropped.
      req.current++;
    };
  }, [load]);

  // While a test runs, ask for its progress now and then; not while the
  // window is hidden, and not once it is done. The next ask is set after
  // each answer, a failed one too, so one lost read does not end the polling.
  const running = st?.running ?? false;
  useEffect(() => {
    if (!running) {
      return;
    }
    let timer = 0;
    let stopped = false;
    const schedule = () => {
      window.clearTimeout(timer);
      if (!stopped && !document.hidden) {
        timer = window.setTimeout(() => {
          void load().finally(schedule);
        }, SELFTEST_POLL_MS);
      }
    };
    const onVisible = () => {
      window.clearTimeout(timer);
      if (!document.hidden) {
        void load().finally(schedule);
      }
    };
    schedule();
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [running, load]);

  const start = (kind: SelfTestKind, wake: boolean) => {
    if ((st?.asleep || st?.powerUnknown) && !wake && kind !== SelfTestKind.SelfTestAbort) {
      setConfirmWake(kind);
      return;
    }
    setConfirmWake(null);
    setBusy(kind);
    setError(null);
    // A status asked for before this is out of date; so is this answer once
    // a newer read (or another drive) has been asked for.
    const id = ++request.current;
    Health.StartSelfTest(device, kind, wake)
      .then((s) => {
        if (id === request.current) {
          setSt(s);
          statusRef.current?.(s);
          setNow(nowSeconds());
        }
      })
      .catch((e: unknown) => {
        if (id !== request.current) {
          return;
        }
        const msg = errorText(e);
        if (/may be asleep/i.test(msg) && kind !== SelfTestKind.SelfTestAbort) {
          // Its power mode could not be read: it may be asleep, or not.
          setSt((s) => (s ? { ...s, powerUnknown: true } : s));
          setConfirmWake(kind);
          return;
        }
        if (/asleep/i.test(msg) && kind !== SelfTestKind.SelfTestAbort) {
          // It fell asleep since it was last asked.
          setSt((s) => (s ? { ...s, asleep: true } : s));
          setConfirmWake(kind);
          return;
        }
        setError(msg);
        onError?.(msg);
      })
      .finally(() => {
        setBusy(null);
      });
  };

  const summary = summaryLine(st, now);
  const last = lastFinished(st);
  const log = st?.log ?? [];
  const volume = (report.volumes ?? [])[0];
  const offer = st && !st.elevated && isWindows && elevate && volume ? elevate(volume) : null;

  return (
    <section aria-labelledby={headingId} className="space-y-2 rounded-md border border-line bg-surface px-3 py-2.5">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <Stethoscope className="size-4 text-fg-muted" />
        <h3 id={headingId} className="text-[13px] font-semibold">
          Self-test
        </h3>
        {summary && (
          <span className="text-[12px] text-fg-muted" data-testid="selftest-summary">
            {summary}
          </span>
        )}
        <div className="flex-1" />
        {loading && <LoaderCircle className="size-3.5 animate-spin text-fg-subtle" aria-label="Asking the drive" />}
      </div>

      {error && (
        <div role="alert" className="flex items-start gap-1.5 text-[12px] font-medium text-danger-text">
          <OctagonAlert className="mt-0.5 size-3.5 shrink-0" /> {error}
        </div>
      )}

      {st && (
        <SelfTestBody
          st={st}
          last={last}
          busy={busy}
          confirmWake={confirmWake}
          offer={offer}
          onStart={start}
          onCancelWake={() => {
            setConfirmWake(null);
          }}
          onError={(m) => {
            setError(m);
            onError?.(m);
          }}
        />
      )}

      {log.length > 0 && <SelfTestLog log={log} now={now} />}
    </section>
  );
}

function SelfTestBody({
  st,
  last,
  busy,
  confirmWake,
  offer,
  onStart,
  onCancelWake,
  onError,
}: {
  st: SelfTestStatus;
  last: SelfTestEntry | undefined;
  busy: SelfTestKind | null;
  confirmWake: SelfTestKind | null;
  offer: { label: string; hint: string; run: () => Promise<void> } | null;
  onStart: (kind: SelfTestKind, wake: boolean) => void;
  onCancelWake: () => void;
  onError: (message: string) => void;
}) {
  if (st.known && !st.supported) {
    return <Note icon={<Info className="size-3.5" />}>This drive does not do self-tests.</Note>;
  }
  const v = last && !st.running ? verdict(last) : null;
  const shortTime = durationText(st.shortMinutes);
  const longTime = durationText(st.extendedMinutes);

  return (
    <div className="space-y-2">
      {st.running && <Progress st={st} />}

      {v && (
        <div
          role="status"
          className={`flex items-start gap-2 rounded-md border px-3 py-2 text-[12px] ${VERDICT_STYLE[v.tone]}`}
        >
          {v.tone === "ok" ? (
            <CircleCheck className="mt-0.5 size-4 shrink-0" />
          ) : v.tone === "danger" ? (
            <OctagonAlert className="mt-0.5 size-4 shrink-0" />
          ) : (
            <Info className="mt-0.5 size-4 shrink-0" />
          )}
          <span>
            <span className="font-semibold">{v.title}.</span> {v.text}
          </span>
        </div>
      )}

      {st.asleep && !confirmWake && (
        <Note icon={<Moon className="size-3.5" />}>
          The drive is asleep, so it was not asked about its tests. Starting a test wakes it up.
        </Note>
      )}

      {st.powerUnknown && !st.asleep && !confirmWake && (
        <Note icon={<Moon className="size-3.5" />}>
          Its power mode could not be read; starting a test may wake it (a hard disk spins up).
        </Note>
      )}

      {confirmWake && (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px]">
          <Moon className="size-4 shrink-0 text-warn-text" />
          {st.asleep ? (
            <span className="min-w-0 flex-1">
              The drive is asleep. Starting the {kindLabel(confirmWake).toLowerCase()} test wakes it up
              {st.protocol === HealthProtocol.ProtocolATA ? " (a hard disk spins up)" : ""}.
            </span>
          ) : (
            <span className="min-w-0 flex-1">
              Its power mode could not be read; starting the {kindLabel(confirmWake).toLowerCase()} test may wake it (a
              hard disk spins up).
            </span>
          )}
          <button
            className={PRIMARY}
            onClick={() => {
              onStart(confirmWake, true);
            }}
          >
            {st.asleep ? "Wake and start" : "Start anyway"}
          </button>
          <button className={BUTTON} onClick={onCancelWake}>
            Cancel
          </button>
        </div>
      )}

      {st.canStart ? (
        <div className="flex flex-wrap items-center gap-2">
          {st.running ? (
            <button
              className={BUTTON}
              disabled={busy !== null}
              onClick={() => {
                onStart(SelfTestKind.SelfTestAbort, false);
              }}
            >
              {busy === SelfTestKind.SelfTestAbort ? (
                <LoaderCircle className="size-3.5 animate-spin" />
              ) : (
                <Square className="size-3.5" />
              )}
              Abort test
            </button>
          ) : (
            <>
              <StartButton
                label="Short test"
                time={shortTime}
                busy={busy === SelfTestKind.SelfTestShort}
                disabled={busy !== null || confirmWake !== null}
                onClick={() => {
                  onStart(SelfTestKind.SelfTestShort, false);
                }}
              />
              <StartButton
                label="Extended test"
                time={longTime || "can take hours"}
                busy={busy === SelfTestKind.SelfTestExtended}
                disabled={busy !== null || confirmWake !== null}
                onClick={() => {
                  onStart(SelfTestKind.SelfTestExtended, false);
                }}
              />
            </>
          )}
          <span className="min-w-0 flex-1 text-[11px] text-fg-subtle">
            {st.running
              ? "The drive tests itself in the background; it may be slower meanwhile."
              : "The drive tests itself in the background while you keep working. A test only reads; your files are not changed."}
          </span>
        </div>
      ) : (
        <CannotStart st={st} offer={offer} onError={onError} />
      )}
    </div>
  );
}

function StartButton({
  label,
  time,
  busy,
  disabled,
  onClick,
}: {
  label: string;
  time: string;
  busy: boolean;
  disabled: boolean;
  onClick: () => void;
}) {
  return (
    <button className={BUTTON} disabled={disabled} onClick={onClick}>
      {busy ? <LoaderCircle className="size-3.5 animate-spin" /> : <Play className="size-3.5" />}
      {label}
      {time && <span className="font-normal text-fg-muted">· {time}</span>}
    </button>
  );
}

function Progress({ st }: { st: SelfTestStatus }) {
  const left = minutesLeft(st);
  const kind = kindLabel(st.runningKind);
  const pct = st.progress >= 0 ? st.progress : null;
  return (
    <div className="space-y-1">
      <div className="flex flex-wrap items-baseline gap-x-2 text-[12px]">
        <span className="font-semibold">{kind ? `${kind} test running` : "Test running"}</span>
        {pct !== null && <span className="tabular text-fg-muted">{pct}% done</span>}
        {left !== null && <span className="text-fg-muted">· about {formatMinutes(left)} left</span>}
      </div>
      <div
        className="h-1.5 overflow-hidden rounded-full bg-track"
        role="progressbar"
        aria-label="Self-test progress"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct ?? undefined}
      >
        <div
          className={`h-full rounded-full bg-accent ${pct === null ? "w-1/3 animate-pulse" : ""}`}
          style={pct !== null ? { width: `${Math.max(pct, 2)}%` } : undefined}
        />
      </div>
    </div>
  );
}

/** Why no test can be started here, and what would let one. */
function CannotStart({
  st,
  offer,
  onError,
}: {
  st: SelfTestStatus;
  offer: { label: string; hint: string; run: () => Promise<void> } | null;
  onError: (message: string) => void;
}) {
  const [running, setRunning] = useState(false);
  const [copied, setCopied] = useState(false);
  if (!st.elevated) {
    return (
      <div className="flex flex-wrap items-start gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px]">
        <ShieldAlert className="mt-0.5 size-4 shrink-0 text-warn-text" />
        <div className="min-w-0 flex-1 space-y-1">
          <div>
            <span className="font-medium">Starting a self-test needs administrator rights.</span>{" "}
            {offer ? (
              <span className="opacity-80">
                Moraina reopens as administrator with your tabs (Windows asks you to confirm); then start the test here.
              </span>
            ) : st.sudoCommand ? (
              <span className="opacity-80">You can start a short test in a terminal:</span>
            ) : null}
          </div>
          {!offer && st.sudoCommand && (
            <div className="flex items-center gap-1.5">
              <code className="min-w-0 truncate rounded bg-sunken px-1.5 py-0.5 font-mono text-[11px] select-text">
                {st.sudoCommand}
              </code>
              <button
                className="inline-flex h-6 items-center gap-1 rounded-md px-1.5 text-fg-muted focus-ring hover:bg-hover hover:text-fg"
                onClick={() => {
                  void navigator.clipboard.writeText(st.sudoCommand).then(() => {
                    setCopied(true);
                  });
                }}
              >
                <ClipboardCopy className="size-3.5" />
                {copied ? "Copied" : "Copy"}
              </button>
            </div>
          )}
        </div>
        {offer && (
          <button
            className={PRIMARY}
            disabled={running}
            onClick={() => {
              setRunning(true);
              offer
                .run()
                .catch((e: unknown) => {
                  onError(errorText(e));
                })
                .finally(() => {
                  setRunning(false);
                });
            }}
          >
            {running ? <LoaderCircle className="size-3.5 animate-spin" /> : <ShieldAlert className="size-3.5" />}
            {offer.label}
          </button>
        )}
      </div>
    );
  }
  if (st.asleep) {
    return null;
  }
  if (!st.startVia) {
    return (
      <Note icon={<Info className="size-3.5" />}>
        Self-tests on this drive need smartctl (smartmontools), which is not installed.
      </Note>
    );
  }
  return (
    <Note icon={<Info className="size-3.5" />}>
      {(st.notes ?? [])[0] ?? "The drive's self-test status could not be read."}
    </Note>
  );
}

function Note({ icon, children }: { icon: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex items-start gap-1.5 text-[12px] text-fg-muted">
      <span className="mt-0.5 shrink-0">{icon}</span>
      <span>{children}</span>
    </div>
  );
}

const RESULT_TEXT: Record<SelfTestResult, string> = {
  [SelfTestResult.$zero]: "text-fg-muted",
  [SelfTestResult.ResultPassed]: "text-emerald-700 dark:text-emerald-400",
  [SelfTestResult.ResultFailed]: "text-danger-text font-semibold",
  [SelfTestResult.ResultAborted]: "text-fg-muted",
  [SelfTestResult.ResultInterrupted]: "text-fg-muted",
  [SelfTestResult.ResultRunning]: "text-accent",
  [SelfTestResult.ResultUnknown]: "text-fg-muted",
};

/** The drive's log of earlier tests, most recent first. */
function SelfTestLog({ log, now }: { log: SelfTestEntry[]; now: number }) {
  // The log has no IDs: an entry is its kind, result and hour, made unique.
  const seen = new Map<string, number>();
  const keys = log.map((e) => {
    const base = `${e.kind}:${e.result}:${e.powerOnHours ?? ""}`;
    const n = seen.get(base) ?? 0;
    seen.set(base, n + 1);
    return `${base}:${n}`;
  });
  return (
    <details className="group text-[12px]">
      <summary className="cursor-default rounded text-fg-muted focus-ring select-none hover:text-fg">
        Self-test log ({log.length})
      </summary>
      <div className="mt-1.5 overflow-x-auto">
        <table className="w-full text-left">
          <thead className="text-[11px] text-fg-subtle">
            <tr>
              <th className="py-1 pr-3 font-medium">Test</th>
              <th className="py-1 pr-3 font-medium">Result</th>
              <th className="py-1 pr-3 font-medium">When</th>
              <th className="py-1 pr-3 text-right font-medium">At hour</th>
              <th className="py-1 text-right font-medium">First bad sector</th>
            </tr>
          </thead>
          <tbody className="tabular">
            {log.map((e, i) => (
              <tr key={keys[i]} className="border-t border-line" title={e.text}>
                <td className="py-1 pr-3">{kindLabel(e.kind)}</td>
                <td className={`py-1 pr-3 ${RESULT_TEXT[e.result]}`}>
                  {resultLabel(e.result)}
                  {e.result === SelfTestResult.ResultRunning && e.remaining > 0 ? ` (${e.remaining}% left)` : ""}
                </td>
                <td className="py-1 pr-3 text-fg-muted">{testAgo(e.at, now) || "—"}</td>
                <td className="py-1 pr-3 text-right text-fg-muted">
                  {e.powerOnHours !== null ? formatCount(e.powerOnHours) : "—"}
                </td>
                <td className="py-1 text-right">
                  {e.failingLBA !== null ? formatCount(e.failingLBA) : e.segment > 0 ? `segment ${e.segment}` : "—"}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  );
}
