import { useEffect } from "react";
import { Window } from "@wailsio/runtime";
import { isMac } from "./api";
import { useWindowWidth } from "./hooks";
import { displayName } from "./display";

/**
 * The window frame the Go side chose (window.go, read in index.html):
 * "custom" when the app draws the minimise, maximise and close buttons
 * (Windows, frameless). macOS keeps its traffic lights, Linux its native
 * title bar.
 */
export const customWindowButtons = document.documentElement.dataset.titlebar === "custom";

/** Space for the macOS traffic lights at the toolbar's left end. */
export const titleBarInset = isMac ? "pl-20" : "pl-3";

/** Keeps the window title (taskbar, Alt+Tab) in step with what is shown. */
export function useWindowTitle(path: string | null) {
  useEffect(() => {
    Window.SetTitle(path ? `${displayName(path)} - Moraina` : "Moraina").catch(() => {
      // Not in a Wails window.
    });
  }, [path]);
}

/**
 * The title bar holds the tabs, the shown tab's location and actions, and
 * the global controls in one row, so what it shows depends on how much room
 * the tabs leave: each open tab past the first counts as this much less
 * window width. Labels collapse to icons (with tooltips) in this order as
 * the room shrinks; past that the tabs shrink and then scroll, and the path
 * collapses its middle (Breadcrumbs).
 */
export const TAB_ROOM = 125;

/** Room at and above which the focused folder's size shows beside its path. */
export const ROOM_FOCUS_SIZE = 1400;
/** Room at and above which the tab's own actions (Rescan, Scans, Search) show their labels. */
export const ROOM_ACTION_LABELS = 1320;
/** Room below which the global buttons (Drives, Folder…) show only their icons. */
export const COMPACT_TOOLBAR = 1190;

/** The title bar's room: the window width, less what the open tabs past the first take. */
export function toolbarRoom(width: number, tabs: number): number {
  return width - Math.max(0, tabs - 1) * TAB_ROOM;
}

/** The title bar's room (see toolbarRoom), kept current as the window resizes. */
export function useToolbarRoom(tabs: number): number {
  return toolbarRoom(useWindowWidth(), tabs);
}
