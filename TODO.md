# TODO

Known issues and planned work, most important first within each section.

## Needs testing on real systems

Implemented, but only compiled and linted, run in Docker/WSL, or tested in a
mocked UI so far:

- [ ] **One title bar** (tabs, the active tab's path and its actions in one row): check on Windows 11 that the empty title-bar space, the space around the tabs and the empty part of the path box still drag the window, double-click maximises and right-click opens the window menu (WebView2 app-region), that Snap layouts show over Maximise, and with Mica; macOS traffic lights beside the app mark; Linux with its native title bar above. Also drag-and-drop: the drop overlay comes from HTML drag events, which WebView2 may not deliver while Wails handles the drop natively.

- [ ] **Disk map elevated on Windows**: the volume bitmap (free space and other files' space) and the `$MFT` entry need administrator rights; only the unelevated path was run. Elevated on NTFS the extents come from the MFT runlists (`internal/diskmap/mft.go`, tested on the ntfs-3g images only): check on C: that the summary says "from the master file table", the time (seconds instead of ~3 min for 3.5M files), peak memory (expected about the MFT scan's), that the map and the fragmentation figures match the per-file path, that hard links and CompactOS (WOF) files are mapped and that the metafiles ($MFT, $LogFile, $UsnJrnl:$J, …) show as metadata. Also FAT32/exFAT and ReFS volumes, a USB hard disk, Storage Spaces. Unelevated, WOF files are mapped from their WofCompressedData stream (tested with `compact /exe` on a temp file, not on a CompactOS system drive); the volume size comes from FileFsFullSizeInformationEx (not checked under a disk quota).
- [ ] **Disk map on Linux hardware**: run in WSL 2 on ext4 only; Btrfs (shared extents, the anonymous device; fragmentation figures only, no map), XFS, LVM/LUKS and md stacks (a layer with discards off, `drive.Info.TrimLayer`), NVMe and SATA sysfs layouts are covered by fake-sysfs tests only. The review fixes (ext2/3 told from ext4 by the mount table, TrimLayer, NoData files not opened) were cross-compiled and linted but their Linux tests not run.
- [ ] **Drive health elevated on Windows**: ATA SMART through `IOCTL_ATA_PASS_THROUGH` (SMART READ DATA / THRESHOLDS / RETURN STATUS, and CHECK POWER MODE before them) needs a read/write handle, so only the refusal was run; the development machine's SATA SSD sits behind a controller reporting bus SAS, which rejects the protocol queries (`ERROR_INVALID_FUNCTION`) and the temperature property.
- [ ] **Drive health and sleeping disks**: a hard disk in standby must stay asleep (the reading shows "Asleep" and its last figures as "Last known"). `GetDevicePowerState` was run unelevated on the development machine's SSD only (answers "on"); check with a SATA hard disk spun down by the power plan ("Turn off hard disk after"), unelevated and elevated (CHECK POWER MODE), with one spun down by its own timer or `hdparm -y` (elevated only), and on Linux with a runtime-suspended disk.
- [ ] **Drive health on NVMe**: the Windows protocol queries (log page 02h, Identify Controller through `StorageDeviceProtocolSpecificProperty`, with no access and read access) and the Linux `NVME_IOCTL_ADMIN_CMD` path (root) are tested against spec-layout byte arrays only; also the ATA Device Statistics log through the same Windows query (storahci).
- [ ] **Drive health through smartctl**: parsed from synthetic JSON fixtures only (`internal/health/testdata`); run it with smartmontools installed on Windows (`/dev/pdN`, elevated), Linux (root) and macOS (`/dev/diskN`, the only source there), and behind USB bridges (SAT, JMicron, Realtek NVMe enclosures may need `-d` options not passed yet).
- [ ] **Drive health on Linux hardware**: hwmon temperature (NVMe, drivetemp), the `/dev/disk/by-id` serial fallback and `vpd_pg80`; WSL 2 has virtual disks only.
- [ ] **MFT fast scan on a real volume**: run elevated in the repo:
  `go run ./cmd/moraina-cli bench --compare-mft C:\Users` (tested on ntfs-3g images only).
- [ ] **Rescan as administrator**: the UAC prompt and the elevated relaunch. Also the elevated trash rules on a real system: an item in `C:\Windows\Temp` goes to the Recycle Bin, the folder itself and `C:\Windows\SoftwareDistribution` are refused, items in `C:\Users\Public`, `Default` and a second account's profile are refused (elevated with another administrator's credentials, the launching user's profile counts as "own"; trash is off there anyway); tested with the elevation override and junctions in temp folders only. Linux/macOS started with sudo or pkexec: items in other users' homes refused, the own home (SUDO_UID, PKEXEC_UID; on macOS without cgo the home folders the user owns) not — never run as root. Also the config folder guard (`configdir.Guard`: the elevated instance keeps `%APPDATA%\Moraina` and `scans` open and falls back to a private temp folder if either, or a folder above, is a junction) and the other-account case (private folder, default settings, the user's tabs reopened view-only); tested with junctions in temp folders only, never elevated.
- [ ] **Single instance**: the encrypted hand-over (macOS distributed notification, Windows WM_COPYDATA, Linux D-Bus) between two real launches, and on Windows that a squatted lock mutex makes Moraina start without the lock (tested with a mutex made in the test) while a real first instance still gets the second launch's folder. Also the hand-over from a normal launch to an elevated instance (Windows, `handover_windows.go`): tested only within one unelevated process (framing, keys, size caps, timeouts, access list, squatting). Check with a real elevated Moraina: "Scan with Moraina" and a `.moraina` file opened with Moraina while it runs show in its window (and it comes to the front: AllowSetForegroundWindow), no second tray icon appears; that the medium-integrity launch can open the pipe (owner Administrators, medium label, the user's SID allowed read/write) and query the elevated process's image path (PROCESS_QUERY_LIMITED_INFORMATION) — if not, it falls back to a second instance; and that with a normal instance also running, it gets the launch.
- [ ] **macOS**: the app bundle, scanning `/` (data volume and firmlinks), Reveal/Open, the Trash (osascript), FSEvents live refresh (purego, never run), tray, notifications, the Finder Quick Action, LaunchAgent, Full Disk Access banner.
- [ ] **Linux desktop**: AppImage/deb/rpm, freedesktop trash on a second disk, tray, notify-send, file manager actions, inotify limits on big trees.
- [ ] **Network shares**: UNC paths and mapped drives, NFS/CIFS, a share that stops responding, duplicate hashing over the network.
- [ ] **Updater on real installs**: the NSIS per-machine update (UAC once, silent install, relaunch), the portable exe swap, the macOS bundle replace (ditto, quarantine) and the AppImage swap. Tested with stand-ins and temporary copies only.
- [ ] **Installer**: the NSIS install and uninstall on a clean Windows (WebView2 bootstrap, Start menu and desktop shortcuts, the uninstaller removing per-user data for every profile), and the deb/rpm/Arch install and removal.
- [ ] **Icons and tray**: the macOS 26 Icon Composer icon (`build/appicon.icon`, Assets.car) in the default, dark, tinted and clear styles; the macOS menu-bar template icon in light and dark menu bars; the Windows tray icon switching between its light and dark .ico with the system theme; the tray on Linux panels (GNOME with the AppIndicator extension, KDE, XFCE, Cinnamon).
- [ ] **Clones**: the duplicate finder's clone and may-be-a-clone badges on real APFS (`cp -c`) and ReFS (block cloning) volumes; unit-tested only.
- [ ] Windows: WOF-compressed files, OneDrive placeholders (cloud flags, duplicates skipping them), drivers that reject the fast listing call, ejecting a USB drive while it is watched, the xlsx export in Excel itself.
- [ ] Performance of Age, TreemapAges and Insights on a 4M-file scan while it is still running.
- [ ] **Saved scans by double-click**: the NSIS association (`makensis` build; double-click cold, with Moraina running and with an elevated one; Explorer type name and icon; uninstall leaves another program's association alone); macOS after copying to /Applications (cold, running, several files, Dock drop); Linux `xdg-mime query filetype` (also a renamed file, by magic) and opening in the running window over D-Bus.
- [ ] **Tabs across "Rescan as administrator"**: a mix of scan, saved-scan and empty tabs reopens in order with the right one shown; also "Scan D: as administrator" from drive health.
- [ ] **Tree columns**: the column chooser and the Owner column in the real app (Windows SIDs, Unix uids, a cloud file not downloaded).
- [ ] **Cleanup and duplicates**: a real mapped network drive (also `\\localhost\C$`); a pnpm/yarn/npm monorepo; the duplicates hash cache across restarts; reader counts on a real hard disk and a USB enclosure.
- [ ] **Stuck shares and live rename**: `CancelSynchronousIo` against a hung SMB share and the "not responding" refusal; live rename on macOS (FSEvents pairing) and an Explorer drag-move; the watched folder moved on a share; hard-link probing after `cp -al` on a big tree.
- [ ] **Drive health**: an unelevated SATA hard disk busy (read) and idle ("Not woken", stays asleep); the Homebrew smartctl advice as root on macOS.
- [ ] **DMG and small icons**: `task darwin:package:dmg` (arrow and labels on the background); the 16 px icons in a Finder list, the Dock and the Windows taskbar at 100 %.

- [ ] **macOS screenshot fixes**: a scan of `/` counts the data volume once (`/System/Volumes/Data/Users` etc. show as links; the root total near the used space in Finder; `TestScanRootFirmlinks` runs on CI's macOS runner for release PRs); the traffic lights centred on the 52 pt title bar with a gap before the app mark, and the room gone in full screen; the Full Disk Access banner after a scan of `/` without access, gone once it is granted.

## Known issues

- [ ] An elevated Moraina run with another account's credentials (a standard user typing an administrator's password) takes no hand-overs, so a normal launch meanwhile is a second instance with its own tray icon. Deliberate: any program of the standard user could otherwise make the administrator-account process scan and show folders the user cannot read, or parse a crafted `.moraina` file (see `internal/handover/handover_windows.go`). A safe version would ask in the elevated window before acting on each hand-over.
- [ ] Live refresh: renaming a parent of a watched folder fails on Windows while watching (NTFS refuses to rename a folder with an open handle anywhere below it, whatever the sharing mode; "Stop watching" in the Live menu is the workaround). A renamed folder keeps its expansion and selection but is rescanned in full. Removed nodes keep their 8-byte ID slot until a rescan (reusing IDs could let a stale ID point at another file).
- [ ] Hard links are only deduplicated on local NTFS and Unix filesystems: SMB file IDs are the server's own (Samba's collide across filesystems) and link counts would cost a round trip per file; ReFS IDs are 128-bit and untested for hard links; FAT/exFAT have none.
- [ ] Stuck shares: a cancelled scan's blocked listing calls are capped (64 per volume) and cancelled on Windows (`CancelSynchronousIo`); on Unix a thread blocked on a hard NFS mount cannot be cancelled, only capped.
- [ ] Windows 11: "Scan with Moraina" only appears under "Show more options". The top-level menu needs package identity: a signed sparse MSIX package registering an out-of-process IExplorerCommand COM server; blocked on code signing.
- [ ] Drive health, unelevated on Windows: an idle but spinning hard disk shows its last known figures ("Not woken") until it is in use or Moraina runs elevated, so a sleeping disk is never woken.
- [ ] Drive health as root on macOS: smartctl from Homebrew (`/opt/homebrew`, owned by the user) is not used, by design (only root-owned folders; the advice says so); MacPorts' `/opt/local/sbin` is. A reading stuck in uninterruptible I/O ends only when the OS lets go.
- [ ] macOS: native notifications need a signed bundle (falls back to osascript, not clickable).
- [ ] Insights of a saved scan older than format 1.2 may count hard links twice; they say so ("rescan for exact figures").

## Features

- [ ] Tree columns: read-only, system and encrypted attributes (need new scanner flags); a command-palette entry for the column chooser.

## Engineering

- [ ] Code signing (Windows certificate, Apple Developer ID + notarization); needs the certificates.
  macOS needs it most: with the ad-hoc signature every update loses the Full
  Disk Access and Finder Automation grants (TCC matches the signature). The
  release job only has to import a certificate into a keychain and set
  `MACOS_SIGN_IDENTITY` for `darwin:package:universal` (see README, Releases).
- [ ] Updates while the repository is private: the updater reads releases without signing in, so it only reports "unavailable".
- [ ] Lower memory use (~140 B per node today): share repeated names, compact the node layout.
- [ ] Frontend component tests beyond the pure helpers.

## Performance ideas

- [ ] macOS: `getattrlistbulk` for faster directory listing.
- [ ] Windows: live refresh from the USN journal when elevated (no buffer overflows).
- [ ] Incremental rescans from the USN journal / FSEvents / fanotify.
