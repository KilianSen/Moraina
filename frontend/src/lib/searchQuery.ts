/**
 * Editing the search box's query from the filter controls. The query is
 * parsed in one place, the backend (internal/scan/search_query.go); this only
 * finds, replaces and removes terms by their key, so that a control and the
 * text never disagree.
 */

export interface Token {
  text: string;
  start: number;
  end: number;
}

/** Splits a query at spaces outside double quotes, keeping the raw text. */
export function tokens(q: string): Token[] {
  const out: Token[] = [];
  let i = 0;
  while (i < q.length) {
    if (/\s/.test(q.charAt(i))) {
      i++;
      continue;
    }
    const start = i;
    let quoted = false;
    while (i < q.length && (quoted || !/\s/.test(q.charAt(i)))) {
      if (q.charAt(i) === '"') {
        quoted = !quoted;
      }
      i++;
    }
    out.push({ text: q.slice(start, i), start, end: i });
  }
  return out;
}

/** The key of a "key:value" or "key>value" term, lowercase, or "" for a name. */
export function keyOf(text: string): string {
  const m = /^-?([a-z]+)(?::|<|>|=)/i.exec(text);
  return m?.[1]?.toLowerCase() ?? "";
}

/** The kinds of filters the controls set, and the keys each one owns. */
export const FILTER_KEYS = {
  kind: ["is", "kind"],
  type: ["type"],
  size: ["size"],
  modified: ["modified", "mtime", "date", "before", "after", "age", "older", "newer"],
  cleanup: ["rule", "tag", "safety"],
} as const;

export type Filter = keyof typeof FILTER_KEYS;

/** is: values that belong to the kind control (the others, like is:tagged, do not). */
const KIND_VALUES = /^-?(is|kind):(files?|folders?|dirs?|director(y|ies))$/i;
const CLEANUP_IS = /^-?is:(tagged|matched)$/i;

/** Whether a token is owned by the control for `filter`. */
function owns(filter: Filter, text: string): boolean {
  const key = keyOf(text);
  switch (filter) {
    case "kind":
      return KIND_VALUES.test(text);
    case "type":
      return key === "type" && !/^-?type:(files?|folders?|dirs?)$/i.test(text);
    case "cleanup":
      return (FILTER_KEYS.cleanup as readonly string[]).includes(key) || CLEANUP_IS.test(text);
    case "size":
    case "modified":
      return (FILTER_KEYS[filter] as readonly string[]).includes(key);
  }
}

/** The text of the first term the control for `filter` owns, or "". */
export function filterValue(q: string, filter: Filter): string {
  return tokens(q).find((t) => owns(filter, t.text))?.text ?? "";
}

/**
 * Replaces the terms the control for `filter` owns with `term` (or removes
 * them if `term` is ""). A new term goes at the end.
 */
export function setFilter(q: string, filter: Filter, term: string): string {
  const owned = tokens(q).filter((t) => owns(filter, t.text));
  let out = q;
  // Remove from the end, so that earlier offsets stay valid.
  for (const t of [...owned].reverse()) {
    out = `${out.slice(0, t.start)} ${out.slice(t.end)}`;
  }
  if (!term) {
    return normalize(out);
  }
  const first = owned[0];
  if (first) {
    // Put it where the first one was: nothing before it was removed.
    return normalize(`${out.slice(0, first.start)} ${term} ${out.slice(first.start)}`);
  }
  return normalize(out ? `${out} ${term}` : term);
}

/** Removes q[start:end] and the spaces it leaves doubled. */
export function removeRange(q: string, start: number, end: number): string {
  return normalize(q.slice(0, start) + " " + q.slice(end));
}

/** Joins the terms with single spaces, leaving quoted values alone. */
function normalize(q: string): string {
  return tokens(q)
    .map((t) => t.text)
    .join(" ");
}
