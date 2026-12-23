# TODO

Known issues and planned work, most important first within each section.

## Needs testing on real systems

Implemented, but only compiled and linted (or run in Docker) so far:

- [ ] **macOS**: the app bundle, scanning `/` (data volume and firmlinks), Reveal/Open, moving to the Trash (osascript, refused on non-local volumes, checked afterwards), the window drag region.
- [ ] **Linux desktop**: the AppImage/deb/rpm, the freedesktop trash on a second disk (`.Trash-$uid`, the EXDEV fallback), Reveal through the file manager.
- [ ] **Network shares**: Windows UNC paths and mapped drives, NFS/CIFS on Linux and macOS, a share that stops responding during a scan.
- [ ] **Release workflow**: the first tagged run on GitHub (NSIS installer, universal macOS app, draft release).
- [ ] Windows: WOF-compressed files (`compact /exe`), cloud folders that are not downloaded (RECALL_ON_OPEN), drivers that reject the fast listing call.

## Known issues

- [ ] Each cancelled scan of a stuck share can leave up to `Workers` threads blocked in the OS until it times out; repeated rescans of a dead share pile them up. Cap them per process, or use `CancelSynchronousIo` on Windows.
- [ ] Hard links are only deduplicated on local NTFS (and on Unix); not on ReFS, FAT or network drives.
- [ ] Extensions, TopFiles and Cleanup walk the whole subtree on each poll during a scan (they yield to the scanner, but cost CPU). Cache them per finished scan, invalidated by `Remove`.
- [ ] Cleanup: a monorepo package without its own lockfile or `.git` gets "review" instead of "rebuildable" (the evidence check doesn't walk up to the repo root). Subst and mapped drives are not recognized as aliases of rule paths.
- [ ] The confirm dialog calls folders skipped to avoid a cloud download "not scanned (the scan was stopped)"; it should name the real reason.
- [ ] The status bar total is always the logical size, even in "On disk" mode.
- [ ] macOS Trash goes through Finder via osascript; `NSFileManager trashItemAtURL` would be faster but loses "Put Back".
- [ ] `build/linux/appimage/build.sh` still downloads linuxdeploy "continuous"; nothing calls it (Wails has its own generator). Delete it or pin it.

## Pattern recognition (cleanup insights)

Done: rule engine with ~50 rules, safety levels, aggregation per rule with staleness, commands, the Cleanup tab with trash actions, "empty the contents" for temp folders. Next:

- [ ] User rules on top of the embedded ones (a JSON file in the config dir), and a way to ignore a match.
- [ ] Tag chips on tree rows and highlighting matches in the treemap.
- [ ] Combine with the project's last-modified time so stale projects come first.
- [ ] Heuristics beyond fixed rules:
  - an archive next to its extracted folder (e.g. `bvh.zip` beside `bvh/`);
  - copied or duplicated folder trees with the same structure and sizes;
  - numbered sequences (`frame_0001.png …`) as one item;
  - version folders (`v1`, `v2`, `v3`, …) of similar size;
  - growing log files;
  - "millions of tiny files" hotspots, which waste cluster space.

## Features

- [ ] Multi-select in the tree and lists (file actions already take several IDs).
- [ ] Search and filter: name pattern, size, age and type, with results that support the same actions.
- [ ] Duplicate finder: group by size, then a partial hash, then a full hash; show the space that could be freed.
- [ ] Age analysis: space by last-modified (and last-accessed) buckets; treemap colored by age.
- [ ] Save scans: reopen instantly, and compare two scans ("what grew").
- [ ] Live updates after a scan, from filesystem change notifications.
- [ ] Treemap color modes (branch / file type / age), zoom animation, legend.
- [ ] Several scans in tabs.
- [ ] More columns: owner, attributes, folder count, average file size, last accessed, compression savings.
- [ ] Export from the GUI: CSV/Excel, HTML report, copy the tree as text (the CLI already does CSV/JSON).
- [ ] Restart as administrator to read folders that were access-denied.
- [ ] Settings: excluded paths, number of workers, crossing into other filesystems (`OneFileSystem`, implemented in the scanner, no UI yet), following symlinks with loop detection, theme override.
- [ ] Network drives: a hint that the scan will be slower.

## Integration

- [ ] "Scan with DiskVis" in the right-click menu of Explorer, Finder and Linux file managers.
- [ ] Tray / menu bar icon with low-disk-space warnings.

## Engineering

- [ ] Code signing (Windows, macOS notarization) and auto-update.
- [ ] Lower memory use (~570 MB for 4M files today): share repeated names, compact the node layout.
- [ ] Frontend component tests (vitest covers only the formatting helpers today).

## Performance ideas

- [ ] Windows: read the NTFS MFT directly (admin) for much faster full-drive scans.
- [ ] macOS: `getattrlistbulk` for faster directory listing.
- [ ] Incremental rescans from the USN journal / FSEvents / fanotify.
