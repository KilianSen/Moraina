import { useEffect, useRef, useState } from "react";

/** Reads the owners of nodes by ID (DiskService.Owners); IDs left out have none. */
export type OwnerFetcher = (ids: number[]) => PromiseLike<Partial<Record<`${number}`, string>> | null>;

/** How long the rows on screen must stay put before their owners are read. */
const SETTLE_MS = 120;

const EMPTY: ReadonlyMap<number, string> = new Map();

/**
 * The owners of the nodes `ids` (the rows on screen), read in the background
 * once the rows stop moving and kept for later. An owner that could not be
 * read is "" (shown as a dash); one not read yet is missing. `resetKey`
 * changes when the IDs start naming other nodes (another scan). Nothing is
 * read while `fetch` is undefined (the Owner column is hidden).
 */
export function useOwners(
  fetch: OwnerFetcher | undefined,
  resetKey: unknown,
  ids: readonly number[],
): ReadonlyMap<number, string> {
  // Owners read, for the resetKey they were read for.
  const [state, setState] = useState<{ key: unknown; owners: ReadonlyMap<number, string> }>(() => ({
    key: resetKey,
    owners: new Map(),
  }));
  // Asked for already (answered or on the way), for the resetKey in `key`.
  const asked = useRef<{ key: unknown; ids: Set<number> }>({ key: resetKey, ids: new Set() });
  const current = useRef(resetKey);
  useEffect(() => {
    current.current = resetKey;
  }, [resetKey]);

  const idKey = ids.join(",");
  useEffect(() => {
    if (!fetch) {
      return;
    }
    const key = resetKey;
    const timer = setTimeout(() => {
      if (asked.current.key !== key) {
        asked.current = { key, ids: new Set() };
      }
      const seen = asked.current.ids;
      const want = idKey
        .split(",")
        .filter(Boolean)
        .map(Number)
        .filter((id) => !seen.has(id));
      if (want.length === 0) {
        return;
      }
      want.forEach((id) => seen.add(id));
      Promise.resolve(fetch(want))
        .then((got) => {
          if (current.current !== key) {
            return;
          }
          setState((prev) => {
            const next = new Map(prev.key === key ? prev.owners : undefined);
            for (const id of want) {
              next.set(id, got?.[`${id}`] ?? "");
            }
            return { key, owners: next };
          });
        })
        .catch((e: unknown) => {
          // Ask again next time these rows show.
          want.forEach((id) => seen.delete(id));
          console.error(e);
        });
    }, SETTLE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [fetch, resetKey, idKey]);
  const owners = state.key === resetKey ? state.owners : EMPTY;
  return owners;
}
