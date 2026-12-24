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

/** Below this window width the toolbar's buttons show only their icons. */
export const COMPACT_TOOLBAR = 1100;

/** Whether the toolbar is in its narrow form (icons only, no wordmark). */
export function useCompactToolbar(): boolean {
  return useWindowWidth() < COMPACT_TOOLBAR;
}
