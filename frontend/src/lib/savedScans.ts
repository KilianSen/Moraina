import type { RecentScan } from "./api";
import { formatBytes, formatCount } from "./format";
import { formatTaken } from "./snapshots";
import { displayName } from "./display";

/** One line about a saved scan: how big, where it was made. */
export function savedDetail(s: RecentScan) {
  const parts = [formatBytes(s.bytes), `${formatCount(s.files)} files`];
  if (s.remote) {
    parts.push(s.host ? `made on ${s.host}` : "made on another computer");
  }
  if (s.cancelled) {
    parts.push("stopped early");
  }
  return parts.join(" · ");
}

export function savedHint(s: RecentScan) {
  return `${displayName(s.path)}\nA saved scan from ${formatTaken(s.takenAt)}: opens instantly, as it was then, without scanning again. Rescan to see what changed since.`;
}
