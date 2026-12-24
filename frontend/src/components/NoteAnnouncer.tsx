import { useSyncExternalStore } from "react";
import { noteText, subscribeNotes } from "../lib/notes";

/** The always-mounted live region notes (Toast) are read from. Mount it once, in App. */
export function NoteAnnouncer() {
  const current = useSyncExternalStore(subscribeNotes, noteText, noteText);
  return (
    <div className="sr-only" role="status" aria-live="polite" aria-atomic="true">
      {current}
    </div>
  );
}
