import { useEffect, useRef, useState } from "react";
import { motion } from "motion/react";
import { CircleCheck } from "lucide-react";
import { SPRING_SHEET } from "../lib/motion";
import { isMac, withMod } from "../lib/platform";
import { announceNote } from "../lib/notes";

/** How long a note stays, in ms. */
const SHOWN = 4000;
/** How long a note with an action (Undo) stays: time to get to it. */
const SHOWN_ACTION = 10_000;

/**
 * A short note at the bottom of the window that goes by itself (and on a
 * click): that something was done. Screen readers read it from the app's
 * always-mounted live region (NoteAnnouncer), not from the note itself. It
 * stays while the mouse or the focus is on it; its action (an Undo) also runs
 * on Ctrl+Z (Cmd+Z), so the keyboard gets to it in time. Give each note its
 * own React key: a note shown again with the same text then stays as long.
 */
export function Toast({
  message,
  onDone,
  action,
}: {
  message: string;
  onDone: () => void;
  /** A button after the message, e.g. Undo. */
  action?: { label: string; onClick: () => void };
}) {
  const done = useRef(onDone);
  const act = useRef(action);
  useEffect(() => {
    done.current = onDone;
    act.current = action;
  });
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  // Where the focus came from when it moved into the note: back there once
  // the action ran (the note, and the focus with it, is then gone).
  const cameFrom = useRef<HTMLElement | null>(null);
  const hasAction = !!action;
  useEffect(() => {
    announceNote(message);
  }, [message]);
  useEffect(() => {
    if (hovered || focused) {
      return;
    }
    const t = setTimeout(
      () => {
        done.current();
      },
      hasAction ? SHOWN_ACTION : SHOWN,
    );
    return () => {
      clearTimeout(t);
    };
  }, [message, hasAction, hovered, focused]);

  const runAction = () => {
    const back = cameFrom.current;
    act.current?.onClick();
    done.current();
    if (back?.isConnected) {
      back.focus();
    }
  };
  const run = useRef(runAction);
  useEffect(() => {
    run.current = runAction;
  });
  useEffect(() => {
    if (!hasAction) {
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      const mod = isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
      if (!mod || e.altKey || e.shiftKey || e.key.toLowerCase() !== "z" || e.defaultPrevented) {
        return;
      }
      const target = e.target instanceof HTMLElement ? e.target : null;
      if (target?.closest("input, textarea, select, [contenteditable='true']")) {
        return; // the field's own undo
      }
      if (document.querySelector('[aria-modal="true"]')) {
        return;
      }
      e.preventDefault();
      run.current();
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
    };
  }, [hasAction]);

  return (
    <div className="pointer-events-none fixed inset-x-0 bottom-12 z-40 flex justify-center px-4">
      <motion.div
        role="group"
        aria-label="Note"
        initial={{ opacity: 0, y: 12, scale: 0.96 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        exit={{ opacity: 0, y: 8, scale: 0.97 }}
        transition={SPRING_SHEET}
        className="pointer-events-auto flex max-w-xl items-center gap-2 rounded-2xl border border-line/80 bg-raised/88 px-4 py-2 text-[13px] text-fg shadow-[0_12px_36px_rgb(0_0_0/0.2)] backdrop-blur-xl dark:shadow-[0_12px_36px_rgb(0_0_0/0.55)]"
        onClick={() => {
          done.current();
        }}
        onMouseEnter={() => {
          setHovered(true);
        }}
        onMouseLeave={() => {
          setHovered(false);
        }}
        onFocus={(e) => {
          if (!focused) {
            const from = e.relatedTarget;
            cameFrom.current = from instanceof HTMLElement && !e.currentTarget.contains(from) ? from : null;
          }
          setFocused(true);
        }}
        onBlur={(e) => {
          if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) {
            setFocused(false);
          }
        }}
      >
        <CircleCheck className="size-4 shrink-0 text-accent-text" strokeWidth={1.75} />
        <span className="min-w-0 [overflow-wrap:anywhere]">{message}</span>
        {action && (
          <button
            className="ml-1 shrink-0 rounded-md px-2 py-0.5 font-medium text-accent-text focus-ring hover:bg-hover"
            title={`${action.label} (${withMod("Z")})`}
            aria-keyshortcuts={isMac ? "Meta+Z" : "Control+Z"}
            onClick={(e) => {
              e.stopPropagation();
              runAction();
            }}
          >
            {action.label}
          </button>
        )}
      </motion.div>
    </div>
  );
}
