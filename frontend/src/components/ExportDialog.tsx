import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import {
  Check,
  ClipboardCopy,
  FileCode2,
  FileSpreadsheet,
  LoaderCircle,
  type LucideIcon,
  Sheet,
  X,
} from "lucide-react";
import { Disk, type Mode } from "../lib/api";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { onRadioGroupKey } from "../lib/radiogroup";

export type ExportFormat = "html" | "xlsx" | "csv" | "text";

const FORMATS: { id: ExportFormat; label: string; hint: string; icon: LucideIcon }[] = [
  {
    id: "html",
    label: "HTML report",
    hint: "One page with a treemap, the folders, largest files, file types and cleanup findings. Opens in any browser, works offline.",
    icon: FileCode2,
  },
  {
    id: "xlsx",
    label: "Excel workbook",
    hint: "Sheets for the folders, largest files, file types and cleanup findings, with real numbers and dates.",
    icon: FileSpreadsheet,
  },
  {
    id: "csv",
    label: "CSV",
    hint: "One row per folder and file, readable by Excel (UTF-8 with a byte order mark) and scripts.",
    icon: Sheet,
  },
  {
    id: "text",
    label: "Copy as text",
    hint: "The folders as an indented list with sizes, on the clipboard to paste into a chat or ticket.",
    icon: ClipboardCopy,
  },
];

const DEPTHS: { value: number; label: string }[] = [
  { value: 1, label: "1 level" },
  { value: 2, label: "2 levels" },
  { value: 3, label: "3 levels" },
  { value: 5, label: "5 levels" },
  { value: -1, label: "All levels" },
];
const FILES = [0, 25, 100, 1000];
const TOPS: { value: number; label: string }[] = [
  { value: 20, label: "20 largest" },
  { value: 100, label: "100 largest" },
  { value: 0, label: "All" },
];

interface Saved {
  format: ExportFormat;
  depth: number;
  files: number;
  top: number;
}
const KEY = "diskvis.export";

function load(initial?: ExportFormat): Saved {
  const fallback: Saved = { format: "html", depth: 3, files: 100, top: 100 };
  try {
    const raw = localStorage.getItem(KEY);
    const v = raw ? { ...fallback, ...(JSON.parse(raw) as Partial<Saved>) } : fallback;
    return initial ? { ...v, format: initial } : v;
  } catch {
    return initial ? { ...fallback, format: initial } : fallback;
  }
}

interface Props {
  generation: number;
  /** The folder to export. */
  id: number;
  /** Its name, for the title. */
  name: string;
  mode: Mode;
  /** The format chosen first ("text" for "Copy tree as text"). */
  initialFormat?: ExportFormat;
  onClose: () => void;
}

