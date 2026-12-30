import { useCallback, useMemo, useState } from "react";
import { isMac } from "./api";

/**
 * A multi-selection of node IDs, shared by all lists (tree, largest files,
 * search results, cleanup items). `cursor` is the item the keyboard is on
 * and the one the tree and treemap highlight; it is usually selected too,
 * but Ctrl+arrows (Option+arrows on macOS) move it without changing the
 * selection. `anchor` is where
 * a Shift range starts.
 */
export interface SelectionState {
  ids: ReadonlySet<number>;
  cursor: number;
  anchor: number;
}

export interface Mods {
  /** Ctrl, or Cmd on macOS: toggle one item. */
  toggle: boolean;
  /** Shift: select a range from the anchor. */
  range: boolean;
}

export const NO_MODS: Mods = { toggle: false, range: false };

/** The modifier keys of a mouse or keyboard event, the platform's way. */
export function modsOf(e: { ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }): Mods {
  return { toggle: isMac ? e.metaKey : e.ctrlKey, range: e.shiftKey };
}

/**
 * Up one level: Alt+Up, Cmd+Up on macOS (Finder's). The lists leave it to
 * the scan view, so it works wherever the focus is.
 */
export function isUpLevelKey(e: {
  key: string;
  altKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
}): boolean {
  return e.key === "ArrowUp" && !e.shiftKey && (isMac ? e.metaKey && !e.altKey : e.altKey && !e.ctrlKey);
}

export function initialSelection(id: number): SelectionState {
  return { ids: new Set([id]), cursor: id, anchor: id };
}

/** Selects only `id`. */
export function selectOnly(s: SelectionState, id: number): SelectionState {
  if (s.cursor === id && s.anchor === id && s.ids.size === 1 && s.ids.has(id)) {
    return s;
  }
  return initialSelection(id);
}

/** Adds or removes `id`, which becomes the cursor and the anchor. */
export function toggle(s: SelectionState, id: number): SelectionState {
  const ids = new Set(s.ids);
  if (!ids.delete(id)) {
    ids.add(id);
  }
  return { ids, cursor: id, anchor: id };
}

/**
 * Selects the items of `order` from the anchor to `id`. With `keep`, they
 * are added to the selection (Ctrl+Shift), else they replace it. If the
 * anchor is not in `order` (it is in another list), the range starts at `id`.
 */
export function extend(s: SelectionState, order: readonly number[], id: number, keep = false): SelectionState {
  const to = order.indexOf(id);
  if (to < 0) {
    return s;
  }
  let from = order.indexOf(s.anchor);
  let anchor = s.anchor;
  if (from < 0) {
    from = to;
    anchor = id;
  }
  const ids = new Set(keep ? s.ids : []);
  for (let i = Math.min(from, to); i <= Math.max(from, to); i++) {
    const x = order[i];
    if (x !== undefined) {
      ids.add(x);
    }
  }
  return { ids, cursor: id, anchor };
}

/** What a click with modifiers does. */
export function click(s: SelectionState, order: readonly number[], id: number, mods: Mods): SelectionState {
  if (mods.range) {
    return extend(s, order, id, mods.toggle);
  }
  if (mods.toggle) {
    return toggle(s, id);
  }
  return selectOnly(s, id);
}

/** Selects every item of `order` (Ctrl+A), keeping the cursor if it is one of them. */
export function selectAll(s: SelectionState, order: readonly number[]): SelectionState {
  const first = order[0];
  if (first === undefined) {
    return s;
  }
  const cursor = order.includes(s.cursor) ? s.cursor : first;
  return { ids: new Set(order), cursor, anchor: cursor };
}

/** Moves the cursor without changing the selection (Ctrl+arrows). */
export function moveCursor(s: SelectionState, id: number): SelectionState {
  return s.cursor === id ? s : { ...s, cursor: id };
}

/** Leaves only the cursor selected (Escape). */
export function clear(s: SelectionState): SelectionState {
  return selectOnly(s, s.cursor);
}

/** Drops IDs that are gone (moved to the trash), keeping the rest. */
export function without(s: SelectionState, gone: ReadonlySet<number>, next: number): SelectionState {
  const ids = new Set([...s.ids].filter((id) => !gone.has(id)));
  if (ids.size <= 1 || gone.has(s.cursor)) {
    return initialSelection(next);
  }
  return { ids, cursor: s.cursor, anchor: gone.has(s.anchor) ? s.cursor : s.anchor };
}

/**
 * After a live refresh removed the nodes in `gone`: drops them from the
 * selection. `to` is the nearest surviving ancestor of `from`, the cursor
 * when the refresh happened: if the cursor is still there and `from` is gone
 * (to differs), the cursor moves to `to`. A cursor the user moved meanwhile
 * stays where it is, unless it is gone too.
 */
export function prune(s: SelectionState, gone: Iterable<number>, from: number, to: number): SelectionState {
  const g = new Set(gone);
  if (s.cursor === from && to !== from) {
    g.add(from);
  }
  if (!g.has(s.cursor) && ![...s.ids].some((id) => g.has(id))) {
    return s;
  }
  return without(s, g, g.has(s.cursor) ? to : s.cursor);
}

