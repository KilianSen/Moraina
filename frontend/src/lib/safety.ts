import { Safety } from "./api";

/** Chip colors and wording per safety level, shared by the tree and the Cleanup tab. */
export const SAFETY: Record<Safety, { label: string; hint: string; chip: string }> = {
  [Safety.Safe]: {
    label: "Safe",
    hint: "Regenerated automatically",
    chip: "bg-emerald-500/15 text-emerald-700 dark:bg-emerald-400/15 dark:text-emerald-300",
  },
  [Safety.Rebuildable]: {
    label: "Rebuildable",
    hint: "Needs a reinstall or rebuild",
    chip: "bg-amber-500/15 text-amber-700 dark:bg-amber-400/15 dark:text-amber-300",
  },
  [Safety.Review]: {
    label: "Review",
    hint: "May be personal data: look before deleting",
    chip: "bg-rose-500/15 text-rose-700 dark:bg-rose-400/15 dark:text-rose-300",
  },
  [Safety.$zero]: { label: "", hint: "", chip: "" },
};
