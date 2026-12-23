import { useEffect, useEffectEvent, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { Disk, type LiveChange, type LiveStatus, ScanChanged, ScanLive } from "./api";

const NONE: ReadonlySet<number> = new Set();
/** How long changed rows stay tinted (index.css .live-flash runs as long). */
const FLASH_MS = 1600;

/**
 * Follows live refresh of the scan of `generation` (internal/scan/refresh.go):
 * its status for the status bar, and the rows the last refresh changed, for a
 * short highlight. `onChange` runs after each refresh that changed the tree,
 * with the new totals; the caller refetches its views.
 */
export function useLiveRefresh(
  generation: number,
  done: boolean,
  onChange: (c: LiveChange) => void,
): { live: LiveStatus | null; flash: ReadonlySet<number> } {
  const [live, setLive] = useState<LiveStatus | null>(null);
  // The rows of the last refresh, for the generation they belong to.
  const [flash, setFlash] = useState<{ generation: number; ids: ReadonlySet<number> }>({ generation: 0, ids: NONE });
  const gen = useRef(generation);
  const timer = useRef<number | undefined>(undefined);

  useEffect(() => {
    gen.current = generation;
  }, [generation]);

  const changed = useEffectEvent((c: LiveChange) => {
    const ids = c.changed ?? [];
    if (ids.length > 0) {
      setFlash({ generation: c.generation, ids: new Set(ids) });
      window.clearTimeout(timer.current);
      timer.current = window.setTimeout(() => {
        setFlash({ generation: 0, ids: NONE });
      }, FLASH_MS);
    }
    onChange(c);
  });

  useEffect(() => {
    const offLive = Events.On(ScanLive, (ev) => {
      if (ev.data.generation === gen.current) {
        setLive(ev.data);
      }
    });
    const offChanged = Events.On(ScanChanged, (ev) => {
      if (ev.data.generation === gen.current) {
        changed(ev.data);
      }
    });
    return () => {
      offLive();
      offChanged();
      window.clearTimeout(timer.current);
    };
  }, []);

  // The status may have been emitted before this generation was shown (a
  // small folder finishes before StartScan returns): ask once it is done.
  useEffect(() => {
    if (!generation || !done) {
      return;
    }
    Disk.LiveStatus(generation)
      .then((st) => {
        if (st.generation === gen.current) {
          setLive(st);
        }
      })
      .catch(console.error);
  }, [generation, done]);

  return {
    live: live?.generation === generation ? live : null,
    flash: flash.generation === generation ? flash.ids : NONE,
  };
}
