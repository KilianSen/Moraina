import { useEffect, useRef, useState } from "react";
import { EyeOff } from "lucide-react";
import { LiveState, type LiveStatus } from "../lib/api";

/**
 * The live refresh state in the status bar: a dot and a word, with the
 * details (why it is unavailable, when the tree last changed) as a tooltip.
 * Nothing while there is nothing to keep up to date. While the folder is
 * watched, a click offers to stop watching: the watch holds the folder open,
 * which keeps a USB drive from being ejected and the folder from being
 * renamed.
 */
export function LiveIndicator({ live, onStopWatching }: { live: LiveStatus | null; onStopWatching?: () => void }) {
  // Where the menu opens: above the button, fixed, since the status bar clips.
  const [open, setOpen] = useState<{ right: number; bottom: number } | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) {
      return;
    }
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) {
        setOpen(null);
      }
    };
    window.addEventListener("mousedown", close);
    ref.current?.querySelector<HTMLButtonElement>("[role='menuitem']")?.focus();
    return () => {
      window.removeEventListener("mousedown", close);
    };
  }, [open]);

  if (!live || live.state === LiveState.LiveNone) {
    return null;
  }
  let dot = "bg-fg-subtle";
  let label = "Live";
  let title = "";
  let watching = false;
  switch (live.state) {
    case LiveState.LiveOn:
      dot = "bg-emerald-500";
      watching = true;
      title = "Live: changes on disk show up within seconds, without scanning again.";
      if (live.changed) {
        title += ` Last change ${new Date(live.changed).toLocaleTimeString()}.`;
      }
      if (live.reason) {
        title += ` ${live.reason}`;
      }
      break;
    case LiveState.LiveStarting:
      dot = "bg-fg-subtle animate-pulse";
      watching = true;
      title = "Setting up live refresh…";
      break;
    case LiveState.LiveOff:
      dot = "border border-fg-subtle bg-transparent";
      label = "Live off";
      title = "Live refresh is off (Settings › Scanning). Rescan to see changes on disk.";
      break;
    case LiveState.LiveStopped:
      dot = "border border-fg-subtle bg-transparent";
      label = "Not watching";
      title = "Watching was stopped: the folder is no longer held open. Rescan to see changes on disk.";
      break;
    case LiveState.LiveUnavailable:
      dot = "bg-warn";
      label = "Not live";
      title = `Live refresh is unavailable: ${live.reason ?? "unknown reason"}. Rescan to see changes on disk.`;
      break;
  }
  const content = (
    <>
      <span aria-hidden className={`size-2 rounded-full ${dot}`} />
      {label}
    </>
  );
  if (!watching || !onStopWatching) {
    return (
      <span
        className="flex shrink-0 cursor-default items-center gap-1.5 text-[11px] text-fg-muted"
        title={title}
        aria-label={title}
        role="status"
      >
        {content}
      </span>
    );
  }
  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        className="flex shrink-0 items-center gap-1.5 rounded px-1 text-[11px] text-fg-muted focus-ring hover:bg-hover hover:text-fg"
        title={title}
        aria-label={title}
        aria-haspopup="menu"
        aria-expanded={!!open}
        onClick={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          setOpen(open ? null : { right: window.innerWidth - r.right, bottom: window.innerHeight - r.top + 4 });
        }}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            setOpen(null);
          }
        }}
      >
        {content}
      </button>
      {open && (
        <div
          role="menu"
          className="fixed z-30 w-72 rounded-lg border border-line bg-raised p-1 text-[12px] shadow-xl"
          style={open}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              setOpen(null);
              ref.current?.querySelector<HTMLButtonElement>("button")?.focus();
            }
          }}
        >
          <button
            role="menuitem"
            className="flex w-full items-start gap-2 rounded-md px-2.5 py-1.5 text-left outline-none hover:bg-hover focus-visible:bg-hover"
            onClick={() => {
              setOpen(null);
              onStopWatching();
            }}
          >
            <EyeOff className="mt-0.5 size-4 shrink-0 text-fg-muted" strokeWidth={1.75} />
            <span>
              <span className="block font-medium text-fg">Stop watching</span>
              <span className="block text-fg-muted">
                Lets go of the folder, so its drive can be ejected or the folder renamed. Rescan to watch again.
              </span>
            </span>
          </button>
        </div>
      )}
    </div>
  );
}
