import { Safety } from "./api";

/** Chip colors and wording per safety level, shared by the tree and the Cleanup tab. */
export const SAFETY: Record<Safety, { label: string; hint: string; chip: string }> = {
  [Safety.Safe]: {
    label: "Safe",
    hint: "Regenerated automatically",
    chip: "bg-safe-bg text-safe",
  },
  [Safety.Rebuildable]: {
    label: "Rebuildable",
    hint: "Needs a reinstall or rebuild",
    chip: "bg-rebuild-bg text-rebuild",
  },
  [Safety.Review]: {
    label: "Review",
    hint: "May be personal data: look before deleting",
    chip: "bg-review-bg text-review",
  },
  [Safety.$zero]: { label: "", hint: "", chip: "" },
};
