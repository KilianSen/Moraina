import { type RefObject, useCallback, useEffect, useLayoutEffect, useRef } from "react";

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

/** How many recently focused elements are remembered. */
const HISTORY = 8;
/** Recently focused elements, newest last (see `rememberFocus`). */
const focusHistory: HTMLElement[] = [];
let tracking = false;

/**
 * The button that opened the menu el is in, if it is in one: the menu's
 * trigger (aria-haspopup) near it. Menus here are a trigger and a
 * role="menu" list in one wrapper.
 */
function menuOpener(el: HTMLElement): HTMLElement | null {
  const menu = el.closest<HTMLElement>("[role='menu']");
  let box = menu?.parentElement;
  // A few levels up at most: further out, a button is another menu's.
  for (let up = 0; up < 3 && box && box !== document.body; up++, box = box.parentElement) {
    const trigger = [...box.querySelectorAll<HTMLElement>("[aria-haspopup]")].find((t) => !menu?.contains(t));
    if (trigger) {
      return trigger;
    }
  }
  return null;
}

/**
 * Keeps track of where focus has been, so a dialog opened from a menu item
 * (which is gone by the time the dialog closes) can give focus back to the
 * menu's button. Installed once, by the first modal.
 */
function rememberFocus() {
  if (tracking) {
    return;
  }
  tracking = true;
  document.addEventListener(
    "focusin",
    (e) => {
      if (!(e.target instanceof HTMLElement)) {
        return;
      }
      for (const el of [menuOpener(e.target), e.target]) {
        if (!el) {
          continue;
        }
        const i = focusHistory.indexOf(el);
        if (i >= 0) {
          focusHistory.splice(i, 1);
        }
        focusHistory.push(el);
      }
      focusHistory.splice(0, focusHistory.length - HISTORY);
    },
    true,
  );
}

/** Whether focus can go back to el: still on the page, usable, not inert. */
function canRefocus(el: HTMLElement | null | undefined, overlay: HTMLElement | null): el is HTMLElement {
  return (
    !!el &&
    el !== document.body &&
    el.isConnected &&
    !el.closest("[inert]") &&
    !(overlay?.contains(el) ?? false) &&
    !(el as HTMLButtonElement).disabled
  );
}

/**
 * The inert locks the open modals hold, per element: how many of them made
 * it inert. Modals can overlap (one still in its exit animation while the
 * next opens), so an element goes back to normal only once the last one
 * that locked it lets go.
 */
const inertLocks = new Map<HTMLElement, number>();

/** The open modals, oldest first: only the topmost one gives focus back. */
const openModals: object[] = [];

/**
 * Makes everything but the overlay and the elements marked MODAL_KEEP inert;
 * returns the elements it locked, to undo it with `releaseInert`. An element
 * inert for another reason (a hidden tab) is left alone; one another modal
 * made inert gets one more lock. Walks down only the branches that hold
 * something to keep.
 */
function inertAllBut(overlay: HTMLElement): HTMLElement[] {
  const keep = [overlay, ...document.querySelectorAll<HTMLElement>(`[${MODAL_KEEP}]`)];
  const locked: HTMLElement[] = [];
  const walk = (parent: Element) => {
    for (const el of parent.children) {
      if (!(el instanceof HTMLElement) || keep.includes(el)) {
        continue;
      }
      const locks = inertLocks.get(el);
      if (locks !== undefined) {
        inertLocks.set(el, locks + 1);
        locked.push(el);
      } else if (el.inert) {
        continue;
      } else if (keep.some((k) => el.contains(k))) {
        walk(el);
      } else {
        el.inert = true;
        inertLocks.set(el, 1);
        locked.push(el);
      }
    }
  };
  walk(document.body);
  return locked;
}

/** Lets go of the locks `inertAllBut` took: an element no modal holds any more is usable again. */
function releaseInert(locked: HTMLElement[]) {
  for (const el of locked) {
    const locks = (inertLocks.get(el) ?? 1) - 1;
    if (locks > 0) {
      inertLocks.set(el, locks);
    } else {
      inertLocks.delete(el);
      el.inert = false;
    }
  }
}

/**
 * What every modal dialog needs: the rest of the app inert while it is open
 * (except the window's caption buttons), Tab kept inside it, Escape to
 * close, the first control (or `initialFocus`) focused, and focus back where
 * it was once it closes (or, if that is gone, to what had focus before it,
 * such as the button of the menu that opened the dialog). Put `ref` and
 * `onKeyDown` on the overlay.
 *
 * `closeThen(action)` closes the dialog and runs action once it is gone (after
 * any exit animation): with the app usable again, so the action can move
 * focus (focus then stays where the action put it) or open another dialog.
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

  // What to do once the dialog is gone (see `closeThen`).
  const after = useRef<(() => void) | null>(null);

  useLayoutEffect(() => {
    // Remember the focus first: making its container inert drops it.
    rememberFocus();
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    // Where focus was before, newest first: the fallbacks if `previous` is gone
    // by then (a menu item that closed its menu, the body when a click on it
    // took no focus), such as the menu's button.
    const earlier = [...focusHistory].reverse();
    const overlay = ref.current;
    if (!overlay) {
      return;
    }
    const token = {};
    openModals.push(token);
    const locked = inertAllBut(overlay);
    const first =
      initialFocus?.current ??
      overlay.querySelector<HTMLElement>("[role='tab'][aria-selected='true']") ??
      focusables(overlay)[0];
    first?.focus();
    return () => {
      const i = openModals.indexOf(token);
      const topmost = i === openModals.length - 1;
      openModals.splice(i, 1);
      releaseInert(locked);
      const action = after.current;
      after.current = null;
      action?.();
      // Focus goes back only from the topmost dialog, and only if it is still
      // in it, lost, or on a caption button: not if another dialog has it, or
      // the action moved it.
      const active = document.activeElement;
      if (
        topmost &&
        (!active || active === document.body || overlay.contains(active) || active.closest(`[${MODAL_KEEP}]`))
      ) {
        const back = [previous, ...earlier].find((el) => canRefocus(el, overlay));
        back?.focus();
      }
    };
    // Once, when the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  /** Closes the dialog, then runs action once it is gone (see above). */
  const closeThen = useCallback((action: () => void) => {
    after.current = action;
    latest.current.onClose();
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

  return { ref, onKeyDown, closeThen };
}
