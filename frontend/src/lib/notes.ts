/**
 * The text of the polite live region for notes (Toast, read from
 * NoteAnnouncer). The region is mounted once, with the app, and stays: a live
 * region that appears together with its text is missed by some screen
 * readers, so a note is put into one that is already there.
 */
let text = "";
const listeners = new Set<() => void>();
let pending: ReturnType<typeof setTimeout> | undefined;

function set(next: string) {
  text = next;
  for (const l of listeners) {
    l();
  }
}

/**
 * Reads `message` out politely. The region is emptied first and filled a
 * moment later, so a note with the same text as the last one is read again.
 */
export function announceNote(message: string) {
  clearTimeout(pending);
  set("");
  pending = setTimeout(() => {
    pending = undefined;
    set(message);
  }, 100);
}

export function subscribeNotes(l: () => void) {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

export const noteText = () => text;
