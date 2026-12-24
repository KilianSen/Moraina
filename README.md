# Moraina

A fast, cross-platform disk space analyzer: scan a
drive or folder and see where the space went, as a sortable tree, a treemap,
a list of the largest files, a breakdown by file type, and cleanup insights.

Built with [Wails v3](https://v3.wails.io) (Go backend, system webview) and
React + TypeScript + Tailwind CSS. Runs on Windows, macOS and Linux.

Moraina was developed under the working name DiskVis.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/overview-dark.png">
  <img alt="Moraina showing a home folder as a tree with size bars beside a treemap" src="docs/screenshots/overview-light.png">
</picture>

<table>
  <tr>
    <td width="33%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/largest-files-dark.png"><img alt="Largest files" src="docs/screenshots/largest-files-light.png"></picture><br><sub>Largest files</sub></td>
    <td width="33%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/file-types-dark.png"><img alt="File types" src="docs/screenshots/file-types-light.png"></picture><br><sub>File types</sub></td>
    <td width="33%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/age-dark.png"><img alt="Age of the files" src="docs/screenshots/age-light.png"></picture><br><sub>Age</sub></td>
  </tr>
  <tr>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/duplicates-dark.png"><img alt="Duplicate files" src="docs/screenshots/duplicates-light.png"></picture><br><sub>Duplicates</sub></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/cleanup-dark.png"><img alt="Cleanup insights" src="docs/screenshots/cleanup-light.png"></picture><br><sub>Cleanup insights</sub></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/command-palette-dark.png"><img alt="Command palette" src="docs/screenshots/command-palette-light.png"></picture><br><sub>Command palette</sub></td>
  </tr>
</table>

<sub>The screenshots show a generated demo folder (`tools/demofs`). CI takes
them from a server build of the app (`.github/workflows/screenshots.yml`);
to take them yourself on Linux or WSL: `wails3 task screenshots`.</sub>

## Features

- Parallel scanner with live results; on Windows, run as administrator, it
  reads the NTFS master file table directly for much faster full-drive scans
  (whole drives only; folders are listed, which is faster for them).
- **Size** vs. **On disk** toggle (cloud-only files, compression, sparse files
  and hard links accounted for).
- Tree view with size bars, percent of parent, counts and dates; treemap
  coloured by folder, file type or age; largest files; file types; age view.
- Several scans side by side in tabs, in the title bar as in a browser; each
  tab has its own toolbar (rescan, saved scans, search); optional session
  restore.
- **Cleanup insights**: rules for dependency folders, build output, caches,
  VM disks, temp folders and more (*safe*, *rebuildable*, *review*), plus
  patterns: duplicated folders, archives beside their extracted folder,
  version folders, large logs, stale projects, tiny-file hotspots (their own
  **Patterns** view).
- **Disk map**: where the scanned files lie on the volume, cell by cell as
  UltraDefrag drew it, with fragmented files, the NTFS master file table
  and (run as administrator) free space marked; click a cell for its files,
  select a folder to see where its data is. Shows how fragmented the files
  are, the drive's type (SSD or hard disk, bus, TRIM) and what the
  platform's own tools advise (`defrag`, `e4defrag`, `xfs_fsr`, TRIM
  settings). Run as administrator on NTFS, the map is read from the master
  file table in seconds. Moraina never moves data itself. Windows and
  Linux; macOS has no way to ask where files are (APFS).
- **Drive health**: what each physical drive says about itself (SMART for
  SATA, the NVMe health log): temperature, power-on hours, data written,
  wear (percentage of rated endurance used), spare blocks, bad sectors and
  the drive's own verdict, with advice and, when the disk history is on, a
  slow history (write rate per day, a rough estimate of the years left) and
  notifications when a drive gets worse. Read natively where the OS allows
  it without administrator rights (NVMe on Windows, sysfs and hwmon on
  Linux), else through smartctl if smartmontools is installed (the only way
  on macOS; as administrator only from its install folder, never from
  PATH). A sleeping hard disk is not woken up to read it.
- **Duplicate finder** (size, then partial and full SHA-256; hard links and
  cloud files handled).
- **Search** with a query syntax (`*.iso size>1GB age>1y rule:node-modules`),
  in the whole scan or only the folder shown, and multi-select everywhere.
- Keyboard throughout: item menus with the Menu key or Shift+F10, Ctrl+C /
  Ctrl+O on items, Alt+Up, a shortcuts reference (`?`); colourblind-safe
  comparison colours, AA-contrast labels, reduced motion respected.
- **Saved scans** (start screen and Scans menu): autosave, open instantly, compare with an earlier scan
  ("what grew"), open scans made on other machines with `moraina-cli`.
  Saved scans are sealed with a key that never leaves this computer: only an
  unchanged file Moraina wrote here may show, open or trash the files it
  names; any other (from elsewhere, edited, or saved by a version before
  sealing, apart from its autosaves) opens for viewing only until rescanned.
