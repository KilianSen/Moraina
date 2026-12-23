import { Clipboard, FolderSearch, LoaderCircle, Trash2, X } from "lucide-react";
import { type Mode } from "../lib/api";
import type { SelectionInfo } from "../../bindings/diskvis/internal/scan/models";
import { formatBytes, formatCount } from "../lib/format";
import { trashName, revealLabel } from "../lib/platform";
import { REMOTE } from "../lib/fileActions";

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
  return (
    <div
      role="region"
      aria-label="Selection"
      className="flex h-9 shrink-0 items-center gap-1 border-t border-line bg-raised px-2 text-[12px]"
    >
      <span className="tabular truncate px-1.5 text-fg-muted" aria-live="polite">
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
      <div className="ml-auto flex shrink-0 items-center gap-1">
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
      className={`inline-flex h-7 items-center gap-1.5 rounded-md px-2 font-medium whitespace-nowrap focus-ring enabled:hover:bg-hover enabled:active:bg-pressed disabled:cursor-not-allowed disabled:opacity-45 ${
        danger ? "text-danger-text enabled:hover:bg-danger/10" : "text-fg"
      }`}
    >
      {children}
    </button>
  );
}
