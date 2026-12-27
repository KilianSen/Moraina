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

## What it does

- **Scans fast**: parallel, with live results; reads the NTFS master file table directly when run as administrator on Windows.
- **Shows where the space went**: tree with size bars, treemap, largest files, file types, age.
- **Counts honestly**: "Size" or "On disk", aware of cloud-only, compressed and sparse files and hard links.
- **Cleans up safely**: cleanup rules marked safe / rebuildable / review, duplicates, everything to the trash and confirmed.
- **Remembers**: saved scans reopen instantly; compare with an earlier scan to see what grew.
- **Drive health**: SMART verdicts, trends, self-tests, alerts; plus a disk map and free-space history.
- **Exports** to HTML, Excel, CSV or text; `moraina-cli` scans servers over SSH.

Full feature list: [docs/FEATURES.md](docs/FEATURES.md).

<table>
  <tr>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/largest-files-dark.png"><img alt="Largest files" src="docs/screenshots/largest-files-light.png"></picture><br><sub>Largest files</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/file-types-dark.png"><img alt="File types" src="docs/screenshots/file-types-light.png"></picture><br><sub>File types</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/age-dark.png"><img alt="Age of the files" src="docs/screenshots/age-light.png"></picture><br><sub>Age</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/grew-most-dark.png"><img alt="What grew since an earlier scan" src="docs/screenshots/grew-most-light.png"></picture><br><sub>Grew most</sub></td>
  </tr>
  <tr>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/duplicates-dark.png"><img alt="Duplicate files" src="docs/screenshots/duplicates-light.png"></picture><br><sub>Duplicates</sub></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/cleanup-dark.png"><img alt="Cleanup insights" src="docs/screenshots/cleanup-light.png"></picture><br><sub>Cleanup</sub></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/command-palette-dark.png"><img alt="Command palette" src="docs/screenshots/command-palette-light.png"></picture><br><sub>Command palette</sub></td>
  </tr>
</table>

## Install

Download from the [latest release](https://github.com/KilianSen/Moraina/releases/latest)
(`<version>` is e.g. `2026.12.3`):

| System | File |
| --- | --- |
| Windows 10/11 x64 | `moraina-<version>-windows-amd64-setup.exe` (installer) or `…-windows-amd64-portable.exe` |
| macOS 12+ (Apple silicon and Intel) | `moraina-<version>-macos-universal.zip` |
| Debian 13 / Ubuntu 24.04+ | `moraina-<version>-linux-amd64.deb` |
| Fedora and others | `moraina-<version>-linux-x86_64.rpm` |
| Arch | `moraina-<version>-linux-x86_64.pkg.tar.zst` |
| Any Linux x86-64 | `moraina-<version>-linux-x86_64.AppImage` or `…-linux-amd64.tar.gz` |
| CLI only | `moraina-cli-<version>-<os>-<arch>` (x64 and Arm64) |

- **Windows**: not code-signed yet; on a SmartScreen warning choose **More info › Run anyway**.
- **macOS**: not notarized yet; after the first blocked start choose **Open Anyway** in System Settings › Privacy & Security.
- **Linux**: packages pull in GTK 4 and WebKitGTK 6.0; for the tarball install `libgtk-4-1 libwebkitgtk-6.0-4`.

Details (Full Disk Access, checksums, updates, where data is stored):
[docs/INSTALL.md](docs/INSTALL.md).

## Usage

Pick a drive or folder on the start screen, drop one on the window, or use
"Scan with Moraina" in the file manager. The tree fills while the scan runs;
the view beside it follows the selected folder. Right-click for actions,
Ctrl+K (⌘K) for the command palette, `?` for all shortcuts.

Shortcuts and search syntax: [docs/USAGE.md](docs/USAGE.md).
Command-line tool: [docs/CLI.md](docs/CLI.md).

## Privacy

No telemetry, no accounts. The only network access is the update check and
download, both to GitHub, and it can be turned off.

## Development

Built with [Wails v3](https://v3.wails.io) (Go) and React 19, TypeScript and
Tailwind CSS v4. Needs Go (version in `go.mod`), Node.js 22.12+ and the
`wails3` CLI.

```sh
wails3 dev                                       # run with hot reload
go test ./internal/... ./cmd/... ./tools/... .   # Go tests
(cd frontend && npm ci && npm run check)         # typecheck, lint, format, unit tests
go tool lefthook install                         # git hooks run all of the above
```

Setup, build, lint and project layout: [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).
CI and releases: [docs/RELEASING.md](docs/RELEASING.md).

## Known limitations

- Not code-signed or notarized yet: SmartScreen and Gatekeeper warn, and on
  macOS every update loses the Full Disk Access grant.
- No disk map on macOS.
- Elevated scans, drive health over USB bridges, network shares and macOS in
  general have had little testing on real hardware. Reports are welcome.

More in [TODO.md](TODO.md).

## Contributing

Issues and pull requests are welcome; open pull requests against **staging**
(see [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#contributing)).
Security problems: please report privately, see [SECURITY.md](SECURITY.md).

## License

MIT © 2026 KilianSen, see [LICENSE](LICENSE); bundled libraries in
[THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).
Moraina was developed under the working name DiskVis.
Windows, macOS and other names are trademarks of their respective owners;
Moraina is not affiliated with or endorsed by them.
