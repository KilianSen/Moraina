import { CircleCheck, Info, ShieldAlert, TriangleAlert } from "lucide-react";
import type { Advice } from "../lib/api";
import { CommandBlock } from "./Insights";

const adminName = navigator.userAgent.includes("Windows") ? "administrator" : "root";

/** A small rounded label: a drive's kind, bus, TRIM state, "needs administrator". */
export function Chip({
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

const ADVICE_ICONS = {
  ok: <CircleCheck className="size-4 text-emerald-600 dark:text-emerald-400" strokeWidth={1.75} />,
  info: <Info className="size-4 text-accent-text" strokeWidth={1.75} />,
  warn: <TriangleAlert className="size-4 text-warn-text" strokeWidth={1.75} />,
};

/**
 * Recommendations with their level, text and the command to run, if any:
 * the disk map's (what the platform's own tools would do about the volume)
 * and the drive health's.
 */
export function AdviceList({
  advice,
  onError,
  title = "Advice",
}: {
  advice: Advice[];
  onError: (message: string) => void;
  title?: string;
}) {
  if (advice.length === 0) {
    return null;
  }
  return (
    <section aria-label={title} className="space-y-2">
      <h3 className="text-[12px] font-semibold text-fg-muted">{title}</h3>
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