- **Live refresh** after a scan from file-system notifications.
- File actions: show in Explorer/Finder/Files, open, copy paths, move to the
  Recycle Bin / Trash (always checked against the disk and confirmed). Run
  as administrator (or root), nothing inside Windows, Program Files or
  another user's profile is moved; the contents of `C:\Windows\Temp` are.
- Export as HTML (with treemap), Excel, CSV or text.
- "Rescan as administrator" when folders were denied (Full Disk Access hint
  on macOS, `sudo` command on Linux). The administrator instance uses your
  config folder only if nothing in it is a link, and holds it open; run with
  another account's credentials, it starts from default settings in a
  private folder it deletes on exit and writes nothing into your profile.
  While it runs as you, launching Moraina again (or "Scan with Moraina")
  hands the folder to it instead of starting a second instance.
- Settings: excludes, following links, crossing mounts, hidden files, units,
  theme, cleanup rules (including your own), protected paths, and more.
- Optional tray icon, free-space history, low-space alerts, start with the
  system and "Scan with Moraina" in the file manager's context menu.
- Custom title bar with Mica on Windows 11; remembers its size and position.

## Development

Prerequisites:

- Go (the version in `go.mod`)
- Node.js ≥ 22.12 with npm
- The Wails CLI, pinned to the version in `go.mod`:
  `go install github.com/wailsapp/wails/v3/cmd/wails3@$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3)`
- Linux: `build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev libsoup-3.0-dev libx11-dev`

```sh
wails3 dev      # run with hot reload
wails3 build    # build bin/moraina(.exe)
wails3 package  # installer / app bundle for the current platform
```

After changing the Go API in `service.go`, the TypeScript bindings in
`frontend/bindings` are regenerated by `wails3 dev`/`build` (or
`wails3 generate bindings -clean=true -ts -i`); commit them, CI checks they
are up to date.

### Layout

| Path | What |
| --- | --- |
| `internal/scan` | Scanner, in-memory tree and the queries the UI runs |
| `internal/scan/list_*.go` | Per-OS directory listing (native `GetFileInformationByHandleEx` on Windows) |
| `internal/patterns` | Cleanup rule engine and its rules (`rules.json`) |
| `internal/diskmap` | Disk map: file extents and the volume bitmap per OS, fragmentation, advice |
| `internal/drive` | Drive type (SSD/HDD), bus, model and TRIM per OS |
| `internal/health` | Drive health per OS (NVMe log page, ATA SMART, smartctl JSON), its advice, history (`health.jsonl`) and alerts |
| `internal/fileops` | Reveal, open and move to trash, per OS |
| `internal/handover` | Hands a normal launch to a Moraina running as administrator (sealed requests over a named pipe) |
| `internal/volumes` | Lists drives / mount points per OS, with timeouts |
| `service.go` | The API the frontend calls, and the `scan:progress` event |
| `frontend/src` | React UI |
| `cmd/moraina-cli` | Command-line scanner and benchmark |

```sh
mkdir -p frontend/dist && touch frontend/dist/.keep   # once, if the frontend was never built
go test ./internal/... ./cmd/... ./tools/... .        # "." is the app itself (it embeds frontend/dist)
(cd frontend && npm run check)      # typecheck, lint, format, unit tests
```

On Linux without the GTK 4/WebKitGTK development packages, add
`-tags=purego` (Wails then loads GTK at run time instead of linking it), as
CI does.

### Lint, format and git hooks

