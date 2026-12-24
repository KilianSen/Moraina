import { useEffect, useRef, useState } from "react";
import { motion } from "motion/react";
import { ChevronDown, FileClock, FileDown, FolderOpen, GitCompareArrows, Globe, PanelTop, Save, X } from "lucide-react";
import { POPOVER_TRANSITION } from "../lib/motion";
import { Disk, type RecentScan } from "../lib/api";
import { formatBytes } from "../lib/format";
import { formatTaken } from "../lib/snapshots";
import { Button } from "./Chrome";
import { displayName } from "../lib/display";
import { savedHint } from "../lib/savedScans";

/** Another open tab the scan can be compared with. */
export interface OpenTabBaseline {
  generation: number;
  label: string;
  /** When its scan was made (unix ms). */
  takenAt: number;
  bytes: number;
}

interface Props {
  /** Icon only (a narrow window). */
  compact?: boolean;
  /** The generation of the scan shown, 0 for none. */
  generation: number;
  /** The scan shown, if any: it can be saved and compared once it finished. */
  hasScan: boolean;
  finished: boolean;
  comparing: boolean;
  onOpenFile: () => void;
  /** Saved scans to open (in a new tab, or the one that already shows it). */
  recentScans?: RecentScan[];
  onOpenRecent?: (path: string) => void;
  onSave: () => void;
  /** Compares with a saved scan; "" for the previous scan of the folder. */
  onCompare: (path: string) => void;
  onCompareFile: () => void;
  /** Finished scans of the same folder in other tabs. */
  openTabs?: OpenTabBaseline[];
  /** Compares with the scan of another tab. */
  onCompareTab?: (generation: number) => void;
  onStopCompare: () => void;
  /** Exports the focused folder as a report (HTML, Excel, CSV or text). */
  onExport?: () => void;
  /** The name of the folder onExport exports. */
  exportName?: string;
}

/** How many earlier scans the menu offers to compare with. */
const BASELINES = 6;