/**
 * After a live refresh renamed or moved items: `moved` maps their old IDs
 * to the new ones, which take their place in the selection.
 */
export function remap(s: SelectionState, moved: ReadonlyMap<number, number>): SelectionState {
  const to = (id: number) => moved.get(id) ?? id;
  if (!moved.has(s.cursor) && !moved.has(s.anchor) && ![...s.ids].some((id) => moved.has(id))) {
    return s;
  }
  return { ids: new Set([...s.ids].map(to)), cursor: to(s.cursor), anchor: to(s.anchor) };
}

export interface Selection {
  ids: ReadonlySet<number>;
  cursor: number;
  /** More than one item is selected. */
  multi: boolean;
  /** The selected IDs in the order they were selected. */
  list: () => number[];
  only: (id: number) => void;
  click: (order: readonly number[], id: number, mods: Mods) => void;
  toggle: (id: number) => void;
  extend: (order: readonly number[], id: number) => void;
  selectAll: (order: readonly number[]) => void;
  moveCursor: (id: number) => void;
  clear: () => void;
  without: (gone: ReadonlySet<number>, next: number) => void;
  prune: (gone: Iterable<number>, from: number, to: number) => void;
  remap: (moved: ReadonlyMap<number, number>) => void;
}

/**
 * The app's selection. It belongs to one scan: when `generation` changes it
 * starts over at `rootId`, because node IDs are reused by the next scan.
 */
export function useSelection(generation: number, rootId: number): Selection {
  const [state, setState] = useState(() => ({ generation, s: initialSelection(rootId) }));
  let s = state.s;
  if (state.generation !== generation) {
    s = initialSelection(rootId);
    setState({ generation, s });
  }
  const update = useCallback(
    (f: (s: SelectionState) => SelectionState) => {
      setState((prev) => {
        const base = prev.generation === generation ? prev.s : initialSelection(rootId);
        const next = f(base);
        return next === prev.s && prev.generation === generation ? prev : { generation, s: next };
      });
    },
    [generation, rootId],
  );
  // The actions stay the same for a scan, so callbacks can depend on them.
  const actions = useMemo(
    () => ({
      only: (id: number) => {
        update((x) => selectOnly(x, id));
      },
      click: (order: readonly number[], id: number, mods: Mods) => {
        update((x) => click(x, order, id, mods));
      },
      toggle: (id: number) => {
        update((x) => toggle(x, id));
      },
      extend: (order: readonly number[], id: number) => {
        update((x) => extend(x, order, id));
      },
      selectAll: (order: readonly number[]) => {
        update((x) => selectAll(x, order));
      },
      moveCursor: (id: number) => {
        update((x) => moveCursor(x, id));
      },
      clear: () => {
        update(clear);
      },
      without: (gone: ReadonlySet<number>, next: number) => {
        update((x) => without(x, gone, next));
      },
      prune: (gone: Iterable<number>, from: number, to: number) => {
        update((x) => prune(x, gone, from, to));
      },
      remap: (moved: ReadonlyMap<number, number>) => {
        update((x) => remap(x, moved));
      },
    }),
    [update],
  );
  return useMemo(
    () => ({ ...actions, ids: s.ids, cursor: s.cursor, multi: s.ids.size > 1, list: () => [...s.ids] }),
    [s, actions],
  );
}

/**
 * The selection keys every list shares: Space toggles the cursor's item,
 * Ctrl+A selects all, Escape leaves only the cursor selected. Returns true
 * if it handled the key. Arrow keys stay with each list, which knows its
 * own layout; Shift and Ctrl arrows go through `arrowTo`. Up one level
 * counts as handled but is left to bubble up to the scan view.
 */
export function handleSelectionKey(
  e: React.KeyboardEvent,
  sel: Selection,
  order: readonly number[],
  cursorId: number | undefined,
): boolean {
  if (isUpLevelKey(e)) {
    return true; // not the list's: the scan view goes up a folder
  }
  const mods = modsOf(e);
  if (e.key === " " && cursorId !== undefined && !e.altKey) {
    sel.toggle(cursorId);
  } else if ((e.key === "a" || e.key === "A") && mods.toggle && !e.shiftKey && !e.altKey) {
    sel.selectAll(order);
  } else if (e.key === "Escape" && sel.multi) {
    sel.clear();
  } else {
    return false;
  }
  e.preventDefault();
  e.stopPropagation();
  return true;
}

/**
 * Moves to `id` with the arrow keys' modifiers: Shift extends the range,
 * Ctrl (Option on macOS, where Cmd+Up is up one level) moves only the
 * cursor. Returns false for a plain move, which the list handles the way it
 * always did (selecting the item).
 */
export function arrowTo(e: React.KeyboardEvent, sel: Selection, order: readonly number[], id: number): boolean {
  const mods = modsOf(e);
  if (mods.range) {
    sel.extend(order, id);
    return true;
  }
  if (isMac ? e.altKey && !e.metaKey : mods.toggle) {
    sel.moveCursor(id);
    return true;
  }
  return false;
}
