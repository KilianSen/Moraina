# Features

Back to the [README](../README.md).

## Why Moraina

- **Fast.** Folders are read in parallel with each platform's native
  listing call (`GetFileInformationByHandleEx` on Windows). Run as
  administrator on Windows, a whole NTFS drive is read straight from its
  master file table, which takes seconds instead of minutes. Results show
  while the scan runs.
- **Accurate.** Switch between **Size** and **On disk**: cloud-only files,
  compressed and sparse files and hard links are accounted for, so the
  numbers match what deleting would actually free.
- **Safe.** Nothing is deleted without asking: items go to the Recycle Bin /
  Trash, are checked against the disk first, and system folders are
  protected. Cleanup rules say how safe each match is.
- **One app on every desktop.** A native window with the system web view
  (Wails), a small download, and the same features on Windows, macOS and
  Linux, plus a command-line scanner for servers.

<table>
  <tr>
    <td width="33%"><picture><source media="(prefers-color-scheme: dark)" srcset="screenshots/file-types-dark.png"><img alt="File types" src="screenshots/file-types-light.png"></picture><br><sub>File types</sub></td>
    <td width="33%"><picture><source media="(prefers-color-scheme: dark)" srcset="screenshots/age-dark.png"><img alt="Age of the files" src="screenshots/age-light.png"></picture><br><sub>Age</sub></td>
    <td width="33%"><picture><source media="(prefers-color-scheme: dark)" srcset="screenshots/command-palette-dark.png"><img alt="Command palette" src="screenshots/command-palette-light.png"></picture><br><sub>Command palette</sub></td>
  </tr>
</table>

