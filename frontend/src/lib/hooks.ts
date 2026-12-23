import { useCallback, useEffect, useEffectEvent, useRef, useState, type DependencyList } from "react";

/**
 * Fetches data when deps change, and again when `tick` changes (a running
 * scan produced new data), at most once per `throttleMs` after the previous
 * fetch finished; a trailing fetch makes sure the last tick is never lost.
 * The throttle adapts to slow queries: after a fetch that took d ms, the next
 * tick waits at least 3·d, so a query that takes seconds (a regex search,
 * the insights of a big tree) does not run back to back while a scan or a
 * live refresh keeps ticking.
 *
 * A tick never starts a fetch while one is running: it marks the data dirty
 * and the fetch runs when the current one completes, so slow queries neither
 * pile up nor starve each other. A deps change always fetches at once and
 * drops older responses. Return null from the fetcher to clear the data.
 *
 * When `reset` changes (a new scan), the data is cleared synchronously: node
 * ids are reused across scans, so old data must never be shown, or clicked,
 * against the new tree.
 *
 * While `paused` (a tab in the background), nothing is fetched: the data
 * shown last stays, and a fetch missed meanwhile runs once it resumes.
 */
/** After a slow fetch, ticks wait this many times as long as it took. */
const SLOW_FACTOR = 3;

export function useLive<T>(
  fetcher: () => Promise<T> | null,
  deps: DependencyList,
  tick: number,
  throttleMs: number,
  reset?: unknown,
  paused = false,
): T | undefined {
  const [data, setData] = useState<T>();
  const [lastReset, setLastReset] = useState(reset);
  if (!Object.is(reset, lastReset)) {
    setLastReset(reset);
    setData(undefined);
  }
  const seq = useRef(0);
  const inFlight = useRef(false);
  const dirty = useRef(false);
  const last = useRef(0);
  // How long the last completed fetch took, in ms.
  const took = useRef(0);
  const timer = useRef<number | undefined>(undefined);
  // Bumped when a fetch completes with a tick pending, to schedule it.
  const [settled, setSettled] = useState(0);
  // A fetch was due while paused.
  const missed = useRef(false);

  const fetchNow = useEffectEvent(() => {
    window.clearTimeout(timer.current);
    timer.current = undefined;
    dirty.current = false;
    if (paused) {
      missed.current = true;
      seq.current++; // a response still on its way is outdated too
      inFlight.current = false;
      return;
    }
    const my = ++seq.current;
    inFlight.current = true;
    const started = Date.now();
    // A null fetcher clears the data, through the same async path.
    const p: Promise<T | undefined> = fetcher() ?? Promise.resolve(undefined);
    p.then(
      (d) => {
        if (my === seq.current) {
          setData(d);
        }
      },
      (e: unknown) => {
        console.error(e);
      },
    ).finally(() => {
      if (my !== seq.current) {
        return; // superseded: the newer fetch owns the state
      }
      inFlight.current = false;
      last.current = Date.now();
      took.current = last.current - started;
      if (dirty.current) {
        setSettled((n) => n + 1);
      }
    });
  });

  // Runs a fetch for a tick, respecting the throttle and a running fetch.
  const schedule = useEffectEvent(() => {
    if (inFlight.current) {
      dirty.current = true;
      return;
    }
    const wait = Math.max(throttleMs, SLOW_FACTOR * took.current) - (Date.now() - last.current);
    if (wait <= 0) {
      fetchNow();
    } else {
      timer.current ??= window.setTimeout(() => {
        timer.current = undefined;
        fetchNow();
      }, wait);
    }
  });

  useEffect(() => {
    fetchNow();
    // The caller lists what the fetcher depends on, like useEffect's deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  useEffect(() => {
    if (tick !== 0 || settled !== 0) {
      schedule();
    }
  }, [tick, settled]);

  useEffect(() => {
    if (!paused && missed.current) {
      missed.current = false;
      fetchNow();
    }
  }, [paused]);

  useEffect(
    () => () => {
      window.clearTimeout(timer.current);
      seq.current++; // drop responses after unmount
    },
    [],
  );
  return data;
}

function readStored<T extends string>(key: string, allowed: readonly T[], initial: T): T {
  try {
    const v = localStorage.getItem(key);
    return allowed.find((a) => a === v) ?? initial;
  } catch {
    return initial;
  }
}

/** useState backed by localStorage; only values in `allowed` are restored. */
export function useStored<T extends string>(key: string, initial: T, allowed: readonly T[]): [T, (v: T) => void] {
  const [value, setValue] = useState<T>(() => readStored(key, allowed, initial));
  const set = useCallback(
    (v: T) => {
      try {
        localStorage.setItem(key, v);
      } catch (e) {
        console.warn("could not save setting", key, e);
      }
      setValue(v);
    },
    [key],
  );
  return [value, set];
}

/**
 * Follows `value`, but changes at most once per `ms` (leading and trailing):
 * for expensive work driven by something that changes every frame.
 */
export function useThrottled<T>(value: T, ms: number): T {
  const [shown, setShown] = useState(value);
  const last = useRef(0);
  useEffect(() => {
    const wait = ms - (Date.now() - last.current);
    const id = window.setTimeout(
      () => {
        last.current = Date.now();
        setShown(value);
      },
      Math.max(0, wait),
    );
    return () => {
      window.clearTimeout(id);
    };
  }, [value, ms]);
  return shown;
}

/** Tracks window.devicePixelRatio (zoom, moving to another monitor). */
export function useDevicePixelRatio(): number {
  const [dpr, setDpr] = useState(() => window.devicePixelRatio || 1);
  useEffect(() => {
    const mq = window.matchMedia(`(resolution: ${dpr}dppx)`);
    const on = () => {
      setDpr(window.devicePixelRatio || 1);
    };
    mq.addEventListener("change", on);
    return () => {
      mq.removeEventListener("change", on);
    };
  }, [dpr]);
  return dpr;
}

/** Tracks the window's inner width. */
export function useWindowWidth(): number {
  const [width, setWidth] = useState(() => window.innerWidth);
  useEffect(() => {
    const on = () => {
      setWidth(window.innerWidth);
    };
    window.addEventListener("resize", on);
    return () => {
      window.removeEventListener("resize", on);
    };
  }, []);
  return width;
}

const isDarkTheme = () => document.documentElement.dataset.theme === "dark";

/** Tracks the app's theme: the data-theme attribute that lib/settings.ts sets. */
export function useDarkMode(): boolean {
  const [dark, setDark] = useState(isDarkTheme);
  useEffect(() => {
    const observer = new MutationObserver(() => {
      setDark(isDarkTheme());
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    return () => {
      observer.disconnect();
    };
  }, []);
  return dark;
}

/** Observes an element's size. */
export function useSize<E extends HTMLElement>(): [React.RefCallback<E>, { width: number; height: number }] {
  const [size, setSize] = useState({ width: 0, height: 0 });
  const observer = useRef<ResizeObserver | null>(null);
  const ref = useCallback((el: E | null) => {
    observer.current?.disconnect();
    if (!el) {
      return;
    }
    observer.current = new ResizeObserver(([entry]) => {
      if (!entry) {
        return;
      }
      const { width, height } = entry.contentRect;
      setSize((s) => (s.width === width && s.height === height ? s : { width, height }));
    });
    observer.current.observe(el);
  }, []);
  return [ref, size];
}
