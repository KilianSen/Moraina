/** Stacked share bars (File types, Age): which segments to draw and how to name them. */

export interface Segment {
  /** The item's key, or OTHER_SEGMENT for the grouped rest. */
  key: string;
  size: number;
  /** The items a grouped segment stands for (just the key for the others). */
  members: string[];
}

export const OTHER_SEGMENT = "\u0000other";

/**
 * The segments of a stacked bar of items (largest first, or in their own
 * order): items below `minShare` of the total, and `rest` (the size of items
 * not listed), go into one trailing "other" segment, so the bar has no
 * slivers too thin to see or hover. Nothing for an empty total.
 */
export function stackSegments(items: readonly { key: string; size: number }[], rest = 0, minShare = 0.01): Segment[] {
  const total = items.reduce((s, it) => s + Math.max(0, it.size), 0) + Math.max(0, rest);
  if (total <= 0) {
    return [];
  }
  const out: Segment[] = [];
  const other: Segment = { key: OTHER_SEGMENT, size: Math.max(0, rest), members: [] };
  for (const it of items) {
    if (it.size <= 0) {
      continue;
    }
    if (it.size / total < minShare) {
      other.size += it.size;
      other.members.push(it.key);
    } else {
      out.push({ key: it.key, size: it.size, members: [it.key] });
    }
  }
  if (other.size > 0) {
    out.push(other);
  }
  return out;
}

/** A stacked bar's accessible name: "Space by type: mp4 42%, jpg 20%, other 5%" (the first `limit` segments). */
export function stackLabel(
  title: string,
  segments: readonly Segment[],
  name: (key: string) => string,
  limit = 6,
): string {
  const total = segments.reduce((s, seg) => s + seg.size, 0);
  if (total <= 0) {
    return `${title}: empty`;
  }
  const pct = (n: number) => {
    const p = (n / total) * 100;
    return p >= 1 ? `${Math.round(p)}%` : "less than 1%";
  };
  const shown = segments
    .slice(0, limit)
    .map((s) => `${s.key === OTHER_SEGMENT ? "other" : name(s.key)} ${pct(s.size)}`);
  const more = segments.length - limit;
  return `${title}: ${shown.join(", ")}${more > 0 ? `, and ${more} more` : ""}`;
}
