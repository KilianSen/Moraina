import { CircleCheck, CircleHelp, OctagonAlert, TriangleAlert } from "lucide-react";
import type { VerdictKey } from "./health";

/**
 * The look of each drive health verdict, shared by Drive health
 * (DriveHealth.tsx) and the drive lists' health marks (HealthMark.tsx):
 * chip colors, its icon, the edge of its panel, its text color.
 */
export const VERDICT_STYLE: Record<
  VerdictKey,
  { chip: string; panel: string; text: string; Icon: typeof CircleCheck }
> = {
  good: {
    chip: "border-emerald-600/30 bg-emerald-600/10 text-emerald-800 dark:text-emerald-300",
    panel: "border-emerald-600/30 bg-emerald-600/5",
    text: "text-emerald-800 dark:text-emerald-300",
    Icon: CircleCheck,
  },
  watch: {
    chip: "border-warn/40 bg-warn/10 text-warn-text",
    panel: "border-warn/40 bg-warn/5",
    text: "text-warn-text",
    Icon: TriangleAlert,
  },
  replace: {
    chip: "border-danger/40 bg-danger/10 text-danger-text",
    panel: "border-danger/40 bg-danger/5",
    text: "text-danger-text",
    Icon: OctagonAlert,
  },
  unknown: {
    chip: "border-line-strong bg-sunken text-fg-muted",
    panel: "border-line-strong bg-sunken/60",
    text: "text-fg-muted",
    Icon: CircleHelp,
  },
};
