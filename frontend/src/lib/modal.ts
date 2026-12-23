import { type RefObject, useEffect, useLayoutEffect, useRef } from "react";

/**
 * Where a modal's backdrop goes: everything below the title bar, so the
 * window can still be dragged, minimised, maximised and closed while a
 * dialog is open (the title bar's own controls are inert meanwhile).
 */
export const MODAL_OVERLAY = "fixed inset-x-0 bottom-0 top-(--titlebar-height) z-50";

/** Marks an element that stays usable while a modal is open (the caption buttons). */
export const MODAL_KEEP = "data-modal-keep";

const FOCUSABLE =
  "button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), a[href], [tabindex]:not([tabindex='-1'])";

/** The elements Tab can reach in root, in document order. */
function focusables(root: HTMLElement): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => !el.closest("[inert]"));
}

/**
 * Makes everything but the overlay and the elements marked MODAL_KEEP inert;
 * returns the elements it changed (those that were not inert already), to
 * undo it. Walks down only the branches that hold something to keep.
 */
function inertAllBut(overlay: HTMLElement): HTMLElement[] {
  const keep = [overlay, ...document.querySelectorAll<HTMLElement>(`[${MODAL_KEEP}]`)];
  const changed: HTMLElement[] = [];
  const walk = (parent: Element) => {
    for (const el of parent.children) {
      if (!(el instanceof HTMLElement) || keep.includes(el) || el.inert) {
        continue;
      }
      if (keep.some((k) => el.contains(k))) {
        walk(el);
      } else {
        el.inert = true;
        changed.push(el);
      }
    }
  };
  walk(document.body);
  return changed;
}

/**
 * What every modal dialog needs: the rest of the app inert while it is open
 * (except the window's caption buttons), Tab kept inside it, Escape to
 * close, the first control (or `initialFocus`) focused, and focus back where
 * it was once it closes. Put `ref` and `onKeyDown` on the overlay.
 */
export function useModal({
  onClose,
  canClose = true,
  initialFocus,
}: {
  onClose: () => void;
  /** False while the dialog is busy: Escape does nothing. */
  canClose?: boolean;
  /** The control to focus first; else the selected tab or the first control. */
  initialFocus?: RefObject<HTMLElement | null>;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const latest = useRef({ onClose, canClose });
  useEffect(() => {
    latest.current = { onClose, canClose };
  });

  useLayoutEffect(() => {
    // Remember the focus first: making its container inert drops it.
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const overlay = ref.current;
    if (!overlay) {
      return;
    }
    const changed = inertAllBut(overlay);
    const first =
      initialFocus?.current ??
      overlay.querySelector<HTMLElement>("[role='tab'][aria-selected='true']") ??
      focusables(overlay)[0];
    first?.focus();
    return () => {
      for (const el of changed) {
        el.inert = false;
      }
      if (previous?.isConnected && !previous.closest("[inert]")) {
        previous.focus();
      }
    };
    // Once, when the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      if (latest.current.canClose) {
        latest.current.onClose();
      }
    } else if (e.key === "Tab" && ref.current) {
      const items = focusables(ref.current);
      const first = items[0];
      const last = items[items.length - 1];
      if (!first || !last) {
        e.preventDefault();
      } else {
        const active = document.activeElement as HTMLElement | null;
        const inside = !!active && items.includes(active);
        if (e.shiftKey && (active === first || !inside)) {
          last.focus();
          e.preventDefault();
        } else if (!e.shiftKey && (active === last || !inside)) {
          first.focus();
          e.preventDefault();
        }
      }
    }
    // Window-wide shortcuts (tabs, Ctrl+F) do not reach the app behind it.
    e.stopPropagation();
  };

  return { ref, onKeyDown };
}
