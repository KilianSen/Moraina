import { useEffect, useRef } from "react";
import { CircleCheck } from "lucide-react";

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
      <div
        role="status"
        className="pointer-events-auto flex max-w-xl items-center gap-2 rounded-lg border border-line bg-raised px-3.5 py-2 text-[13px] text-fg shadow-[0_8px_28px_rgb(0_0_0/0.16)] dark:shadow-[0_8px_28px_rgb(0_0_0/0.5)]"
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
      </div>
    </div>
  );
}
