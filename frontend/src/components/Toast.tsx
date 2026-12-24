import { useEffect, useRef } from "react";
import { motion } from "motion/react";
import { CircleCheck } from "lucide-react";
import { SPRING_SHEET } from "../lib/motion";

/** How long a note stays, in ms. */
const SHOWN = 4000;

/**
 * A short note at the bottom of the window that goes by itself (and on a
 * click): that something was done. Screen readers announce it politely.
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
  useEffect(() => {
    done.current = onDone;
  });
  useEffect(() => {
    const t = setTimeout(() => {
      done.current();
    }, SHOWN);
    return () => {
      clearTimeout(t);
    };
  }, [message]);
  return (
    <div className="pointer-events-none fixed inset-x-0 bottom-12 z-40 flex justify-center px-4">
      <motion.div
        role="status"
        initial={{ opacity: 0, y: 12, scale: 0.96 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        exit={{ opacity: 0, y: 8, scale: 0.97 }}
        transition={SPRING_SHEET}
        className="pointer-events-auto flex max-w-xl items-center gap-2 rounded-2xl border border-line/80 bg-raised/88 px-4 py-2 text-[13px] text-fg shadow-[0_12px_36px_rgb(0_0_0/0.2)] backdrop-blur-xl dark:shadow-[0_12px_36px_rgb(0_0_0/0.55)]"
        onClick={() => {
          done.current();
        }}
      >
        <CircleCheck className="size-4 shrink-0 text-accent-text" strokeWidth={1.75} />
        <span className="min-w-0 [overflow-wrap:anywhere]">{message}</span>
        {action && (
          <button
            className="ml-1 shrink-0 rounded-md px-2 py-0.5 font-medium text-accent-text focus-ring hover:bg-hover"
            onClick={(e) => {
              e.stopPropagation();
              action.onClick();
              done.current();
            }}
          >
            {action.label}
          </button>
        )}
      </motion.div>
    </div>
  );
}
