import { useState } from "react";

/**
 * What a long run announces: its label when it starts or changes phase, then
 * every quarter. Progress events come every 250 ms; reading each one would
 * drown out everything else a screen reader has to say.
 */
function progressMilestone(label: string, frac: number | null): string {
  if (frac === null || !Number.isFinite(frac) || frac <= 0) {
    return `${label}…`;
  }
  const quarter = Math.min(3, Math.floor(frac * 4));
  return quarter === 0 ? `${label}…` : `${label}: ${quarter * 25}%`;
}

/**
 * A polite live region for a long run (disk map, duplicates), mounted before
 * the run starts so its first message is read. It holds only milestones
 * (progressMilestone), and `done` once a run it saw has ended. The visible
 * progress text stays out of it.
 */
export function ProgressAnnouncer({
  running,
  label,
  frac,
  done,
}: {
  running: boolean;
  label: string;
  frac: number | null;
  done: string;
}) {
  // Whether a run was seen: an idle view announces nothing.
  const [ran, setRan] = useState(running);
  if (running && !ran) {
    setRan(true);
  }
  const text = running ? progressMilestone(label, frac) : ran ? done : "";
  return (
    <div className="sr-only" role="status" aria-atomic="true">
      {text}
    </div>
  );
}
