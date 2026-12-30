<p align="center">
  <img src="build/linux/icons/256.png" width="112" height="112" alt="">
</p>

<h1 align="center">Moraina</h1>

<p align="center">A fast disk space analyzer for Windows, macOS and Linux.</p>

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
- **Private**: no telemetry, no accounts; the only network access is the update check (to GitHub, can be turned off).

<table>
  <tr>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/largest-files-dark.png"><img alt="Largest files" src="docs/screenshots/largest-files-light.png"></picture><br><sub>Largest files</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/grew-most-dark.png"><img alt="What grew since an earlier scan" src="docs/screenshots/grew-most-light.png"></picture><br><sub>Grew most</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/duplicates-dark.png"><img alt="Duplicate files" src="docs/screenshots/duplicates-light.png"></picture><br><sub>Duplicates</sub></td>
    <td width="25%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/cleanup-dark.png"><img alt="Cleanup insights" src="docs/screenshots/cleanup-light.png"></picture><br><sub>Cleanup</sub></td>
  </tr>
</table>

All features and more screenshots: [docs/FEATURES.md](docs/FEATURES.md).

## Install

Download from the [latest release](https://github.com/KilianSen/Moraina/releases/latest):

| System | File |
| --- | --- |
| Windows 10/11 x64 | `moraina-<version>-windows-amd64-setup.exe` (installer) or `…-windows-amd64-portable.exe` |
| macOS 12+ (Apple silicon and Intel) | `moraina-<version>-macos-universal.zip` |
| Debian 13 / Ubuntu 24.04+ | `moraina-<version>-linux-amd64.deb` |
| Fedora and others | `moraina-<version>-linux-x86_64.rpm` |
| Arch | `moraina-<version>-linux-x86_64.pkg.tar.zst` |
| Any Linux x86-64 | `moraina-<version>-linux-x86_64.AppImage` or `…-linux-amd64.tar.gz` |
| CLI only | `moraina-cli-<version>-<os>-<arch>`: `<os>` is `windows` (`.exe`), `linux` or `darwin` (macOS), `<arch>` `amd64` (x64) or `arm64` |

Not signed yet — see [docs/INSTALL.md](docs/INSTALL.md) for the first start.

## Usage

Pick a drive or folder; Ctrl+K (⌘K) opens the command palette, `?` lists the shortcuts. More in [docs/USAGE.md](docs/USAGE.md) and [docs/CLI.md](docs/CLI.md).

## Known limitations

- On macOS every update loses the Full Disk Access grant; there is no disk map on macOS.
- Elevated scans, drive health over USB bridges, network shares and macOS in
  general have had little testing on real hardware. Reports are welcome.

More in [TODO.md](TODO.md).

## Development and contributing

[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) (setup, build, layout) and [docs/RELEASING.md](docs/RELEASING.md) (CI, releases).
Pull requests go against **staging**; security problems privately, see [SECURITY.md](SECURITY.md).

## License

MIT © 2026 KilianSen, see [LICENSE](LICENSE); bundled libraries in
[THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).