/** Exports a folder as a report, or copies it as text. Background inert while open. */
export function ExportDialog({ generation, id, name, mode, initialFormat, onClose }: Props) {
  const [v, setV] = useState<Saved>(() => load(initialFormat));
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const primaryRef = useRef<HTMLButtonElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({ onClose, canClose: !busy, initialFocus: primaryRef });

  // The button pressed was disabled while busy, which drops focus: once it is
  // done, focus goes to Done (the next step), or back to the button to retry.
  useEffect(() => {
    if (busy) {
      return;
    }
    if (done) {
      closeRef.current?.focus();
    } else if (error) {
      primaryRef.current?.focus();
    }
  }, [busy, done, error]);

  const set = (patch: Partial<Saved>) => {
    const next = { ...v, ...patch };
    setV(next);
    setDone(null);
    setError(null);
    try {
      localStorage.setItem(KEY, JSON.stringify(next));
    } catch {
      // not saved: the choice still applies now
    }
  };

  const run = () => {
    setBusy(true);
    setError(null);
    setDone(null);
    const p =
      v.format === "text"
        ? Disk.CopyTreeText(generation, id, v.depth, mode).then((text) => {
            const lines = text.split("\n").filter(Boolean).length;
            setDone(`Copied ${lines} ${lines === 1 ? "line" : "lines"} to the clipboard.`);
          })
        : Disk.ExportReport(generation, id, {
            format: v.format,
            depth: v.depth,
            top: v.top,
            files: v.files,
            mode,
          }).then((path) => {
            if (path) {
              setDone(`Saved to ${path}`);
            }
          });
    p.catch((e: unknown) => {
      setError(e instanceof Error ? e.message : String(e));
    }).finally(() => {
      setBusy(false);
    });
  };

  const fmt = FORMATS.find((f) => f.id === v.format) ?? FORMATS[0];
  const select =
    "h-7 rounded-md border border-line-strong bg-surface px-2 text-[12px] text-fg focus-ring disabled:opacity-45";

  return createPortal(
    <div
      ref={modalRef}
      className={`${MODAL_OVERLAY} flex items-center justify-center bg-black/30 p-6 dark:bg-black/50`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) {
          onClose();
        }
      }}
      onKeyDown={onModalKey}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={`Export ${name}`}
        className="w-full max-w-lg overflow-hidden rounded-xl border border-line bg-raised shadow-[0_24px_64px_rgb(0_0_0/0.22)]"
      >
        <div className="flex items-start gap-3 px-6 pt-5">
          <div className="min-w-0 flex-1">
            <h2 className="text-[17px] leading-snug font-semibold">Export report</h2>
            <p className="mt-0.5 truncate text-[12px] text-fg-subtle" title={displayName(name)}>
              <Name text={name} /> · sizes by {mode === "alloc" ? "size on disk" : "size"}
            </p>
          </div>
          <button
            className="flex size-7 items-center justify-center rounded-md text-fg-subtle focus-ring hover:bg-hover hover:text-fg"
            aria-label="Close"
            disabled={busy}
            onClick={onClose}
          >
            <X className="size-4" />
          </button>
        </div>
        <div className="px-6 pt-4 pb-5">
          <div
            role="radiogroup"
            aria-label="Format"
            className="grid grid-cols-2 gap-2"
            onKeyDown={(e) => {
              onRadioGroupKey(
                e,
                FORMATS.map((f) => f.id),
                v.format,
                (format) => {
                  set({ format });
                },
              );
            }}
          >
            {FORMATS.map((f) => {
              const Icon = f.icon;
              const on = v.format === f.id;
              return (
                <button
                  key={f.id}
                  role="radio"
                  aria-checked={on}
                  tabIndex={on ? 0 : -1}
                  disabled={busy}
                  className={`flex items-center gap-2 rounded-lg border px-3 py-2 text-left focus-ring ${
                    on ? "border-accent bg-select" : "border-line hover:bg-hover"
                  }`}
                  onClick={() => {
                    set({ format: f.id });
                  }}
                >
                  <Icon className={`size-4 shrink-0 ${on ? "text-accent-text" : "text-fg-muted"}`} strokeWidth={1.75} />
                  <span className="font-medium">{f.label}</span>
                </button>
              );
            })}
          </div>
          <p className="mt-2 min-h-[2.5em] text-[12px] leading-snug text-fg-muted">{fmt?.hint}</p>
          <div className="mt-3 grid grid-cols-[auto_1fr] items-center gap-x-4 gap-y-2 text-[13px]">
            <label htmlFor="export-depth" className="text-fg-muted">
              Folder depth
            </label>
            <select
              disabled={busy}
              id="export-depth"
              className={select}
              value={v.depth}
              onChange={(e) => {
                set({ depth: Number(e.target.value) });
              }}
            >
              {DEPTHS.map((d) => (
                <option key={d.value} value={d.value}>
                  {d.label}
                </option>
              ))}
            </select>
            {v.format !== "text" && (
              <>
                <label htmlFor="export-top" className="text-fg-muted">
                  Items per folder
                </label>
                <select
                  disabled={busy}
                  id="export-top"
                  className={select}
                  value={v.top}
                  onChange={(e) => {
                    set({ top: Number(e.target.value) });
                  }}
                >
                  {TOPS.map((t) => (
                    <option key={t.value} value={t.value}>
                      {t.label}
                    </option>
                  ))}
                </select>
                <label htmlFor="export-files" className="text-fg-muted">
                  Largest files
                </label>
                <select
                  disabled={busy}
                  id="export-files"
                  className={select}
                  value={v.files}
                  onChange={(e) => {
                    set({ files: Number(e.target.value) });
                  }}
                >
                  {FILES.map((n) => (
                    <option key={n} value={n}>
                      {n === 0 ? "None" : n}
                    </option>
                  ))}
                </select>
              </>
            )}
          </div>
          <p className="mt-3 text-[12px] text-fg-subtle">Units and hidden items follow your display settings.</p>
          {done && (
            <p role="status" className="mt-3 flex items-start gap-1.5 text-[12px] [overflow-wrap:anywhere] text-fg">
              <Check className="mt-0.5 size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />
              {done}
            </p>
          )}
          {error && (
            <p role="alert" className="mt-3 text-[12px] text-danger-text">
              {error}
            </p>
          )}
        </div>
        <div className="flex justify-end gap-2 border-t border-line bg-canvas px-6 py-4">
          <button
            ref={closeRef}
            className="h-8 rounded-md border border-line-strong bg-surface px-3 font-medium focus-ring hover:bg-sunken active:bg-pressed disabled:opacity-50"
            disabled={busy}
            onClick={onClose}
          >
            {done ? "Done" : "Cancel"}
          </button>
          <button
            ref={primaryRef}
            className="flex h-8 items-center justify-center gap-1.5 rounded-md bg-accent px-3 font-medium text-on-accent hover:bg-accent-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:opacity-60"
            disabled={busy}
            onClick={run}
          >
            {busy && <LoaderCircle className="size-3.5 animate-spin" />}
            {v.format === "text" ? "Copy to clipboard" : "Save…"}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
