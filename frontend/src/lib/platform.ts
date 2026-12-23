/** The platform the app runs on, and the names its file manager and trash go by there. */

export const isWindows = navigator.userAgent.includes("Windows");
export const isMac = navigator.userAgent.includes("Mac");

/** What the trash is called: "Recycle Bin" on Windows. */
export const trashName = isWindows ? "Recycle Bin" : "Trash";

/** The label of the action that shows an item in the file manager. */
export const revealLabel = isMac ? "Show in Finder" : isWindows ? "Show in Explorer" : "Show in Files";
