import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { Disk, type Mode } from "./api";
import { SettingsChanged } from "../../bindings/events";
import {
  Density,
  ElevationOffer,
  type Settings,
  SizeMode,
  Theme,
  TreemapColoring,
  Units,
} from "../../bindings/diskvis/internal/settings/models";
import { type Units as ByteUnits, setUnits } from "./format";
import { errorText } from "./errors";

export { Density, ElevationOffer, type Settings, SizeMode, Theme, TreemapColoring, Units };

/** Where the chosen theme is kept for the first paint (read in index.html). */
const THEME_KEY = "diskvis.theme";

export const modeOf = (s: Settings | null): Mode => (s?.display.sizeMode === SizeMode.SizeOnDisk ? "alloc" : "size");

/** The units byte counts are shown in (binary until the settings are loaded). */
export const unitsOf = (s: Settings | null): ByteUnits =>
  s?.display.units === Units.UnitsDecimal ? "decimal" : "binary";

/** A change to the settings: the new value made from the current one. */
export type SettingsUpdate = (s: Settings) => Settings;

export interface SettingsState {
  /** null until loaded. Changes show here at once. */
  settings: Settings | null;
  /**
   * The settings as the backend last confirmed them. Queries whose answer
   * depends on a setting (hidden items, ignored matches) refetch when this
   * changes: refetching on `settings` could ask before the backend knows.
   */
  stored: Settings | null;
  /** Applies a change at once, then saves it; resolves with what was stored (normalized). */
  update: (change: SettingsUpdate) => Promise<Settings | null>;
  reset: () => Promise<Settings | null>;
  /** The last error loading or saving the settings, or null. */
  error: string | null;
  /** Loads the settings again (after loading them failed). */
  reload: () => Promise<void>;
}

/**
 * The settings, loaded from the backend and kept in step with it. Changes
 * are shown at once and saved in the background; the stored (normalized)
 * value replaces them when it arrives, unless a newer change is pending. A
 * change that could not be saved is undone: the stored value is shown again.
 * Also applies what the whole page depends on: the theme and the units.
 */
export function useSettingsState(): SettingsState {
  const [settings, setSettings] = useState<Settings | null>(null);
  const [storedState, setStoredState] = useState<Settings | null>(null);
  const [error, setError] = useState<string | null>(null);
  const latest = useRef<Settings | null>(null);
  // The stored value, for undoing a change that could not be saved.
  const storedRef = useRef<Settings | null>(null);
  const setStored = useCallback((s: Settings) => {
    storedRef.current = s;
    setStoredState(s);
  }, []);
  const seq = useRef(0);
  const pending = useRef(0);

  const accept = useCallback((s: Settings) => {
    latest.current = s;
    setSettings(s);
  }, []);

  const reload = useCallback(
    () =>
      Disk.GetSettings().then(
        (s) => {
          accept(s);
          setStored(s);
          setError(null);
        },
        (e: unknown) => {
          setError(errorText(e));
        },
      ),
    [accept, setStored],
  );

  useEffect(() => {
    void reload();
    return Events.On(SettingsChanged, (ev) => {
      setStored(ev.data);
      // Our own saves are answered directly; this catches the others.
      if (pending.current === 0) {
        accept(ev.data);
      }
    });
  }, [accept, setStored, reload]);

  const save = useCallback(
    (call: () => Promise<Settings>) => {
      const my = ++seq.current;
      pending.current++;
      return call()
        .then(
          (s) => {
            setStored(s);
            if (my === seq.current) {
              accept(s);
            }
            setError(null);
            return s;
          },
          (e: unknown) => {
            setError(errorText(e));
            // Not saved: show what is stored, unless a newer change is on its way.
            if (my === seq.current && storedRef.current) {
              accept(storedRef.current);
            }
            return null;
          },
        )
        .finally(() => {
          pending.current--;
        });
    },
    [accept, setStored],
  );

  const update = useCallback(
    (change: SettingsUpdate) => {
      const cur = latest.current;
      if (!cur) {
        return Promise.resolve(null);
      }
      const next = change(cur);
      accept(next);
      return save(() => Disk.SetSettings(next));
    },
    [accept, save],
  );

  const reset = useCallback(() => save(() => Disk.ResetSettings()), [save]);

  const theme = settings?.display.theme;
  useEffect(() => {
    return theme ? applyTheme(theme) : undefined;
  }, [theme]);

  // Set during render: the children format with the new units in the same render.
  setUnits(unitsOf(settings));

  return { settings, stored: storedState, update, reset, error, reload };
}

/** Puts the theme on the page and the native window, following the system for "system". */
function applyTheme(theme: Theme): () => void {
  try {
    localStorage.setItem(THEME_KEY, theme);
  } catch {
    // Only the first paint of the next start suffers.
  }
  const mq = window.matchMedia("(prefers-color-scheme: dark)");
  const apply = () => {
    const dark = theme === Theme.ThemeDark || (theme !== Theme.ThemeLight && mq.matches);
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    Disk.SetWindowDark(dark).catch(() => {
      // Not in a Wails window.
    });
  };
  apply();
  mq.addEventListener("change", apply);
  return () => {
    mq.removeEventListener("change", apply);
  };
}
