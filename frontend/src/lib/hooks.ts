import { useCallback, useEffect, useEffectEvent, useRef, useState, type DependencyList } from "react";

/**
 * Fetches data when deps change, and again when `tick` changes (a running
 * scan produced new data), but at most once per `throttleMs`; a trailing
 * fetch makes sure the last tick is never lost. Out-of-order responses are
 * dropped. Return null from the fetcher to clear the data.
 */
export function useLive<T>(
  fetcher: () => Promise<T> | null,
  deps: DependencyList,
  tick: number,
  throttleMs: number,
): T | undefined {
  const [data, setData] = useState<T>();
  const seq = useRef(0);
  const last = useRef(0);
  const timer = useRef<number | undefined>(undefined);

  const run = useEffectEvent(() => {
    window.clearTimeout(timer.current);
    const my = ++seq.current;
    last.current = Date.now();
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
    );
  });

  useEffect(() => {
    run();
    // The caller lists what the fetcher depends on, like useEffect's deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  useEffect(() => {
    if (tick === 0) {
      return;
    }
    const wait = throttleMs - (Date.now() - last.current);
    window.clearTimeout(timer.current);
    if (wait <= 0) {
      run();
    } else {
      timer.current = window.setTimeout(() => {
        run();
      }, wait);
    }
  }, [tick, throttleMs]);

  useEffect(
    () => () => {
      window.clearTimeout(timer.current);
    },
    [],
  );
  return data;
}

/** useState backed by localStorage. */
export function useStored<T extends string>(key: string, initial: T): [T, (v: T) => void] {
  const [value, setValue] = useState<T>(() => (localStorage.getItem(key) as T | null) ?? initial);
  const set = useCallback(
    (v: T) => {
      localStorage.setItem(key, v);
      setValue(v);
    },
    [key],
  );
  return [value, set];
}

/** Tracks the system color scheme. */
export function useDarkMode(): boolean {
  const query = "(prefers-color-scheme: dark)";
  const [dark, setDark] = useState(() => window.matchMedia(query).matches);
  useEffect(() => {
    const mq = window.matchMedia(query);
    const on = () => {
      setDark(mq.matches);
    };
    mq.addEventListener("change", on);
    return () => {
      mq.removeEventListener("change", on);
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
