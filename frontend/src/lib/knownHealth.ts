import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { type DriveVerdict, Health, HealthChanged } from "./api";

/**
 * The drive health verdicts known so far (HealthService.KnownHealth), for
 * the health marks of the drive lists. Asking never reads a drive (it could
 * wake a sleeping disk): the verdicts come from the readings Drive health,
 * the disk map's badge and the background sampler make anyway, and follow
 * each of them (EventHealth). `limits` is what the verdicts depend on in
 * the settings: when it changes they are asked for again, judged anew.
 * An answer is dropped when a newer one (an event, or a later ask) came
 * first, so a slow ask never puts older verdicts back.
 */
export function useKnownHealth(limits: unknown) {
  const [known, setKnown] = useState<DriveVerdict[]>([]);
  const seq = useRef(0);
  const refresh = useCallback(() => {
    const id = ++seq.current;
    Health.KnownHealth()
      .then((v) => {
        if (id === seq.current) {
          setKnown(v ?? []);
        }
      })
      .catch(console.error);
  }, []);
  const limitsKey = JSON.stringify(limits ?? null);
  useEffect(() => {
    refresh();
  }, [refresh, limitsKey]);
  useEffect(
    () =>
      Events.On(HealthChanged, (ev) => {
        seq.current++;
        setKnown(ev.data ?? []);
      }),
    [],
  );
  return { known, refresh };
}
