import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import { Check, LoaderCircle, type LucideIcon } from "lucide-react";

export interface MenuItem {
  label: string;
  /** Not needed for a checkbox item (`checked` set), which shows a check mark instead. */
  icon?: LucideIcon;
  onSelect: () => void;
  disabled?: boolean;
  /** Shown as a tooltip, e.g. why the item is disabled. */
  hint?: string;
  danger?: boolean;
  separatorBefore?: boolean;
  /** Makes the item a checkbox (menuitemcheckbox) in this state. */
  checked?: boolean;
  /** Leaves the menu open when the item is chosen (checkboxes toggled in a row). */
  keepOpen?: boolean;
}

/**
 * Gives focus back on unmount to the element that had it when the component
 * mounted, unless focus has meanwhile moved somewhere else on purpose (a
 * click elsewhere). Must be the first layout effect, before anything is focused.
 */
function useRestoreFocus(container: React.RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const el = container.current;
    return () => {
      const active = document.activeElement;
      if (previous?.isConnected && (!active || active === document.body || el?.contains(active))) {
        previous.focus();
      }
    };
  }, [container]);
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
  useRestoreFocus(ref);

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
        // As native menus do: the menu goes, focus goes back to where it was.
        onClose();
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
      className="fixed z-50 min-w-56 rounded-lg border border-line bg-raised p-1 text-[13px] shadow-[0_8px_28px_rgb(0_0_0/0.16)] dark:shadow-[0_8px_28px_rgb(0_0_0/0.5)]"
      style={pos}
      onKeyDown={onKeyDown}
      onContextMenu={(e) => {
        e.preventDefault();
      }}
    >
      {items.map(({ label, icon: Icon, onSelect, disabled, hint, danger, separatorBefore, checked, keepOpen }) => (
        <div key={label}>
          {separatorBefore && <div className="-mx-1 my-1 border-t border-line" />}
          <button
            role={checked === undefined ? "menuitem" : "menuitemcheckbox"}
            aria-checked={checked}
            disabled={disabled}
            title={hint}
            className={`flex h-8 w-full items-center gap-3 rounded-md px-2.5 text-left outline-none focus:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)] active:bg-pressed disabled:opacity-40 disabled:focus:bg-transparent ${
              danger ? "text-danger-text" : ""
            }`}
            onMouseEnter={(e) => {
              e.currentTarget.focus();
            }}
            onClick={() => {
              if (!keepOpen) {
                onClose();
              }
              onSelect();
            }}
          >
            {checked === undefined ? (
              Icon && <Icon className={`size-4 shrink-0 ${danger ? "" : "text-fg-muted"}`} strokeWidth={1.75} />
            ) : (
              <Check className={`size-4 shrink-0 text-accent ${checked ? "" : "invisible"}`} strokeWidth={2} />
            )}
            {label}
          </button>
        </div>
      ))}
    </div>
  );
}

/**
 * A modal confirmation of something destructive. It opens with Cancel
 * focused: it can open a moment after the key that asked for it (the backend
 * prepares what it lists first), so an Enter or Space pressed meanwhile must
 * not confirm what the user has not seen yet. Enter confirms once the
 * confirm button has focus (Tab, or a click); Escape cancels.
 * Everything behind it is inert while it is open, so neither Tab nor a click can
 * reach the app behind it; focus returns to where it was when it closes.
 */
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
  const cancelRef = useRef<HTMLButtonElement>(null);
  const id = useId();
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({
    onClose: onCancel,
    canClose: !busy,
    initialFocus: cancelRef,
  });

  return createPortal(
    <div
      ref={modalRef}
      className={`${MODAL_OVERLAY} flex items-center justify-center bg-black/30 p-6 dark:bg-black/50`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) {
          onCancel();
        }
      }}
      onKeyDown={onModalKey}
    >
      {/* An alertdialog: screen readers read the title and what it lists
          (the item count, the warnings) when it opens. */}
      <div
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={`${id}-title`}
        aria-describedby={`${id}-body`}
        aria-busy={busy}
        className="w-full max-w-md overflow-hidden rounded-xl border border-line bg-raised shadow-[0_24px_64px_rgb(0_0_0/0.22)]"
      >
        <div className="px-6 pt-5 pb-5">
          <h2 id={`${id}-title`} className="text-[17px] leading-snug font-semibold [overflow-wrap:anywhere]">
            {title}
          </h2>
          <div id={`${id}-body`} className="mt-3 text-fg-muted">
            {children}
          </div>
        </div>
        <div className="grid grid-cols-2 gap-2 border-t border-line bg-canvas px-6 py-4">
          <button
            ref={cancelRef}
            className="h-8 rounded-md border border-line-strong bg-surface px-3 font-medium focus-ring hover:bg-sunken active:bg-pressed disabled:opacity-50"
            disabled={busy}
            onClick={onCancel}
          >
            Cancel
          </button>
          <button
            className="flex h-8 items-center justify-center gap-1.5 rounded-md bg-danger px-3 font-medium text-on-danger hover:bg-danger-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger disabled:opacity-60"
            disabled={busy}
            onClick={onConfirm}
          >
            {busy && <LoaderCircle className="size-3.5 animate-spin" />}
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}

/**
 * A modal notice: something the user must see (what could not be done),
 * with Close focused and, optionally, actions beside it (Copy paths).
 */
export function NoticeDialog({
  title,
  actions = [],
  onClose,
  children,
}: {
  title: string;
  actions?: { label: string; onClick: () => void }[];
  onClose: () => void;
  children: ReactNode;
}) {
  const closeRef = useRef<HTMLButtonElement>(null);
  const id = useId();
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({ onClose, initialFocus: closeRef });
  return createPortal(
    <div
      ref={modalRef}
      className={`${MODAL_OVERLAY} flex items-center justify-center bg-black/30 p-6 dark:bg-black/50`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
      onKeyDown={onModalKey}
    >
      <div
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={`${id}-title`}
        aria-describedby={`${id}-body`}
        className="w-full max-w-md overflow-hidden rounded-xl border border-line bg-raised shadow-[0_24px_64px_rgb(0_0_0/0.22)]"
      >
        <div className="px-6 pt-5 pb-5">
          <h2 id={`${id}-title`} className="text-[17px] leading-snug font-semibold [overflow-wrap:anywhere]">
            {title}
          </h2>
          <div id={`${id}-body`} className="mt-3 text-fg-muted">
            {children}
          </div>
        </div>
        <div className="flex justify-end gap-2 border-t border-line bg-canvas px-6 py-4">
          {actions.map((a) => (
            <button
              key={a.label}
              className="h-8 rounded-md border border-line-strong bg-surface px-3 font-medium focus-ring hover:bg-sunken active:bg-pressed"
              onClick={a.onClick}
            >
              {a.label}
            </button>
          ))}
          <button
            ref={closeRef}
            className="h-8 rounded-md bg-accent px-4 font-medium text-on-accent focus-ring hover:bg-accent-hover"
            onClick={onClose}
          >
            Close
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
