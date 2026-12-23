/**
 * Choosing which copies of duplicate files to move to the trash. Every
 * helper keeps at least one copy of each group: none ever chooses them all.
 */

/** The parts of a copy (DupFile) the helpers look at. */
export interface Copy {
  id: number;
  path: string;
  mtime: number;
}

export interface CopyGroup {
  files: Copy[] | null;
}

/** The smallest-file choices of the Duplicates tab and the settings, in bytes. */
export const MIN_SIZE_PRESETS: readonly number[] = [1, 64 << 10, 1 << 20, 10 << 20, 100 << 20, 1 << 30];

/** Which copy is kept: the newest, the oldest. Ties go to the first by path. */
export type Keep = "newest" | "oldest";

/** The copy of a group to keep, or undefined for an empty group. */
export function kept(files: readonly Copy[], keep: Keep): Copy | undefined {
  let best: Copy | undefined;
  for (const f of files) {
    if (
      !best ||
      (keep === "newest" ? f.mtime > best.mtime : f.mtime < best.mtime) ||
      (f.mtime === best.mtime && f.path < best.path)
    ) {
      best = f;
    }
  }
  return best;
}

/** The newest and oldest copies, when their times differ (else nothing is marked). */
export function markers(files: readonly Copy[]): { newest?: number; oldest?: number } {
  const n = kept(files, "newest");
  const o = kept(files, "oldest");
  if (!n || !o || n.mtime === o.mtime) {
    return {};
  }
  return { newest: n.id, oldest: o.id };
}

/** The copies to move: all but the one kept. */
export function others(files: readonly Copy[], keep: Keep): number[] {
  const k = kept(files, keep);
  return files.filter((f) => f !== k).map((f) => f.id);
}

/** All but the kept copy of every group. */
export function othersOfAll(groups: readonly CopyGroup[], keep: Keep): number[] {
  return groups.flatMap((g) => others(g.files ?? [], keep));
}

/** The folder a path is in, without the trailing separator. */
export function dirOf(path: string): string {
  const i = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
  if (i < 0) {
    return "";
  }
  // The root keeps its separator: "/", "C:\".
  const root = i === 0 || (i === 2 && path[1] === ":");
  return root ? path.slice(0, i + 1) : path.slice(0, i);
}

/** Whether path is inside folder (at any depth). */
export function inFolder(path: string, folder: string, ignoreCase: boolean): boolean {
  const p = ignoreCase ? path.toLowerCase() : path;
  let d = ignoreCase ? folder.toLowerCase() : folder;
  if (!d.endsWith("/") && !d.endsWith("\\")) {
    d += path.includes("\\") ? "\\" : "/";
  }
  return p.startsWith(d);
}

/**
 * Keeps the copies inside folder: of every group with a copy there, the
 * copies elsewhere are chosen. Groups without a copy there are left alone.
 */
export function othersOutside(groups: readonly CopyGroup[], folder: string, ignoreCase: boolean): number[] {
  return groups.flatMap((g) => {
    const files = g.files ?? [];
    if (!files.some((f) => inFolder(f.path, folder, ignoreCase))) {
      return [];
    }
    return files.filter((f) => !inFolder(f.path, folder, ignoreCase)).map((f) => f.id);
  });
}

/** Whether every copy of the group is chosen. */
export function allChosen(group: CopyGroup, ids: ReadonlySet<number>): boolean {
  const files = group.files ?? [];
  return files.length > 0 && files.every((f) => ids.has(f.id));
}

/**
 * The selection with the group's other copies added and the kept one
 * removed, so that groups can be decided one at a time.
 */
export function chooseInGroup(ids: ReadonlySet<number>, files: readonly Copy[], keep: Keep): number[] {
  const k = kept(files, keep);
  const out = new Set(ids);
  for (const f of files) {
    if (f === k) {
      out.delete(f.id);
    } else {
      out.add(f.id);
    }
  }
  return [...out];
}
