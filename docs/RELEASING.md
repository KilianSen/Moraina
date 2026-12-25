# Releasing

Notes for maintainers: how CI, versions, releases and the README
screenshots work. Contributors only need the
[Development](../README.md#development) section of the README.

## CI and releases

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
  packages listed under [Install](../README.md#install) and the CLI for six
  platforms, and publishes them as the latest release. The notes are the
  description of the staging-to-master pull request (attribution lines
  removed); a release without one gets GitHub's generated notes
  (`.github/release.yml`). Release builds restore no Go or npm cache. A job in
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

## Screenshots

`docs/screenshots` is generated: `tools/demofs` writes a believable home
folder of sparse files (a few hundred GB that take about 30 MB) and a scan
of it from three weeks earlier (for "Grew most"), and
`tools/screenshots/run.mjs` has Playwright scan it with a server build and
take every view in light and dark. The demo's times count back from a fixed
day and the server's and the page's clocks stand still (`MORAINA_FAKE_NOW`,
honoured only by server builds), so a rerun gives the same PNGs and the
workflow opens a pull request only when the interface changed. To take them yourself on Linux or WSL:
`wails3 task screenshots` (`DEMO=/home/demo` by default).

The [Screenshots workflow](../.github/workflows/screenshots.yml) does the same
after every release (or by hand) and opens a pull request from
`bot/screenshots` into staging when they changed. For that, turn on
**Settings › Actions › General › Allow GitHub Actions to create and approve
pull requests**; without it the branch is pushed and the job links to it.
