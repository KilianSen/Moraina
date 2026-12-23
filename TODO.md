# TODO

Known issues and planned work, most important first within each section.

## Network shares (SMB, NFS, …)

- [ ] **A share that stops responding can freeze the drive list.** `volumes.List()` asks every volume for its size (`statfs` on Linux/macOS, `GetDiskFreeSpaceEx` on Windows). On a "hard" NFS mount that call can block forever, and an unreachable SMB server can stall it for about a minute. Because `Volumes()` runs at startup, the welcome screen can stay empty. Fix: query each volume in its own goroutine with a timeout (~2 s) and mark it "unavailable" instead of waiting.
- [ ] **Stop doesn't act at once on a stalled share.** Cancelling takes effect between directories, so a worker stuck in a network call keeps the scan "running" until the OS times out. A new scan still starts fine. Fix: let `Progress` report cancelled right away, and leave stuck workers to finish in the background.
- [ ] **Network drives look like local ones in the drive list.** Expose the drive type (`DRIVE_REMOTE` on Windows, the filesystem type on Linux/macOS) on `Volume`, show a network icon, and hint that the scan will be slower.
- [ ] **Linux: some network filesystems are missing from the drive list.** Add `fuse.sshfs`, `fuse.rclone`, `davfs`, `ceph` and `glusterfs` to `networkFS` in `internal/volumes/volumes_linux.go`. (`fuseblk` is usually a local NTFS/exFAT disk, which is fine to keep.) They can still be scanned via "Folder…".
- [ ] Option to cross into mounted filesystems (`Options.OneFileSystem = false`), for one total that includes mounted shares.
- [ ] Not tested on real shares yet: Windows UNC paths (`\\server\share`, handled by `longPath`), mapped drives, and NFS/CIFS mounts on Linux and macOS.

## Links and mounts

- [ ] **macOS: scanning `/` probably skips most user data (untested).** Since Catalina the data lives on a separate APFS volume, joined to `/` by firmlinks (`/Users`, `/Applications`, …), so a one-filesystem scan stops at them. Fix: treat `/System/Volumes/Data` as part of `/`, or list it as the volume to scan.
- [ ] Show where a link points (tooltip in the tree). The target isn't stored yet.
- [ ] Windows: NTFS hard links are not deduplicated (the directory listing has no link count), so "On disk" overcounts by a few GB (WinSxS). Would need the file ID plus link count, or the MFT.
- [ ] Optional "follow symlinks" setting, with loop detection.

## UI

- [ ] The status bar total is always the logical size, even in "On disk" mode.

## Pattern recognition (cleanup insights)

Recognize what kind of space something is, and say whether it is safe to remove.

- [ ] **Rule engine.** Rules are data (embedded JSON, user rules added on top) and are matched in Go while scanning, using cheap per-directory name lookups. A rule matches by:
  - a directory name plus a confirming marker next to it: `node_modules` with `package.json`, `target` with `Cargo.toml`, `.venv` with `pyvenv.cfg`, `__pycache__`, `.gradle`, `build`/`dist` beside a project file, `.next`, `.terraform`;
  - a well-known path: temp folders, `~/.cache/huggingface`, the pip/uv/npm/yarn/pnpm caches, `go-build`, `~/.cargo/registry`, `~/Library/Caches`, Docker `docker_data.vhdx`, WSL `ext4.vhdx`, `Windows.old`, `SoftwareDistribution\Download`, the Recycle Bin;
  - a file pattern: `*.iso`/`*.dmg`, crash dumps, large logs, old installers in Downloads.
- [ ] **Safety levels:** *safe* (regenerated automatically: caches, temp), *rebuildable* (needs a reinstall or rebuild: `node_modules`, `target`), *review* (may be personal data: ISOs, archives, downloads).
- [ ] **Aggregation per rule**, e.g. "node_modules: 47 folders, 18 GB, 30 untouched for 6+ months". Combine with the project's last-modified time so stale projects come first.
- [ ] **Actions:** move to trash, or show the proper command (`docker system prune`, compacting a WSL disk, `uv cache clean`, `pip cache purge`, `npm cache clean`, `huggingface-cli delete-cache`).
- [ ] **UI:** a "Cleanup" tab, tag chips on tree rows, and highlighting matches in the treemap.
- [ ] **Heuristics beyond fixed rules:**
  - an archive next to its extracted folder (e.g. `bvh.zip` beside `bvh/`);
  - copied or duplicated folder trees with the same structure and sizes;
  - numbered sequences (`frame_0001.png …`) as one item;
  - version folders (`v1`, `v2`, `v3`, …) of similar size;
  - growing log files;
  - "millions of tiny files" hotspots, which waste cluster space.

## Features

- [ ] File actions: reveal in Explorer/Finder, move to trash, copy path, multi-select.
- [ ] Search and filter: name pattern, size, age and type, with results that support the same actions.
- [ ] Duplicate finder: group by size, then a partial hash, then a full hash; show the space that could be freed.
- [ ] Age analysis: space by last-modified (and last-accessed) buckets; treemap colored by age.
- [ ] Save scans: reopen instantly, and compare two scans ("what grew").
- [ ] Live updates after a scan, from filesystem change notifications.
- [ ] Treemap color modes (branch / file type / age), zoom animation, legend.
- [ ] Several scans in tabs.
- [ ] More columns: owner, attributes, folder count, average file size, last accessed, compression savings.
- [ ] Export: CSV/Excel, HTML report, copy the tree as text.
- [ ] Restart as administrator to read folders that were access-denied.
- [ ] Settings: excluded paths, number of workers, crossing into other filesystems, theme override.

## Integration

- [ ] "Scan with DiskVis" in the right-click menu of Explorer, Finder and Linux file managers.
- [ ] Command-line mode: `diskvis scan <path> --json/--csv` (grow `cmd/scanbench` into this).
- [ ] Tray / menu bar icon with low-disk-space warnings.

## Engineering

- [ ] CI with GitHub Actions: build and test on Windows, macOS and Linux, and publish artifacts.
- [ ] Lower memory use (~570 MB for 4M files today): share repeated names, compact the node layout.
- [ ] Installers, code signing and auto-update (`wails3 package`).

## Performance ideas

- [ ] Windows: read the NTFS MFT directly (admin) for much faster full-drive scans.
- [ ] macOS: `getattrlistbulk` for faster directory listing.
- [ ] Incremental rescans from the USN journal / FSEvents / fanotify.
