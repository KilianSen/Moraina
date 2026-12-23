import { type Change, type Mode, sizeOf } from "../lib/api";
import { formatCountDelta, formatDelta, intensityColor } from "../lib/snapshots";

/** The treemap's legend while it is colored by change. */
export function GrowthLegend({ dark, chooser }: { dark: boolean; chooser?: React.ReactNode }) {
  const steps = [-1, -0.3, -0.05, 0, 0.05, 0.3, 1];
  return (
    <div className="flex h-7 shrink-0 items-center gap-2 overflow-hidden border-t border-line bg-canvas px-3 text-[12px] whitespace-nowrap text-fg-muted">
      <span>Shrank</span>
      <span className="flex overflow-hidden rounded-[3px]">
        {steps.map((g) => (
          <span key={g} className="h-3 w-5" style={{ background: intensityColor(g, dark) }} />
        ))}
      </span>
      <span>Grew or new</span>
      <span className="ml-auto hidden xl:inline">Relative to each item's size</span>
      {chooser && <span className="ml-auto flex shrink-0 items-center xl:ml-2">{chooser}</span>}
    </div>
  );
}

/** The change line of a treemap tooltip. */
export function TooltipChange({ change, mode }: { change: Change; mode: Mode }) {
  const delta = sizeOf(change, mode);
  return (
    <div className="tabular mt-0.5 flex items-baseline justify-between text-[12px]">
      <span className={delta > 0 ? "font-medium text-grow" : delta < 0 ? "font-medium text-shrink" : "text-fg-muted"}>
        {change.new ? "New · " : ""}
        {formatDelta(delta)}
      </span>
      <span className="text-fg-muted">{formatCountDelta(change.files)} files</span>
    </div>
  );
}