The screenshots show a generated demo folder; CI retakes them after each
release (see [RELEASING.md](RELEASING.md#screenshots)).

## Scanning

- Parallel scanner with live results; scan a drive, a folder, or drop a
  folder on the window.
- NTFS master file table reading for whole drives when run as administrator
  on Windows (folders are listed, which is faster for them).
- Options for excludes (names, `*.tmp` patterns, paths), following links,
  crossing into other drives and mounts, hidden and system files, and
  skipping cloud-only folders (OneDrive, iCloud) so a scan never downloads
  them.
- **Rescan as administrator** when folders were denied: on Windows Moraina
  relaunches elevated with all your tabs; on macOS it points to the Full
  Disk Access setting; on Linux it suggests a `sudo moraina-cli scan`
  command to run in a terminal.
- **Live refresh**: after a scan, file-system notifications keep the tree up
  to date (new, deleted and growing files) without scanning again
  (ReadDirectoryChangesW, FSEvents, inotify).

## Views

- **Tree** with size bars, percent of parent, file counts and dates, and
  optional columns (right-click the header, or Settings > Display):
  folders, average file size, compression savings, attributes and owner;
  beside it a second view of your choice:
- **Treemap**, coloured by folder, file type or age; **Largest files**;
  **File types**; **Age** (how much space is how old).
- Several scans side by side in **tabs** in the title bar, as in a browser,
  each with its own toolbar; optionally the last session's tabs come back
  when Moraina starts.
- **Search** with a query syntax (`*.iso size>1GB age>1y rule:node-modules`,
  see [USAGE.md](USAGE.md#search)), in the whole scan or only the folder
  shown.
- **Command palette** (Ctrl+K / ⌘K): jump to a drive, a saved scan or any
  action.
- Light and dark themes, dense or roomy rows, binary or decimal units,
  Mica on Windows 11.

## Cleanup and duplicates

- **Cleanup** view: rules for dependency folders (`node_modules`, virtual
  environments), build output, caches, VM disks, temp folders and more,
  each marked *safe*, *rebuildable* or *review*. Add your own rules or turn
  built-in ones off.
- **Patterns** view: duplicated folders, archives next to their extracted
  folder, version folders, large logs, stale projects and tiny-file
  hotspots.
- **Duplicates**: files compared by size, then partial and full SHA-256;
  hard links and cloud files are handled, clones on APFS and ReFS are
  marked. Hashes are kept between sessions (a file is read again once its
  size or times change), and a hard disk is read one file at a time.

## Saved scans, comparison and export

- Finished scans are **saved automatically** (or by hand as `.moraina`
  files) and reopen instantly from the start screen, without scanning again.
  The installer, the macOS app and the Linux packages register the
  `.moraina` file type, so a double-click opens one (in the running window,
  if Moraina is open).
- **Compare** a scan with an earlier one, a saved scan or another tab: the
  tree and treemap show what changed, and **Grew most** lists what grew or
  is new.
- Saved scans are **sealed** with a key that never leaves your computer.
  Only an unchanged file Moraina wrote on this computer may show, open or
  trash the files it names; any other (made elsewhere, edited, or from
  `moraina-cli` on a server) opens for viewing only until you rescan.
- **Export** as HTML (with a treemap), Excel, CSV or text.

## Drives

- **Drive health**: what each physical drive reports about itself (SMART
  for SATA, the NVMe health log): temperature, power-on hours, data
  written, wear, spare blocks, bad sectors and the drive's own verdict. An
  overview gives each drive a verdict (good, watch, replace soon or unknown)
  with the reasons in plain language, and every SMART attribute and NVMe
  field is explained. Read natively where the system allows it without
  administrator rights (NVMe on Windows, sysfs on Linux), otherwise through
  `smartctl` if smartmontools is installed (macOS itself shares only the
  overall SMART verdict). Drives in USB enclosures are read through the
  standard ATA pass-through most USB-to-SATA bridges support, or through
  smartctl for USB-to-NVMe bridges; the member drives of Linux md RAID and
  Windows Storage Spaces are listed and read on their own. The drives are
  read once about 10 seconds after the start (Moraina avoids waking a
  sleeping hard disk), then every 6 hours while the disk history or health
  alerts are on; a disk that can't say whether it is asleep is read only
  while it is in use. The Drives menu and the drive cards of a new tab mark each drive
  (amber for watch, red for replace soon, a quiet check when it is fine; a
  volume on several drives shows the worst), and the Drives button carries
  a dot while any drive needs attention; the marks show what was read.
- **Self-tests and trends**: start, follow and abort a drive's SMART
  self-test; charts of each drive's readings over time with a wear forecast.
- **Disk map**: where the scanned files lie on the volume, cell by cell,
  with fragmented files marked, how fragmented the drive is, its type (SSD
  or hard disk, bus, TRIM) and what the platform's own tools advise
  (`defrag`, `e4defrag`, `xfs_fsr`, TRIM). Moraina never moves data itself.
  Windows and Linux (macOS offers no way to ask where files lie).
- **Disk history and alerts** (optional): free space over time per drive,
  low-space notifications, drive health history with a rough estimate of a
  drive's remaining life, and a notification when a drive gets worse (with
  temperature and wear limits of your own).

## Working with files

- Show in Explorer / Finder / the file manager, open, copy paths,
  multi-select everywhere, and move to the Recycle Bin / Trash, always
  confirmed and checked against the disk.
- Paths you mark as protected are never moved to the trash; run as
  administrator (or root), neither is anything inside Windows, Program Files
  or another user's profile.
- Keyboard throughout, with a shortcuts reference (`?`); colourblind-safe
  comparison colours, AA-contrast text, reduced motion respected, screen
  reader labels.

## Desktop integration (optional)

- Tray / menu bar icon, start with the system, and **Scan with Moraina** in
  the file manager's context menu (Explorer; a Finder Quick Action;
  Nautilus, Dolphin and Nemo on Linux). On Windows 11 it shows only under
  "Show more options".
- A single instance: launching Moraina again, or "Scan with Moraina", opens
  the folder in the running window.
- Signed automatic updates from GitHub Releases (see
  [INSTALL.md](INSTALL.md#updates)).

## Limitations

- The disk map is not available on macOS.
- Hard links are deduplicated only on local NTFS and Unix file systems.
- See [TODO.md](../TODO.md) for the full list and what still needs testing
  on real systems.
