import { useEffect, useRef, useState } from "react";
import { motion } from "motion/react";
import { ChevronUp, EyeOff, type LucideIcon, RefreshCw, Settings } from "lucide-react";
import { LiveState, type LiveStatus } from "../lib/api";
import { POPOVER_TRANSITION } from "../lib/motion";

interface Action {
  icon: LucideIcon;
  label: string;
  hint: string;
  run: () => void;
}

/**
 * The live refresh state in the status bar: a dot and a word, with the
 * details (why it is unavailable, when the tree last changed) as a tooltip.
 * Nothing while there is nothing to keep up to date. When there is something
 * to do about it, it is a pill with a chevron that opens a menu: while the
 * folder is watched, stop watching (the watch holds the folder open, which
 * keeps a USB drive from being ejected and the folder from being renamed);
 * while live refresh is off, turn it on in Settings; once stopped or
 * unavailable, rescan.
 */
export function LiveIndicator({
  live,
  onStopWatching,
  onOpenSettings,
  onRescan,
}: {
  live: LiveStatus | null;
  onStopWatching?: () => void;
  /** Opens Settings › Scanning, where live refresh is turned on. */
  onOpenSettings?: () => void;
  /** Scans the folder again, which watches it again. */
  onRescan?: () => void;
}) {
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
  const actions: Action[] = [];
  const stop: Action | null = onStopWatching
    ? {
        icon: EyeOff,
        label: "Stop watching",
        hint: "Lets go of the folder, so its drive can be ejected or the folder renamed. Rescan to watch again.",
        run: onStopWatching,
      }
    : null;
  switch (live.state) {
    case LiveState.LiveOn:
      dot = "bg-emerald-500";
      if (stop) {
        actions.push(stop);
      }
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
      if (stop) {
        actions.push(stop);
      }
      title = "Setting up live refresh…";
      break;
    case LiveState.LiveOff:
      dot = "border border-fg-subtle bg-transparent";
      label = "Live off";
      title = "Live refresh is off (Settings › Scanning). Rescan to see changes on disk.";
      if (onOpenSettings) {
        actions.push({
          icon: Settings,
          label: "Turn on live refresh…",
          hint: "Opens Settings › Scanning. Changes on disk then show up without scanning again.",
          run: onOpenSettings,
        });
      }
      if (onRescan) {
        actions.push({ icon: RefreshCw, label: "Rescan", hint: "Scans the folder again now.", run: onRescan });
      }
      break;
    case LiveState.LiveStopped:
      dot = "border border-fg-subtle bg-transparent";
      label = "Not watching";
      title = "Watching was stopped: the folder is no longer held open. Rescan to see changes on disk.";
      if (onRescan) {
        actions.push({
          icon: RefreshCw,
          label: "Rescan to resume",
          hint: "Scans the folder again and keeps it up to date from then on.",
          run: onRescan,
        });
      }
      break;
    case LiveState.LiveUnavailable:
      dot = "bg-warn";
      label = "Not live";
      title = `Live refresh is unavailable: ${live.reason ?? "unknown reason"}. Rescan to see changes on disk.`;
      if (onRescan) {
        actions.push({ icon: RefreshCw, label: "Rescan", hint: "Scans the folder again now.", run: onRescan });
      }
      break;
  }
  const content = (
    <>
      <span aria-hidden className={`size-2 rounded-full ${dot}`} />
      {label}
    </>
  );
  if (actions.length === 0) {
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
  const closeMenu = () => {
    setOpen(null);
    ref.current?.querySelector<HTMLButtonElement>("button")?.focus();
  };
  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        className="flex h-5 shrink-0 items-center gap-1.5 rounded-full border border-line pr-1 pl-2 text-[11px] text-fg-muted focus-ring hover:bg-hover hover:text-fg aria-expanded:bg-hover"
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
        <ChevronUp aria-hidden className={`size-3 transition-transform ${open ? "" : "rotate-180"}`} />
      </button>
      {open && (
        <motion.div
          role="menu"
          aria-label="Live refresh"
          initial={{ opacity: 0, y: 4, scale: 0.98 }}
          animate={{ opacity: 1, y: 0, scale: 1 }}
          transition={POPOVER_TRANSITION}
          className="fixed z-30 w-72 origin-bottom-right rounded-xl border border-line/80 bg-raised/88 p-1 text-[12px] shadow-xl backdrop-blur-xl"
          style={open}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.preventDefault();
              closeMenu();
              return;
            }
            if (e.key === "Tab") {
              setOpen(null);
              return;
            }
            const items = [...(ref.current?.querySelectorAll<HTMLButtonElement>("[role='menuitem']") ?? [])];
            const at = items.findIndex((b) => b === document.activeElement);
            const next =
              e.key === "ArrowDown"
                ? items[(at + 1) % items.length]
                : e.key === "ArrowUp"
                  ? items[(at - 1 + items.length) % items.length]
                  : undefined;
            if (next) {
              e.preventDefault();
              next.focus();
            }
          }}
        >
          {actions.map((a) => {
            const Icon = a.icon;
            return (
              <button
                key={a.label}
                role="menuitem"
                className="flex w-full items-start gap-2 rounded-lg px-2.5 py-1.5 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)]"
                onClick={() => {
                  // Back on the button first: the item goes with the menu, and
                  // a dialog the action opens returns the focus there.
                  closeMenu();
                  a.run();
                }}
              >
                <Icon className="mt-0.5 size-4 shrink-0 text-fg-muted" strokeWidth={1.75} />
                <span>
                  <span className="block font-medium text-fg">{a.label}</span>
                  <span className="block text-fg-muted">{a.hint}</span>
                </span>
              </button>
            );
          })}
        </motion.div>
      )}
    </div>
  );
}
