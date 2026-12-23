import { LiveState, type LiveStatus } from "../lib/api";

/**
 * The live refresh state in the status bar: a dot and a word, with the
 * details (why it is unavailable, when the tree last changed) as a tooltip.
 * Nothing while there is nothing to keep up to date.
 */
export function LiveIndicator({ live }: { live: LiveStatus | null }) {
  if (!live || live.state === LiveState.LiveNone) {
    return null;
  }
  let dot = "bg-fg-subtle";
  let label = "Live";
  let title = "";
  switch (live.state) {
    case LiveState.LiveOn:
      dot = "bg-emerald-500";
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
      title = "Setting up live refresh…";
      break;
    case LiveState.LiveOff:
      dot = "border border-fg-subtle bg-transparent";
      label = "Live off";
      title = "Live refresh is off (Settings › Scanning). Rescan to see changes on disk.";
      break;
    case LiveState.LiveUnavailable:
      dot = "bg-warn";
      label = "Not live";
      title = `Live refresh is unavailable: ${live.reason ?? "unknown reason"}. Rescan to see changes on disk.`;
      break;
  }
  return (
    <span
      className="flex shrink-0 cursor-default items-center gap-1.5 text-[11px] text-fg-muted"
      title={title}
      aria-label={title}
      role="status"
    >
      <span aria-hidden className={`size-2 rounded-full ${dot}`} />
      {label}
    </span>
  );
}