Go uses [golangci-lint v2](https://golangci-lint.run) with a strict config
(`.golangci.yml`, including gofumpt and goimports); the frontend uses ESLint
(typescript-eslint `strictTypeChecked`, React hooks rules) and Prettier with
Tailwind class sorting. [lefthook](https://lefthook.dev) runs them as git
hooks: formatting and lint on staged files before each commit, and the full
checks (tests, lint for Windows/Linux/macOS, frontend check) before each push.

```sh
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
(cd frontend && npm ci)
go tool lefthook install       # once per clone

golangci-lint fmt ./... && golangci-lint run ./...
(cd frontend && npm run format && npm run check)
```

## Command-line tool

`moraina-cli` scans from the terminal (the GUI is a Windows GUI program and
cannot write to a console).

```sh
go install ./cmd/moraina-cli
moraina-cli scan --depth 2 --top 10 C:\Users            # aligned table
moraina-cli scan --json --files 20 /home > report.json  # nested JSON
moraina-cli scan --json --flat --depth -1 /data         # one entry per tree node
moraina-cli scan --csv --bom --depth -1 D:\ > disk.csv  # CSV for Excel
moraina-cli bench /usr                                  # time the scanner and GUI queries
moraina-cli version
```

Flags: `--depth N` (-1 = everything), `--top N` per folder, `--min-size 100MB`,
`--files N` largest files, `--mode size|alloc`, `--one-file-system=false`,
`--exclude node_modules` (repeatable; names, `*.tmp` patterns or absolute
paths), `--follow-links`, `--read-cloud`, `--quiet`. Run
`moraina-cli scan -h` for all.

- Output is streamed, so `--depth -1` works on very large trees.
- In CSV, names and paths starting with `= + - @`, tab or CR get a leading
  `'` so spreadsheets don't run them as formulas; `--bom` adds the UTF-8 byte
  order mark Excel needs.
- In the table and progress line, control characters in names are escaped.
- Exit codes: 0 ok, 1 error, 2 usage error, 130 interrupted (a second Ctrl-C
  force-quits).

## CI and releases

- **CI** (`.github/workflows/ci.yml`) runs on pull requests only, to save
  billed minutes (pushes are checked by the lefthook pre-push hook). PRs into
  staging: golangci-lint for Windows, Linux and macOS, the frontend check and
  build, `go test` on Linux. The release PR into master adds `go test` on
  Windows and macOS (with `-race`), a CLI smoke test and `wails3 build` per
  OS, failing if `frontend/bindings` or `go.mod`/`go.sum` are out of date.
- **Screenshots** (`.github/workflows/screenshots.yml`), by hand or after
  each release (called from `auto-release.yml`): builds the app in Wails'
  server mode (`go build -tags server`: no window, the interface and the Go
  services over HTTP; no updates, single instance lock, notifications,
  elevation or autostart changes), generates a demo home folder of sparse
  files (`tools/demofs`), and has Playwright take each view in light and
  dark (`tools/screenshots/run.mjs`). Changed PNGs come as a pull request
  from `bot/screenshots` into staging; opened with `GITHUB_TOKEN`, it starts
  no CI (it only touches `docs/screenshots`), and it needs "Allow GitHub
  Actions to create and approve pull requests" in the repository's Actions
  settings (without it the branch is pushed and the job links to it).
- Actions are pinned by commit SHA; Dependabot updates actions, Go modules
  and npm weekly.

## Releases and updates

- Work lands on **staging**; a pull request from staging into **master**
  (`branch-policy.yml` fails PRs into master from anywhere else) releases it.
- **Versions** are CalVer `YYYY.M.N` (UTC month, no leading zeros, N counts
  the month's releases from 0): `2026.12.0`, `2026.12.1`, `2027.1.0`.
  `git tag --list 'v*' | go run ./tools/nextversion` prints the next one.
- **On every push to master** `auto-release.yml` tags the commit `vYYYY.M.N`
  and calls `release.yml`, which stamps the version into the packages
  (`build/set-version.sh`) and both binaries, builds the AppImage, deb, rpm
  and Arch package, the Windows NSIS installer and portable exe, a universal
  macOS .app and CLI binaries for six platforms, and publishes them as the
  latest GitHub release with generated notes, `SHA256SUMS` and its signature
  `SHA256SUMS.sig`. A `v*` tag pushed by hand still makes a **draft** release.
- **The app updates itself** from those releases (Settings › Updates:
  automatic, notify only or off). It checks 30 s after starting and daily,
  downloads the file for its install (NSIS installer, portable exe, .app zip
  or AppImage), and installs it only if its checksum is in `SHA256SUMS` and
  that file is signed with the ed25519 key whose public half is committed in
  `internal/update/pubkey.go`. "Restart to update" reopens the open tabs; a
  per-machine install asks for administrator rights once. deb/rpm/Arch
  installs, unwritable locations and unsigned releases only get a notice with
  a link to the download page. Development builds, builds without
  `UPDATE_REPO`, and Moraina running as administrator never update. The
  updater reads releases without signing in, so it only sees them while the
  repository is public.
- **Signing key**: `go run ./tools/updatekey generate` prints a key pair. Put
  the private key in the repository secret `UPDATE_SIGNING_KEY` and the
  public key in `internal/update/pubkey.go`. Until then releases are
  published unsigned and the app only announces them.
- Locally: `build/set-version.sh 2026.12.0`, then
  `VERSION=2026.12.0 UPDATE_REPO=owner/name wails3 package`. Nothing is
  code-signed yet; the `release.yml` header lists the secrets needed.
- **macOS signing and permissions**: macOS ties Full Disk Access and the
  Automation permission for Finder (Move to Trash with "Put Back") to the
  app's code signature. The release .app is signed ad hoc, which identifies
  only the exact binary, so after every update macOS treats Moraina as a new
  app and the user has to grant both again (the old entry in System
  Settings › Privacy & Security stays switched on but no longer matches).
  Signing with a stable identity fixes that: a Developer ID Application
  certificate (also needed for notarization, so Gatekeeper does not warn),
  or at least the same self-signed code-signing certificate for every
  release. `build/darwin/Taskfile.yml` signs with the keychain identity in
  `MACOS_SIGN_IDENTITY` when it is set (with the hardened runtime and
  `build/darwin/Moraina.entitlements`), and ad hoc otherwise.

## Known issues and plans

See [TODO.md](TODO.md).

## License

MIT © 2026 KilianSen. See [LICENSE](LICENSE).
