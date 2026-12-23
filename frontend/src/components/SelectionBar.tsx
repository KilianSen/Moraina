import { Clipboard, FolderSearch, Trash2, X } from "lucide-react";
import { type Mode, isMac } from "../lib/api";
import type { SelectionInfo } from "../../bindings/diskvis/internal/scan/models";
import { formatBytes, formatCount } from "../lib/format";

const isWindows = navigator.userAgent.includes("Windows");
const trashName = isWindows ? "Recycle Bin" : "Trash";
const revealLabel = isMac ? "Show in Finder" : isWindows ? "Show in Explorer" : "Show in Files";

interface Props {
  count: number;
  /** The totals from the backend, which counts items inside other selected items once. */
  info: SelectionInfo | undefined;
  mode: Mode;
  scanning: boolean;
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
            disabled={scanning}
            title={scanning ? `Wait for the scan to finish before moving items to the ${trashName}.` : "Asks first"}
            onClick={onTrash}
          >
            <Trash2 className="size-3.5" /> Move to {trashName}…
          </BarButton>
        )}
        <BarButton onClick={onCopyPaths} title="One path per line">
          <Clipboard className="size-3.5" /> Copy paths
        </BarButton>
        <BarButton onClick={onReveal} title={`${revealLabel} (the first item)`}>
          <FolderSearch className="size-3.5" /> Reveal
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
}: {
  children: React.ReactNode;
  onClick: () => void;
  title?: string;
  danger?: boolean;
  disabled?: boolean;
}) {
  return (
    <button
      title={title}
      disabled={disabled}
      onClick={onClick}
      className={`inline-flex h-7 items-center gap-1.5 rounded-md px-2 font-medium whitespace-nowrap focus-ring hover:bg-hover active:bg-pressed disabled:pointer-events-none disabled:opacity-45 ${
        danger ? "text-danger-text hover:bg-danger/10" : "text-fg"
      }`}
    >
      {children}
    </button>
  );
}
