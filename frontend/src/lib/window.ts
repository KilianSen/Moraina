import { useEffect, useState } from "react";
import { Events, Window } from "@wailsio/runtime";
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

/*
 * On macOS the window has a transparent unified toolbar (window.go:
 * MacTitleBarHiddenInsetUnified) with the traffic lights over the left end
 * of the app's title bar. Such a toolbar is 52 pt tall and centres the
 * buttons in it, so the title bar takes that height too, and the buttons
 * sit about 20 to 80 pt from the window's left edge: the bar's content
 * starts 16 px after them.
 */
if (isMac) {
  document.documentElement.style.setProperty("--titlebar-height", "3.25rem");
}

/**
 * The padding at the title bar's left end: room for the macOS traffic
 * lights, except in full screen, where macOS hides them.
 */
export function useTitleBarInset(): string {
  const fullscreen = useMacFullscreen();
  return isMac && !fullscreen ? "pl-24" : "pl-3";
}

/** Whether the window is in full screen on macOS (always false elsewhere). */
function useMacFullscreen(): boolean {
  const [fullscreen, setFullscreen] = useState(false);
  useEffect(() => {
    if (!isMac) {
      return;
    }
    let live = true;
    const check = () => {
      Window.IsFullscreen()
        .then((on) => {
          if (live) {
            setFullscreen(on);
          }
        })
        .catch(() => {
          // Not in a Wails window.
        });
    };
    // Entering and leaving full screen resizes the window; the events come
    // earlier, at the start of the animation.
    window.addEventListener("resize", check);
    const offs = [
      Events.On(Events.Types.Mac.WindowWillEnterFullScreen, () => {
        setFullscreen(true);
      }),
      Events.On(Events.Types.Mac.WindowWillExitFullScreen, () => {
        setFullscreen(false);
      }),
    ];
    check();
    return () => {
      live = false;
      window.removeEventListener("resize", check);
      offs.forEach((off) => {
        off();
      });
    };
  }, []);
  return fullscreen;
}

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
