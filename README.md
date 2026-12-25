<p align="center">
  <img src="build/linux/icons/256.png" width="112" height="112" alt="">
</p>

<h1 align="center">Moraina</h1>

<p align="center">
  See what takes up space on your disks.<br>
  A fast, cross-platform disk space analyzer for Windows, macOS and Linux.
</p>

<p align="center">
  <a href="https://github.com/KilianSen/Moraina/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/KilianSen/Moraina"></a>
  <a href="https://github.com/KilianSen/Moraina/actions/workflows/auto-release.yml"><img alt="Release build" src="https://github.com/KilianSen/Moraina/actions/workflows/auto-release.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/KilianSen/Moraina"></a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/overview-dark.png">
  <img alt="Moraina showing a home folder as a tree with size bars beside a treemap" src="docs/screenshots/overview-light.png">
</picture>

Moraina scans a drive or folder and shows where the space went: as a
sortable tree with size bars, a treemap, the largest files, a breakdown by
file type and by age, and cleanup suggestions that tell you what is safe to
delete. It is free and open source (MIT), has no telemetry, and runs the
same on Windows, macOS and Linux.

## Contents

- [Why Moraina](#why-moraina)
- [Features](#features)
- [Install](#install)
- [Using Moraina](#using-moraina)
- [Command-line tool](#command-line-tool)
- [Development](#development)
- [Known issues](#known-issues)
- [Contributing](#contributing)
- [License](#license)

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

## Features

<table>
  <tr>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/largest-files-dark.png"><img alt="Largest files" src="docs/screenshots/largest-files-light.png"></picture><br><sub>Largest files</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/file-types-dark.png"><img alt="File types" src="docs/screenshots/file-types-light.png"></picture><br><sub>File types</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/age-dark.png"><img alt="Age of the files" src="docs/screenshots/age-light.png"></picture><br><sub>Age</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/grew-most-dark.png"><img alt="What grew since an earlier scan" src="docs/screenshots/grew-most-light.png"></picture><br><sub>Grew most (compared with an earlier scan)</sub></td>
  </tr>
  <tr>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/duplicates-dark.png"><img alt="Duplicate files" src="docs/screenshots/duplicates-light.png"></picture><br><sub>Duplicates</sub></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/cleanup-dark.png"><img alt="Cleanup insights" src="docs/screenshots/cleanup-light.png"></picture><br><sub>Cleanup insights</sub></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/command-palette-dark.png"><img alt="Command palette" src="docs/screenshots/command-palette-light.png"></picture><br><sub>Command palette</sub></td>
  </tr>
</table>

<sub>The screenshots show a generated demo folder; CI retakes them after
each release (see [Screenshots](#screenshots)).</sub>

### Scanning

- Parallel scanner with live results; scan a drive, a folder, or drop a
  folder on the window.
- NTFS master file table reading for whole drives when run as administrator
  on Windows (folders are listed, which is faster for them).
- Options for excludes (names, `*.tmp` patterns, paths), following links,
  crossing into other drives and mounts, hidden and system files, and
  skipping cloud-only folders (OneDrive, iCloud) so a scan never downloads
  them.
- **Rescan as administrator** when folders were denied: on Windows Moraina
  relaunches elevated with all your tabs; on macOS it points to the Full Disk Access setting; on
  Linux it suggests a `sudo moraina-cli scan` command to run in a terminal.
- **Live refresh**: after a scan, file-system notifications keep the tree up
  to date (new, deleted and growing files) without scanning again
  (ReadDirectoryChangesW, FSEvents, inotify).

### Views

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
  see [Search](#search)), in the whole scan or only the folder shown.
- **Command palette** (Ctrl+K / ⌘K): jump to a drive, a saved scan or any
  action.
- Light and dark themes, dense or roomy rows, binary or decimal units,
  Mica on Windows 11.

### Cleanup and duplicates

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

### Saved scans, comparison and export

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

### Drives

- **Drive health**: what each physical drive reports about itself (SMART
  for SATA, the NVMe health log): temperature, power-on hours, data
  written, wear, spare blocks, bad sectors and the drive's own verdict, with
  plain-language advice. Read natively where the system allows it without
  administrator rights (NVMe on Windows, sysfs on Linux), otherwise through
  `smartctl` if smartmontools is installed (the only way on macOS). A
  sleeping hard disk is not woken up.
- **Disk map**: where the scanned files lie on the volume, cell by cell,
  with fragmented files marked, how fragmented the drive is, its type (SSD
  or hard disk, bus, TRIM) and what the platform's own tools advise
  (`defrag`, `e4defrag`, `xfs_fsr`, TRIM). Moraina never moves data itself.
  Windows and Linux (macOS offers no way to ask where files lie).
- **Disk history and alerts** (optional): free space over time per drive,
  low-space notifications, drive health history with a rough estimate of a
  drive's remaining life, and a notification when a drive gets worse.

### Working with files

- Show in Explorer / Finder / the file manager, open, copy paths, multi-select
  everywhere, and move to the Recycle Bin / Trash, always confirmed and
  checked against the disk.
- Paths you mark as protected are never moved to the trash; run as
  administrator (or root), neither is anything inside Windows, Program Files
  or another user's profile.
- Keyboard throughout, with a shortcuts reference (`?`); colourblind-safe
  comparison colours, AA-contrast text, reduced motion respected, screen
  reader labels.

### Desktop integration (optional)

- Tray / menu bar icon, start with the system, and **Scan with Moraina** in
  the file manager's context menu (Explorer; a Finder Quick Action;
  Nautilus, Dolphin and Nemo on Linux).
- A single instance: launching Moraina again, or "Scan with Moraina", opens
  the folder in the running window.
- Signed automatic updates from GitHub Releases (see [Updates](#updates)).

## Install

Download the file for your system from the
[latest release](https://github.com/KilianSen/Moraina/releases/latest)
(`<version>` is the release, for example `2026.12.3`).

### Windows

Windows 10 or 11, x64 (runs emulated on Arm).

- `moraina-<version>-windows-amd64-setup.exe`: installer, into Program
  Files for all users (asks for administrator rights). It installs the
  WebView2 runtime if it is missing.
- `moraina-<version>-windows-amd64-portable.exe`: a single exe, nothing to
  install (needs the WebView2 runtime, which Windows 11 and up-to-date
  Windows 10 have).

The files are not code-signed yet, so SmartScreen may warn about an unknown
publisher: choose **More info › Run anyway**.

### macOS

macOS 12 or later, Apple silicon and Intel:
`moraina-<version>-macos-universal.zip`. Unzip it and move **Moraina.app**
to Applications.

The app is not notarized yet, so Gatekeeper blocks the first start. Open it
once, then go to **System Settings › Privacy & Security** and choose
**Open Anyway** (on macOS 14 and older, Control-click the app and choose
**Open**). Or remove the quarantine flag in Terminal:

```sh
xattr -dr com.apple.quarantine /Applications/Moraina.app
```

To scan the whole disk, give Moraina **Full Disk Access** (Moraina links
to the setting when folders were denied). Until releases are signed with a
stable identity, macOS treats each updated version as a new app: grant Full
Disk Access (and Finder automation, used for Move to Trash) again after an
update.

### Linux

x86-64:

- `moraina-<version>-linux-amd64.deb` (Debian 13, Ubuntu 24.04 or newer),
  `moraina-<version>-linux-x86_64.rpm` (Fedora and others),
  `moraina-<version>-linux-x86_64.pkg.tar.zst` (Arch): install with your
  package manager, which pulls in GTK 4 and WebKitGTK 6.0. They include
  `moraina-cli`.
- `moraina-<version>-linux-x86_64.AppImage`: make it executable and run
  it; it updates itself. It does not register the `.moraina` file type:
  open saved scans from Moraina, or with "Open With" and the AppImage.
- `moraina-<version>-linux-amd64.tar.gz`: `moraina` and `moraina-cli`;
  needs GTK 4 and WebKitGTK 6.0 installed (`libgtk-4-1 libwebkitgtk-6.0-4`
  on Debian and Ubuntu).

### Command-line tool only

`moraina-cli-<version>-<os>-<arch>` for Windows, macOS and Linux on x64
and Arm64: a single binary, see [Command-line tool](#command-line-tool).

Each release also has `SHA256SUMS` and its signature `SHA256SUMS.sig` for
checking the downloads.

### Updates

Moraina looks for a new release 30 seconds after it starts and then once a
day, asking only GitHub's public API. **Settings › Updates** chooses
**Automatic** (the default: downloaded in the background, installed when
Moraina restarts), **Notify only** or **Off**; **Check now** works in any
mode.

An update is installed only if its checksum is listed in the release's
`SHA256SUMS` and that file carries a valid ed25519 signature from the
Moraina release key (its public half is built into the app). "Restart to
update" reopens your tabs; an install for all users asks for administrator
rights once. The installer, portable exe, macOS app and AppImage update
themselves; deb, rpm and Arch installs, copies in folders you cannot write
to, and Moraina running as administrator only show a notice with a link.

### Data and privacy

Moraina sends nothing anywhere: no telemetry, no accounts. The only network
access is the update check described above (which you can turn off), and
whatever folders you choose to scan.

Settings, saved scans (`scans`), disk history, the duplicates' hash cache
(`duplicates-cache.bin`) and the window's place live in one folder:

| System | Folder |
| --- | --- |
| Windows | `%APPDATA%\Moraina` |
| macOS | `~/Library/Application Support/Moraina` |
| Linux | `~/.config/Moraina` (`$XDG_CONFIG_HOME`) |

Set `MORAINA_CONFIG_DIR` to use another folder (handy for testing). Delete
the folder to reset Moraina's settings and saved scans.

## Using Moraina

Pick a drive or a folder on the start screen (or drop one on the window,
or use "Scan with Moraina" in the file manager). The tree on the left
fills while the scan runs; the view on the right follows the folder
selected in the tree. Right-click an item (or press the Menu key) for its
actions. Recent and saved scans are listed on the start screen and in the
Scans menu.

### Keyboard shortcuts

On macOS, ⌘ replaces Ctrl and ⌥ replaces Alt. Press `?` in the app for the
full list.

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
| Space, Ctrl+click | Add or remove the item from the selection |
| Ctrl+A | Select everything in the list |
| Ctrl+O / Ctrl+C | Open the item / copy its path |
| Menu, Shift+F10 | The item's menu |
| Delete (⌘⌫ on macOS) | Move to the Recycle Bin / Trash |
| Ctrl+Z | Undo, while its note is shown |

### Search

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

## Command-line tool

`moraina-cli` scans from a terminal or over SSH, prints reports and saves
scans the app can open. (It is a separate program because the Windows GUI
cannot write to a console.) It comes with the Linux packages and as its own
download; or `go install ./cmd/moraina-cli` from a checkout.

```sh
moraina-cli scan --depth 2 --top 10 C:\Users            # aligned table
moraina-cli scan --json --files 20 /home > report.json  # nested JSON
moraina-cli scan --json --flat --depth -1 /data         # one entry per tree node
moraina-cli scan --csv --bom --depth -1 D:\ > disk.csv  # CSV for Excel
ssh nas moraina-cli scan --snapshot - /data > nas.moraina   # open it in Moraina
moraina-cli bench /usr                                  # time the scanner and the app's queries
moraina-cli version
```

Common flags: `--depth N` (-1 = everything), `--top N` per folder,
`--min-size 100MB`, `--files N` largest files, `--mode size|alloc`,
`--snapshot FILE` (save a `.moraina` scan), `--one-file-system=false`,
`--exclude node_modules` (repeatable; names, `*.tmp` patterns or absolute
paths), `--follow-links`, `--read-cloud`, `--method auto|mft|listing`,
`--workers N`, `--quiet`. Run `moraina-cli scan -h` for all.

- Output is streamed, so `--depth -1` works on very large trees.
- In CSV, names and paths starting with `= + - @`, tab or CR get a leading
  `'` so spreadsheets don't run them as formulas; `--bom` adds the UTF-8
  byte order mark Excel needs.
- In the table and progress line, control characters in names are escaped.
- Exit codes: 0 ok, 1 error, 2 usage error, 130 interrupted (a second
  Ctrl-C force-quits), 141 output closed (e.g. piped into `head`).

## Development

Moraina is built with [Wails v3](https://v3.wails.io) (Go backend, system
web view) and React 19, TypeScript and Tailwind CSS v4.

### Building

Prerequisites:

- Go (the version in `go.mod`)
- Node.js 22.12 or newer, with npm
- The Wails CLI, pinned to the version in `go.mod`:
  `go install github.com/wailsapp/wails/v3/cmd/wails3@$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3)`
- Linux: `build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev libsoup-3.0-dev libx11-dev`

```sh
wails3 dev      # run with hot reload
wails3 build    # build bin/moraina(.exe)
wails3 package  # installer / app bundle / Linux packages for this platform
```

After changing the Go API (`service.go` and the other services), the
TypeScript bindings in `frontend/bindings` are regenerated by
`wails3 dev`/`build` (or `wails3 generate bindings -clean=true -ts -i`);
commit them, CI checks they are up to date.

`go build -tags server` makes a server build: no window, the interface and
the Go services over HTTP, without updates, single-instance lock,
notifications, elevation or autostart. The screenshots are taken from it.

### Tests, lint and hooks

```sh
mkdir -p frontend/dist && touch frontend/dist/.keep   # once, if the frontend was never built
go test ./internal/... ./cmd/... ./tools/... .        # "." is the app itself (it embeds frontend/dist)
(cd frontend && npm ci && npm run check)              # typecheck, lint, format, unit tests
```

On Linux without the GTK 4/WebKitGTK development packages, add
`-tags=purego` (Wails then loads GTK at run time instead of linking it), as
CI does.

Go uses [golangci-lint v2](https://golangci-lint.run) with a strict config
(`.golangci.yml`, including gofumpt and goimports); the frontend uses ESLint
(typescript-eslint `strictTypeChecked`, React hooks rules) and Prettier with
Tailwind class sorting. [lefthook](https://lefthook.dev) runs them as git
hooks: formatting and lint on staged files before each commit, and the full
checks (Go tests, lint for Windows, Linux and macOS, the frontend check)
before each push.

```sh
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
go tool lefthook install       # once per clone
golangci-lint fmt ./... && golangci-lint run ./...
(cd frontend && npm run format && npm run check)
```

### Project layout

| Path | What |
| --- | --- |
| `*.go` (root) | The app: services the frontend calls (`service.go` and others), window, tray, updates |
| `internal/scan` | Scanner, in-memory tree, search and the queries the UI runs; per-OS listing in `list_*.go` |
| `internal/ntfs` | Reading the NTFS master file table |
| `internal/patterns` | Cleanup rule engine and its rules (`rules.json`) |
| `internal/dupes` | Duplicate finder |
| `internal/owner` | Who owns a file (the tree's Owner column) |
| `internal/snapshot` | Saved scans (`.moraina`) and their seal |
| `internal/watch` | Live refresh from file-system notifications |
| `internal/diskmap` | Disk map: file extents and the volume bitmap per OS, fragmentation, advice |
| `internal/drive` | Drive type (SSD/HDD), bus, model and TRIM per OS |
| `internal/health` | Drive health (NVMe log page, ATA SMART, smartctl JSON), advice, history and alerts |
| `internal/fileops` | Reveal, open and move to trash per OS, and the rules for what may be trashed |
| `internal/elevate`, `internal/handover` | Running as administrator; handing a normal launch to an elevated instance |
| `internal/update` | The self-updater and its signature check |
| `internal/report` | HTML, Excel, CSV and text export |
| `frontend/src` | React UI |
| `cmd/moraina-cli` | Command-line scanner and benchmark |
| `tools/` | `demofs` and `screenshots` (README screenshots), `nextversion` (CalVer), `updatekey` (release signing key) |
| `build/` | Icons, packaging (NSIS, Info.plist, nfpm) and the platform Taskfiles |

### Screenshots

`docs/screenshots` is generated: `tools/demofs` writes a believable home
folder of sparse files (a few hundred GB that take about 30 MB) and a scan
of it from three weeks earlier (for "Grew most"), and
`tools/screenshots/run.mjs` has Playwright scan it with a server build and
take every view in light and dark. The demo's times count back from a fixed
day and the server's and the page's clocks stand still (`MORAINA_FAKE_NOW`,
honoured only by server builds), so a rerun gives the same PNGs and the
workflow opens a pull request only when the interface changed. To take them yourself on Linux or WSL:
`wails3 task screenshots` (`DEMO=/home/demo` by default).

The [Screenshots workflow](.github/workflows/screenshots.yml) does the same
after every release (or by hand) and opens a pull request from
`bot/screenshots` into staging when they changed. For that, turn on
**Settings › Actions › General › Allow GitHub Actions to create and approve
pull requests**; without it the branch is pushed and the job links to it.

### CI and releases

- Work lands on **staging**; a pull request from staging into **master**
  releases it (`branch-policy.yml` fails PRs into master from anywhere
  else). Rulesets: master takes only those PRs with green CI, staging
  cannot be force-pushed or deleted, `v*` tags cannot be moved or deleted.
- **CI** (`ci.yml`) runs on pull requests only (pushes are checked by the
  pre-push hook). PRs into staging: golangci-lint for Windows, Linux and
  macOS, the frontend check, `go test -race` on Linux and a CLI smoke test.
  The release PR into master adds the tests on Windows and macOS and a
  `wails3 build` per OS, failing if `frontend/bindings` or
  `go.mod`/`go.sum` are out of date.
- **Versions** are CalVer `YYYY.M.N` (UTC month, no leading zeros, N counts
  the month's releases from 0): `2026.12.0`, `2026.12.1`, `2027.1.0`.
  `git tag --list 'v*' | go run ./tools/nextversion` prints the next one.
- **On every push to master** `auto-release.yml` tags the commit
  `vYYYY.M.N` and calls `release.yml`. It stamps the version into the
  packages (`build/set-version.sh`) and binaries, builds the installers and
  packages listed under [Install](#install) and the CLI for six platforms,
  and publishes them as the latest release with generated notes. A job in
  the `release` environment (deployable from master only) signs
  `SHA256SUMS` with the secret `UPDATE_SIGNING_KEY`; a missing or wrong key
  fails the release. Build jobs get no write token. Then the screenshots
  are refreshed.
- A `v*` tag pushed by hand makes an unsigned **draft** release.
- **Signing key**: `go run ./tools/updatekey generate` prints a key pair;
  the private key goes into the `release` environment's secret
  `UPDATE_SIGNING_KEY`, the public key into `internal/update/pubkey.go`.
- Locally: `build/set-version.sh 2026.12.0`, then
  `VERSION=2026.12.0 UPDATE_REPO=owner/name wails3 package`. Builds without
  `UPDATE_REPO`, and development builds, never look for updates.
- Code signing is not set up yet; the `release.yml` header lists the
  secrets it would need. On macOS, `build/darwin/Taskfile.yml` signs with
  the keychain identity in `MACOS_SIGN_IDENTITY` (hardened runtime,
  `build/darwin/Moraina.entitlements`) when it is set, and ad hoc
  otherwise. An ad hoc signature changes with every build, which is why
  macOS forgets Full Disk Access after an update.
- Actions are pinned by commit SHA; Dependabot updates actions, Go modules
  and npm weekly, into staging.

## Known issues

The most noticeable ones; [TODO.md](TODO.md) has the full list and what
still needs testing on real systems.

- Not code-signed or notarized yet: SmartScreen and Gatekeeper warn, and on
  macOS every update loses the Full Disk Access grant.
- Windows 11 shows "Scan with Moraina" only under "Show more options".
- The disk map is not available on macOS; hard links are deduplicated only
  on local NTFS and Unix file systems.
- Many platform paths (elevated scans, drive health over USB bridges,
  network shares, macOS in general) have had little testing on real
  hardware. Reports are welcome.

## Contributing

Issues and pull requests are welcome. Open pull requests against
**staging** (master only takes release merges). Before pushing, run the
tests and linters above (the lefthook hooks do it for you), and commit
regenerated `frontend/bindings` with any change to the Go API. Keep changes
focused; describe user-visible changes in the pull request.

## License

MIT © 2026 KilianSen. See [LICENSE](LICENSE).

Moraina was developed under the working name DiskVis.
