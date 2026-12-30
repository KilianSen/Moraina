# Using Moraina

Back to the [README](../README.md). All features: [FEATURES.md](FEATURES.md).
Command-line tool: [CLI.md](CLI.md).

Pick a drive or a folder on the start screen (or drop one on the window,
or use "Scan with Moraina" in the file manager). The tree on the left
fills while the scan runs; the view on the right follows the folder
selected in the tree. Right-click an item (or press the Menu key) for its
actions. Recent and saved scans are listed on the start screen and in the
Scans menu.

## Keyboard shortcuts

On macOS, ⌘ replaces Ctrl (tab switching keeps Ctrl) and ⌥ replaces Alt.
Press `?` in the app for the full list.

| Keys | Does |
| --- | --- |
| Ctrl+K | Command palette |
| Ctrl+T / Ctrl+W | New tab / close the tab |
| Ctrl+Tab, Ctrl+Shift+Tab | Next / previous tab |
| Ctrl+1 … Ctrl+8, Ctrl+9 | Go to that tab, to the last tab |
| Ctrl+, | Settings |
| ? or Ctrl+/ | Keyboard shortcuts |
| Ctrl+F | Search this scan |
| Alt+↑ (⌘↑ on macOS) | Up one level |
| Alt+1 … Alt+9 | Switch the view (Treemap, Largest files, … Search) |
| F6 | Move between the tree and the view |
| ← / → | In the tree: collapse / expand, go to the parent / into the folder |
| Shift+↑↓, Shift+click | Select a range |
| Ctrl+↑↓ (⌥↑↓ on macOS) | Move without changing the selection |
| Space, Ctrl+click | Add or remove the item from the selection |
| Ctrl+A | Select everything in the list |
| Ctrl+O / Ctrl+C | Open the item / copy its path |
| Menu, Shift+F10 | The item's menu |
| Delete (⌘⌫ on macOS) | Move to the Recycle Bin / Trash |
| Ctrl+Z | Undo, while its note is shown |

## Search

A query is a list of terms separated by spaces; an item matches all of them.
A leading `-` negates a term, and values with spaces are quoted
(`path:"Program Files"`).

| Term | Matches |
| --- | --- |
| `report`, `*.iso`, `re:^img_\d+` | Name contains, matches the glob, matches the regular expression |
| `is:file`, `is:folder`, `is:empty`, `is:link`, `is:cloud`, `is:hidden`, `is:error` | Kind and state |
| `type:video`, `ext:iso,img` | A group of extensions (video, image, audio, archive, disk-image, document, code, installer), or listed extensions |
| `size>1GB`, `size:1GB..4GB` | Size in the current mode (binary units) |
| `age>1y`, `age<30d`, `modified<2025-01-01`, `modified:2025` | Age or modification date |
| `rule:node-modules`, `rule:any`, `is:tagged`, `safety:safe` | Matched by a cleanup rule |
| `path:src/lib`, `in:Downloads` | Path below the scanned folder contains the text; inside a folder of that name |
