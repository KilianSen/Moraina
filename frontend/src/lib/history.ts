import { useEffect, useState } from "react";
import { Integration, type Sample } from "./api";

/** How many days the sparklines on the drive cards cover. */
export const SPARK_DAYS = 30;

/**
 * The free space history of every drive over the last `days`, by path, at
 * most `points` samples each. Refetched when `refresh` changes.
 */
export function useHistories(days: number, points: number, refresh: unknown): Map<string, Sample[]> {
  const [map, setMap] = useState<Map<string, Sample[]>>(() => new Map());
  useEffect(() => {
    let live = true;
    Integration.HistoryAll(days, points)
      .then((all) => {
        if (live) {
          setMap(new Map((all ?? []).map((s) => [s.path, s.samples ?? []])));
        }
      })
      .catch(console.error);
    return () => {
      live = false;
    };
  }, [days, points, refresh]);
  return map;
}
