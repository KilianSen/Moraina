# Security policy

## Supported versions

Only the latest release is supported. Moraina updates itself by default
(**Settings › Updates**), so fixes reach users through a new release; there
are no backports to older versions.

## Reporting a vulnerability

Please report security problems privately through GitHub's private
vulnerability reporting:
<https://github.com/KilianSen/Moraina/security/advisories/new>.
Do not open a public issue for them.

Please include:

- the Moraina version (**Settings › Updates**, or `moraina-cli --version`)
  and the operating system and its version;
- how Moraina was installed (installer, portable exe, macOS app, AppImage,
  deb, rpm, Arch, tar.gz, CLI) and whether it ran elevated (as
  administrator or root);
- what an attacker needs (a local account, a file they can place, a network
  position) and what they gain;
- steps to reproduce, ideally with a proof of concept (a crafted file, a
  folder layout, a script).

Moraina is maintained by one person in their spare time. You can expect a
first answer within a week. Once a fix is released, the advisory is
published, crediting you unless you prefer otherwise.

## Scope

In scope, for example:

- **Updates**: Moraina installing a file that is not listed in a release's
  `SHA256SUMS` with a valid signature, or downloading an update from
  anywhere but GitHub. Updates are verified with an ed25519 signature over
  `SHA256SUMS`, checked against the public key built into the app.
- **Elevated mode**: a program or file of a normal user making an elevated
  Moraina (administrator or root) read, show, open or move to the trash
  something that user could not access themselves, for example through a
  crafted `.moraina` file, the hand-over of a launch to a running elevated
  instance, or junctions and symbolic links.
- **Saved scans**: getting around the seal that keeps a modified or foreign
  `.moraina` file view-only.
- **Trash**: moving an item to the trash although the protection rules
  refuse it.
- **Parsing untrusted data**: memory-safety or logic bugs when reading NTFS
  structures, saved scans or `smartctl` output.

Out of scope:

- Missing code signing or notarization (a known gap, see
  [Known limitations](README.md#known-limitations)).
- Attacks that need an already compromised administrator or root account.
- Denial of service by scanning very large or very slow folders.
