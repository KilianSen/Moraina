import { useEffect, useState } from "react";
import { motion } from "motion/react";
import { Clipboard, FolderSearch, LoaderCircle, Trash2, X } from "lucide-react";
import { type Mode } from "../lib/api";
import type { SelectionInfo } from "../../bindings/moraina/internal/scan/models";
import { formatBytes, formatCount } from "../lib/format";
import { trashName, revealLabel } from "../lib/platform";
import { REMOTE } from "../lib/fileActions";
import { SPRING_SHEET } from "../lib/motion";

interface Props {
  count: number;
  /** The totals from the backend, which counts items inside other selected items once. */
  info: SelectionInfo | undefined;
  mode: Mode;
  scanning: boolean;
  /** A saved scan made on another computer: its files are not here, so only copying paths works. */
  remote?: boolean;
  /** True while the confirmation is prepared: the button shows it is busy. */
  preparing?: boolean;
  /** Why nothing can be moved to the trash in this window: the button goes. */
  trashOff?: string;
  onTrash: () => void;
  onCopyPaths: () => void;
  onReveal: () => void;
  onClear: () => void;
}

/** How long the selection must stay the same before it is announced, in ms. */
export const ANNOUNCE_DELAY = 600;

/** `value` once it has not changed for `ms`: what a live region should read. */
function useSettled(value: string, ms: number): string {
  const [settled, setSettled] = useState("");
  useEffect(() => {
    const t = window.setTimeout(() => {
      setSettled(value);
    }, ms);
    return () => {
      window.clearTimeout(t);
    };
  }, [value, ms]);
  return settled;
}

/** Shown while several items are selected: their total and what can be done with all of them. */
export function SelectionBar({
  count,
  info,
  mode,
  scanning,
  remote = false,
  preparing = false,
  trashOff,
  onTrash,
  onCopyPaths,
  onReveal,
  onClear,
}: Props) {
  const size = info ? (mode === "alloc" ? info.alloc : info.size) : undefined;
  const nested = info && info.top < info.count ? info.count - info.top : 0;
  // Read once the selection settles (Shift+arrow changes it with every key,
  // and the size arrives a moment after the count), not at every step.
  const spoken = useSettled(
    `${formatCount(count)} items${size !== undefined ? `, ${formatBytes(size)} selected` : ""}`,
    ANNOUNCE_DELAY,
  );
  return (
    <div className="pointer-events-none fixed inset-x-0 bottom-9 z-30 flex justify-center px-4">
      <motion.div
        role="region"
        aria-label="Selection"
        initial={{ opacity: 0, y: 14, scale: 0.96 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        exit={{ opacity: 0, y: 10, scale: 0.97 }}
        transition={SPRING_SHEET}
        className="pointer-events-auto flex max-w-full items-center gap-1.5 rounded-xl border border-line/80 bg-raised/88 px-2.5 py-1.5 text-[12px] shadow-[0_12px_40px_rgb(0_0_0/0.24)] backdrop-blur-xl dark:shadow-[0_12px_40px_rgb(0_0_0/0.55)]"
      >
        <span className="sr-only" role="status">
          {spoken}
        </span>
        <span className="tabular truncate px-1.5 text-fg-muted">
          <span className="font-semibold text-fg">{formatCount(count)} items</span>
          {size !== undefined && (
            <>
              {" · "}
              <span className="font-semibold text-fg">{formatBytes(size)}</span> selected
            </>
          )}
          {nested > 0 && (
            <span className="text-fg-subtle" title="Items inside other selected folders are counted once">
              {" "}
              ({formatCount(nested)} inside other selected folders)
            </span>
          )}
        </span>
        <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-line" />
        <div className="flex shrink-0 items-center gap-0.5">
          {!trashOff && (
            <BarButton
              danger
              disabled={scanning || remote || preparing}
              busy={preparing}
              title={
                remote
                  ? REMOTE
                  : scanning
                    ? `Wait for the scan to finish before moving items to the ${trashName}.`
                    : "Asks first"
              }
              onClick={onTrash}
            >
              {preparing ? <LoaderCircle className="size-3.5 animate-spin" /> : <Trash2 className="size-3.5" />} Move to{" "}
              {trashName}…
            </BarButton>
          )}
          <BarButton onClick={onCopyPaths} title="One path per line">
            <Clipboard className="size-3.5" /> Copy paths
          </BarButton>
          <BarButton
            onClick={onReveal}
            disabled={remote}
            title={remote ? REMOTE : `${revealLabel}: the item the keyboard is on`}
          >
            <FolderSearch className="size-3.5" /> {revealLabel}
          </BarButton>
          <BarButton onClick={onClear} title="Clear the selection (Esc)">
            <X className="size-3.5" /> Clear
          </BarButton>
        </div>
      </motion.div>
    </div>
  );
}

function BarButton({
  children,
  onClick,
  title,
  danger,
  disabled,
  busy,
}: {
  children: React.ReactNode;
  onClick: () => void;
  title?: string;
  danger?: boolean;
  disabled?: boolean;
  busy?: boolean;
}) {
  return (
    <button
      title={title}
      disabled={disabled}
      aria-busy={busy}
      onClick={onClick}
      className={`inline-flex h-7 items-center gap-1.5 rounded-lg px-2 font-medium whitespace-nowrap focus-ring enabled:hover:bg-hover enabled:active:bg-pressed disabled:cursor-not-allowed disabled:opacity-45 ${
        danger ? "text-danger-text enabled:hover:bg-danger/10" : "text-fg"
      }`}
    >
      {children}
    </button>
  );
}
