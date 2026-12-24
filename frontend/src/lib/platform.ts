/** The platform the app runs on, and the names its file manager, trash and keys go by there. */

export const isWindows = navigator.userAgent.includes("Windows");
export const isMac = navigator.userAgent.includes("Mac");

/** What the trash is called: "Recycle Bin" on Windows. */
export const trashName = isWindows ? "Recycle Bin" : "Trash";

/** The file manager: "Explorer", "Finder", or "the file manager" elsewhere. */
export const fileManagerName = isMac ? "Finder" : isWindows ? "Explorer" : "the file manager";

/** The label of the action that shows an item in the file manager. */
export const revealLabel = isMac ? "Show in Finder" : isWindows ? "Show in Explorer" : "Show in Files";

/** The command key as shortcuts are written: "⌘" on macOS, "Ctrl+" elsewhere. */
export const modKey = isMac ? "⌘" : "Ctrl+";

/** The Alt key as shortcuts are written: "⌥" on macOS, "Alt+" elsewhere. */
export const altKey = isMac ? "⌥" : "Alt+";

/** A shortcut with the command key, "⌘F" or "Ctrl+F". */
export const withMod = (key: string) => `${modKey}${key}`;
