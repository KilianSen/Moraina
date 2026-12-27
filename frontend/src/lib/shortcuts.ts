import { altKey, isMac, modKey, trashName } from "./platform";

/** One shortcut: its keys (each a chord, any of them works) and what it does. */
export interface Shortcut {
  keys: string[];
  does: string;
}

/** The shortcuts, by where they work. `mod` is ⌘ on macOS and Ctrl elsewhere. */
export function shortcutGroups(mac = isMac): { title: string; items: Shortcut[] }[] {
  const mod = mac ? "⌘" : modKey;
  const alt = mac ? "⌥" : altKey;
  return [
    {
      title: "Window and tabs",
      items: [
        { keys: [`${mod}K`], does: "Command palette" },
        { keys: [`${mod}T`], does: "New tab" },
        { keys: [`${mod}W`], does: "Close the tab" },
        // Ctrl on macOS too, as in browsers.
        { keys: ["Ctrl+Tab", "Ctrl+PageDown"], does: "Next tab" },
        { keys: ["Ctrl+Shift+Tab", "Ctrl+PageUp"], does: "Previous tab" },
        { keys: [`${mod}1 … ${mod}8`], does: "Go to that tab" },
        { keys: [`${mod}9`], does: "Go to the last tab" },
        { keys: [`${mod},`], does: "Settings" },
        { keys: ["?", `${mod}/`], does: "These keyboard shortcuts" },
      ],
    },
    {
      title: "In a scan",
      items: [
        { keys: [`${mod}F`], does: "Search this scan" },
        { keys: ["Enter", "↓"], does: "From the search box: go to the results" },
        { keys: ["Esc"], does: "In the search box: clear it, then leave it" },
        { keys: [mac ? "⌘↑" : `${alt}↑`], does: "Up one level" },
        { keys: [`${alt}1 … ${alt}9`], does: "Switch the view (Treemap, Largest files, … Search)" },
        { keys: ["F6"], does: "Move between the tree and the view" },
        { keys: ["←", "→"], does: "On the divider: make the panes narrower or wider; on the view tabs: switch view" },
      ],
    },
    {
      title: "Tree and lists",
      items: [
        { keys: ["↑", "↓"], does: "Previous or next item" },
        { keys: ["PageUp", "PageDown"], does: "A page up or down" },
        { keys: ["Home", "End"], does: "First or last item" },
        { keys: ["→"], does: "In the tree: expand the folder, then go into it" },
        { keys: ["←"], does: "In the tree: collapse the folder, or go to its parent" },
        { keys: ["Enter"], does: "In the tree: expand or collapse the folder" },
      ],
    },
    {
      title: "Selecting",
      items: [
        { keys: ["Shift+↑", "Shift+↓", "Shift+click"], does: "Select a range" },
        // Option on macOS: ⌘↑ is up one level there, as in Finder.
        { keys: mac ? ["⌥↑", "⌥↓"] : [`${mod}↑`, `${mod}↓`], does: "Move without changing the selection" },
        { keys: ["Space", `${mod}click`], does: "Add or remove the item" },
        { keys: [`${mod}A`], does: "Select everything in the list" },
        { keys: ["Esc"], does: "Keep only the current item selected" },
      ],
    },
    {
      title: "The selected item",
      items: [
        { keys: [`${mod}O`], does: "Open" },
        { keys: [`${mod}C`], does: "Copy its path" },
        { keys: ["Menu", "Shift+F10"], does: "Its menu (open, show, copy, export…)" },
        { keys: [mac ? "⌘⌫" : "Delete"], does: `Move to the ${trashName}` },
        { keys: [`${mod}Z`], does: "Undo, while its note is shown (e.g. after hiding an item)" },
      ],
    },
  ];
}
