import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { LoaderCircle, type LucideIcon } from "lucide-react";

export interface MenuItem {
  label: string;
  icon: LucideIcon;
  onSelect: () => void;
  disabled?: boolean;
  /** Shown as a tooltip, e.g. why the item is disabled. */
  hint?: string;
  danger?: boolean;
  separatorBefore?: boolean;
}

/** A right-click menu at (x, y). Closes on Escape, a click outside, scrolling or leaving the window. */
export function ContextMenu({
  x,
  y,
  items,
  onClose,
}: {
  x: number;
  y: number;
  items: MenuItem[];
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: x, top: y });

  // Keep the menu inside the window, flipping it up or left near the edges.
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) {
      return;
    }
    const { width, height } = el.getBoundingClientRect();
    setPos({
      left: x + width > window.innerWidth - 4 ? Math.max(4, x - width) : x,
      top: y + height > window.innerHeight - 4 ? Math.max(4, y - height) : y,
    });
    el.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
  }, [x, y]);

  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) {
        onClose();
      }
    };
    window.addEventListener("mousedown", onDown, true);
    window.addEventListener("wheel", onClose, true);
    window.addEventListener("resize", onClose);
    window.addEventListener("blur", onClose);
    return () => {
      window.removeEventListener("mousedown", onDown, true);
      window.removeEventListener("wheel", onClose, true);
      window.removeEventListener("resize", onClose);
      window.removeEventListener("blur", onClose);
    };
  }, [onClose]);

  const onKeyDown = (e: React.KeyboardEvent) => {
    const buttons = [...(ref.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [])];
    const i = buttons.indexOf(document.activeElement as HTMLButtonElement);
    switch (e.key) {
      case "Escape":
        onClose();
        break;
      case "ArrowDown":
        buttons[(i + 1) % buttons.length]?.focus();
        break;
      case "ArrowUp":
        buttons[(i - 1 + buttons.length) % buttons.length]?.focus();
        break;
      case "Tab":
        break;
      default:
        return;
    }
    e.preventDefault();
    e.stopPropagation();
  };

  return (
    <div
      ref={ref}
      role="menu"
      className="fixed z-50 min-w-52 rounded-md border border-zinc-200 bg-white/95 py-1 text-[13px] shadow-xl backdrop-blur dark:border-zinc-700 dark:bg-zinc-800/95"
      style={pos}
      onKeyDown={onKeyDown}
      onContextMenu={(e) => {
        e.preventDefault();
      }}
    >
      {items.map(({ label, icon: Icon, onSelect, disabled, hint, danger, separatorBefore }) => (
        <div key={label}>
          {separatorBefore && <div className="my-1 border-t border-zinc-200 dark:border-zinc-700" />}
          <button
            role="menuitem"
            disabled={disabled}
            title={hint}
            className={`flex w-full items-center gap-2.5 px-3 py-1.5 text-left outline-none focus:bg-sky-500 focus:text-white disabled:opacity-40 disabled:focus:bg-transparent ${
              danger ? "text-red-600 dark:text-red-400" : ""
            }`}
            onMouseEnter={(e) => {
              e.currentTarget.focus();
            }}
            onClick={() => {
              onClose();
              onSelect();
            }}
          >
            <Icon className="size-4 shrink-0" strokeWidth={1.75} />
            {label}
          </button>
        </div>
      ))}
    </div>
  );
}

/** A modal confirmation. Enter confirms (the confirm button has focus), Escape cancels. */
export function ConfirmDialog({
  title,
  confirmLabel,
  busy,
  onConfirm,
  onCancel,
  children,
}: {
  title: string;
  confirmLabel: string;
  busy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
  children: ReactNode;
}) {
  const confirmRef = useRef<HTMLButtonElement>(null);

  // Focus the confirm button, and give focus back (e.g. to the tree) on close.
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    confirmRef.current?.focus();
    return () => {
      previous?.focus();
    };
  }, []);

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-6"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) {
          onCancel();
        }
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape" && !busy) {
          onCancel();
        }
        e.stopPropagation();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className="w-full max-w-md rounded-lg border border-zinc-200 bg-white shadow-2xl dark:border-zinc-700 dark:bg-zinc-800"
      >
        <div className="px-5 pt-4 pb-3">
          <h2 className="text-[15px] font-semibold text-zinc-900 dark:text-white">{title}</h2>
          <div className="mt-2 text-zinc-600 dark:text-zinc-300">{children}</div>
        </div>
        <div className="flex justify-end gap-2 rounded-b-lg border-t border-zinc-200 bg-zinc-50 px-5 py-3 dark:border-zinc-700 dark:bg-zinc-900/40">
          <button
            className="rounded-md border border-zinc-300 px-3 py-1.5 font-medium hover:bg-zinc-100 disabled:opacity-50 dark:border-zinc-600 dark:hover:bg-zinc-700"
            disabled={busy}
            onClick={onCancel}
          >
            Cancel
          </button>
          <button
            ref={confirmRef}
            className="flex items-center gap-1.5 rounded-md bg-red-600 px-3 py-1.5 font-medium text-white hover:bg-red-500 focus-visible:ring-2 focus-visible:ring-red-400 focus-visible:ring-offset-2 focus-visible:outline-none disabled:opacity-60 dark:ring-offset-zinc-800"
            disabled={busy}
            onClick={onConfirm}
          >
            {busy && <LoaderCircle className="size-3.5 animate-spin" />}
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
