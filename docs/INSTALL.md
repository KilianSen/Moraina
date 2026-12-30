# Installing Moraina

Back to the [README](../README.md).

Download the file for your system from the
[latest release](https://github.com/KilianSen/Moraina/releases/latest)
(`<version>` is the release, for example `2026.12.3`).

## Windows

Windows 10 or 11, x64 (runs emulated on Arm).

- `moraina-<version>-windows-amd64-setup.exe`: installer, into Program
  Files for all users (asks for administrator rights). It installs the
  WebView2 runtime if it is missing, and `moraina-cli.exe`; **Add
  Moraina to PATH** (ticked by default) puts its `bin` folder on the
  PATH: `moraina` (a small launcher that starts Moraina) and
  `moraina-cli`, in any terminal. Updates keep your choice; a silent
  (`/S`) install does not add it.
- `moraina-<version>-windows-amd64-portable.exe`: a single exe, nothing to
  install (needs the WebView2 runtime, which Windows 11 and up-to-date
  Windows 10 have).

The files are not code-signed yet, so SmartScreen may warn about an unknown
publisher: choose **More info › Run anyway**.

## macOS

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

To use `moraina` and `moraina-cli` in Terminal: **Settings › Integration ›
Command line › Install** (links them into `/usr/local/bin`; asks for an
administrator password).

### Full Disk Access

To scan the whole disk, give Moraina **Full Disk Access** (Moraina links
to the setting when folders were denied). Until releases are signed with a
stable identity, macOS treats each updated version as a new app: grant Full
Disk Access (and Finder automation, used for Move to Trash) again after an
update.

## Linux

x86-64:

- `moraina-<version>-linux-amd64.deb` (Debian 13, Ubuntu 24.04 or newer),
  `moraina-<version>-linux-x86_64.rpm` (Fedora and others),
  `moraina-<version>-linux-x86_64.pkg.tar.zst` (Arch): install with your
  package manager, which pulls in GTK 4 and WebKitGTK 6.0. They install
  `moraina` and `moraina-cli` in `/usr/bin`.
- `moraina-<version>-linux-x86_64.AppImage`: make it executable and run
  it; it updates itself. It does not register the `.moraina` file type:
  open saved scans from Moraina, or with "Open With" and the AppImage.
- `moraina-<version>-linux-amd64.tar.gz`: `moraina` and `moraina-cli`
  (put them on your PATH, e.g. `~/.local/bin`); needs GTK 4 and WebKitGTK
  6.0 installed (`libgtk-4-1 libwebkitgtk-6.0-4` on Debian and Ubuntu).

## Command-line tool only

`moraina-cli-<version>-<os>-<arch>`, a single binary, see [CLI.md](CLI.md).
`<os>` is `windows` (the file ends in `.exe`), `linux` or `darwin` (macOS);
`<arch>` is `amd64` (x64) or `arm64`.

## Checking downloads

Each release also has `SHA256SUMS` and its signature `SHA256SUMS.sig` for
checking the downloads.

## Updates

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

## Data and privacy

Moraina sends nothing anywhere: no telemetry, no accounts. The only network
access is the update check and download described above (which you can turn
off), and both go to GitHub only: its API (`api.github.com`) and its release
download servers. Beyond that, Moraina reads only the folders you choose to
scan and, locally, the health your drives report about themselves (SMART).

Settings, saved scans (`scans`), disk history, the duplicates' hash cache
(`duplicates-cache.bin`) and the window's place live in one folder:

| System | Folder |
| --- | --- |
| Windows | `%APPDATA%\Moraina` |
| macOS | `~/Library/Application Support/Moraina` |
| Linux | `~/.config/Moraina` (`$XDG_CONFIG_HOME`) |

Set `MORAINA_CONFIG_DIR` to use another folder (handy for testing; an
instance running as administrator or root ignores it). Delete the folder to
reset Moraina's settings and saved scans.
