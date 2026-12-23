/**
 * Names and paths come from the disk, and a file name can hold characters
 * that change how text around them is drawn: bidirectional overrides
 * (U+202E turns "invoice\u202Efdp.exe" into what reads as "invoiceexe.pdf"),
 * isolates, direction marks, and control characters (a newline in a name).
 * <bdi> keeps them from leaking into the text around a name, but not from
 * reordering the name itself. Everything that shows a name or a path from
 * the disk shows these characters as visible markers instead: ⟨U+202E⟩.
 */

// C0 and C1 controls, DEL, the Arabic letter mark, LRM and RLM, the line
// and paragraph separators, the embeddings and overrides (LRE, RLE, PDF,
// LRO, RLO) and the isolates (LRI, RLI, FSI, PDI).
// eslint-disable-next-line no-control-regex
const HIDDEN = /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069]/g;
// eslint-disable-next-line no-control-regex
const HAS_HIDDEN = /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069]/;

/** The marker shown for a character that would otherwise be invisible or reorder text. */
export function codeMarker(c: string): string {
  return `⟨U+${(c.codePointAt(0) ?? 0).toString(16).toUpperCase().padStart(4, "0")}⟩`;
}

/** Whether s holds characters displayName replaces. */
export function hasHiddenChars(s: string): boolean {
  return HAS_HIDDEN.test(s);
}

/**
 * A name or path as plain text to show (a tooltip, the window title, canvas
 * text, a message): its invisible and reordering characters as markers.
 */
export function displayName(s: string): string {
  return hasHiddenChars(s) ? s.replace(HIDDEN, codeMarker) : s;
}

/** A piece of a name: plain text, or a marker for one hidden character. */
export interface NamePart {
  text: string;
  marker: boolean;
}

/** Splits a name into plain text and markers, for styling the markers. */
export function displayParts(s: string): NamePart[] {
  if (!hasHiddenChars(s)) {
    return [{ text: s, marker: false }];
  }
  const parts: NamePart[] = [];
  let last = 0;
  for (const m of s.matchAll(HIDDEN)) {
    if (m.index > last) {
      parts.push({ text: s.slice(last, m.index), marker: false });
    }
    parts.push({ text: codeMarker(m[0]), marker: true });
    last = m.index + m[0].length;
  }
  if (last < s.length) {
    parts.push({ text: s.slice(last), marker: false });
  }
  return parts;
}