/** The toolbar's menu for saved scans: open, save, compare. */
export function ScanMenu(p: Props) {
  const [open, setOpen] = useState(false);
  const [baselines, setBaselines] = useState<RecentScan[] | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  // Counts Baselines calls: only the newest answer, for the menu still open, is shown.
  const asked = useRef(0);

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
    listRef.current?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
    return () => {
      window.removeEventListener("mousedown", close);
    };
  }, [open]);

  const toggle = () => {
    const my = ++asked.current; // closing outdates an answer still on its way too
    if (!open && p.hasScan) {
      setBaselines(null);
      Disk.Baselines(p.generation)
        .then((b) => {
          if (my === asked.current) {
            setBaselines(b ?? []);
          }
        })
        .catch(() => {
          if (my === asked.current) {
            setBaselines([]);
          }
        });
    }
    setOpen(!open);
  };

  const run = (fn: () => void) => () => {
    setOpen(false);
    fn();
  };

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
    const items = [...(listRef.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [])];
    const i = items.findIndex((b) => b === document.activeElement);
    const next =
      e.key === "ArrowDown"
        ? items[(i + 1) % items.length]
        : e.key === "ArrowUp"
          ? items[(i - 1 + items.length) % items.length]
          : undefined;
    if (next) {
      e.preventDefault();
      next.focus();
    }
  };

  const canCompare = p.hasScan && p.finished;
  const compareHint = !p.hasScan
    ? "Scan a folder or open a saved scan first"
    : !p.finished
      ? "Wait for the scan to finish"
      : undefined;
  const previous = baselines?.[0];

  return (
    <div ref={ref} className="relative" onKeyDown={onKeyDown}>
      <Button
        expanded={open}
        onClick={toggle}
        compact={p.compact}
        icon={<FileClock className="size-4" />}
        label="Scans"
        after={<ChevronDown className="size-3.5 opacity-60" />}
        title="Open, save and compare scans"
      />
      {open && (
        <motion.div
          ref={listRef}
          role="menu"
          initial={{ opacity: 0, y: -4, scale: 0.98 }}
          animate={{ opacity: 1, y: 0, scale: 1 }}
          transition={POPOVER_TRANSITION}
          className="no-drag absolute top-8 right-0 z-20 max-h-[min(30rem,calc(100vh-4rem))] w-96 origin-top-right overflow-y-auto rounded-xl border border-line/80 bg-raised/88 p-1 shadow-xl backdrop-blur-xl"
        >
          <Item icon={FolderOpen} label="Open saved scan…" onClick={run(p.onOpenFile)} />
          {p.recentScans && p.recentScans.length > 0 && p.onOpenRecent && (
            <>
              <div className="px-2.5 pt-1.5 pb-0.5 text-[11px] font-semibold text-fg-muted">Recent saved scans</div>
              {p.recentScans.map((s) => (
                <Item
                  key={s.path}
                  icon={s.remote ? Globe : FileClock}
                  label={displayName(s.rootPath)}
                  detail={formatTaken(s.takenAt)}
                  hint={savedHint(s)}
                  inset
                  onClick={run(() => {
                    p.onOpenRecent?.(s.path);
                  })}
                />
              ))}
              <div role="separator" className="my-1 h-px bg-line" />
            </>
          )}
          <Item
            icon={Save}
            label="Save scan…"
            disabled={!canCompare}
            hint={compareHint ?? "Save this scan to open it later or compare with it"}
            onClick={run(p.onSave)}
          />
          {p.onExport && (
            <Item
              icon={FileDown}
              label="Export report…"
              detail={p.exportName}
              disabled={!canCompare}
              hint={compareHint ?? "HTML, Excel, CSV or text, of the folder shown"}
              onClick={run(p.onExport)}
            />
          )}
          <div role="separator" className="my-1 h-px bg-line" />
          {p.comparing && <Item icon={X} label="Stop comparing" onClick={run(p.onStopCompare)} />}
          <Item
            icon={GitCompareArrows}
            label="Compare with previous scan"
            detail={
              previous
                ? formatTaken(previous.takenAt)
                : baselines && canCompare
                  ? "No earlier scan of this folder"
                  : undefined
            }
            disabled={!canCompare || !previous}
            hint={compareHint ?? (previous ? previous.path : "No earlier scan of this folder was saved")}
            onClick={run(() => {
              p.onCompare(previous?.path ?? "");
            })}
          />
          {canCompare && baselines && baselines.length > 1 && (
            <>
              <div className="px-2.5 pt-1.5 pb-0.5 text-[11px] font-semibold text-fg-muted">Compare with</div>
              {baselines.slice(1, BASELINES + 1).map((b) => (
                <Item
                  key={b.path}
                  icon={b.remote ? Globe : FileClock}
                  label={formatTaken(b.takenAt)}
                  detail={`${formatBytes(b.bytes)}${b.remote && b.host ? ` · on ${b.host}` : ""}`}
                  hint={b.path}
                  inset
                  onClick={run(() => {
                    p.onCompare(b.path);
                  })}
                />
              ))}
            </>
          )}
          {canCompare && p.openTabs && p.openTabs.length > 0 && p.onCompareTab && (
            <>
              <div className="px-2.5 pt-1.5 pb-0.5 text-[11px] font-semibold text-fg-muted">Compare with a tab</div>
              {p.openTabs.map((t) => (
                <Item
                  key={t.generation}
                  icon={PanelTop}
                  label={displayName(t.label)}
                  detail={`${formatTaken(t.takenAt)} · ${formatBytes(t.bytes)}`}
                  hint="Compare with the scan open in this tab"
                  inset
                  onClick={run(() => {
                    p.onCompareTab?.(t.generation);
                  })}
                />
              ))}
            </>
          )}
          <Item
            icon={GitCompareArrows}
            label="Compare with a saved scan…"
            disabled={!canCompare}
            hint={compareHint}
            onClick={run(p.onCompareFile)}
          />
        </motion.div>
      )}
    </div>
  );
}

function Item({
  icon: Icon,
  label,
  detail,
  hint,
  disabled,
  inset,
  onClick,
}: {
  icon: typeof Save;
  label: string;
  detail?: string;
  hint?: string;
  disabled?: boolean;
  inset?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      role="menuitem"
      title={hint}
      disabled={disabled}
      onClick={onClick}
      className={`flex w-full items-center gap-2 rounded-md py-1.5 pr-2.5 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)] disabled:opacity-45 disabled:hover:bg-transparent ${
        inset ? "pl-5" : "pl-2.5"
      }`}
    >
      <Icon className="size-4 shrink-0 text-fg-muted" strokeWidth={1.75} />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {detail && <span className="tabular shrink-0 text-[11px] text-fg-subtle">{detail}</span>}
    </button>
  );
}
