import type { Transition } from "motion/react";

/** Crisp Apple HIG spring for sliding pills (Segmented, ViewTabs, Settings nav). */
export const SPRING_PILL: Transition = { type: "spring", stiffness: 540, damping: 38, mass: 0.7 };

/** Snappy spring for dialogs and slide-over sheets. */
export const SPRING_SHEET: Transition = { type: "spring", stiffness: 420, damping: 36, mass: 0.8 };

/** Fast, quiet curve for menus and popovers. */
export const POPOVER_TRANSITION: Transition = { duration: 0.14, ease: [0.2, 0, 0, 1] };

/** Subtle fade/settle for switching views or cards. */
export const PANEL_TRANSITION: Transition = { duration: 0.16, ease: [0.2, 0, 0, 1] };
