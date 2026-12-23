/** Whether a key opens the context menu: the ContextMenu (Menu) key, or Shift+F10. */
export function isMenuKey(e: { key: string; shiftKey: boolean; ctrlKey: boolean; altKey: boolean; metaKey: boolean }) {
  return (
    (e.key === "ContextMenu" && !e.shiftKey) || (e.key === "F10" && e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey)
  );
}

/**
 * The item row the keyboard is on, for its context menu: the active
 * descendant of a tree or list, or a focused row itself.
 */
export function menuRow(target: HTMLElement): HTMLElement | null {
  const active = target.getAttribute("aria-activedescendant");
  if (active) {
    return document.getElementById(active);
  }
  return target.closest<HTMLElement>("[role='option'], [role='treeitem'], [role='listitem']");
}

/**
 * Opens the context menu of the row the keyboard is on, as a right-click
 * on it would: the views open their menus (with what each adds to it) from
 * the row's own contextmenu handler. The menu shows at the row, not at the
 * mouse. Returns whether there was a row.
 */
export function openMenuAtRow(target: HTMLElement): boolean {
  const row = menuRow(target);
  if (!row) {
    return false;
  }
  const r = row.getBoundingClientRect();
  row.dispatchEvent(
    new MouseEvent("contextmenu", {
      bubbles: true,
      cancelable: true,
      button: 2,
      clientX: r.left + Math.min(r.width / 3, 120),
      clientY: r.bottom - 2,
    }),
  );
  return true;
}
