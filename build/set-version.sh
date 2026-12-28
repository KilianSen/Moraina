#!/usr/bin/env bash
# Stamps a version into build/config.yml and every generated build asset:
# the Windows version resource (windows/info.json) and manifest, the NSIS
# defines, the macOS Info.plist files, the MSIX manifests and the Linux
# nfpm config.
#
#   build/set-version.sh 2026.12.0      # release (CalVer YYYY.M.N, see
#                                       # .github/workflows/auto-release.yml)
#   build/set-version.sh 1.2.3          # any X.Y.Z works
#   build/set-version.sh 1.2.3-rc.1     # pre-release: assets get 1.2.3,
#                                       # deb/rpm get 1.2.3~rc.1 (nfpm semver)
#
# CalVer fits every format: each part is a plain number below 65536 (the
# Windows version resource and MSIX), and "2026.12.0" is valid semver (no
# leading zeros) for deb, rpm and Arch.
# Windows and macOS only accept numeric X.Y.Z versions, so anything after
# "-" or "+" goes only into the Linux packages. Run from anywhere; needs
# wails3 on PATH. The release workflow runs it before packaging.
set -euo pipefail

full=${1:?usage: build/set-version.sh X.Y.Z[-pre]}
numeric=${full%%[-+]*}
if [[ ! $numeric =~ ^[0-9]+\.[0-9]+\.[0-9]+$ || ! $full =~ ^[0-9A-Za-z.+-]+$ ]]; then
	echo "set-version: \"$full\" is not a version like 1.2.3 or 1.2.3-rc.1" >&2
	exit 1
fi

cd "$(dirname "$0")"

# sed -i.bak works with both GNU and BSD (macOS) sed.
sed -i.bak -E "s/^(  version: )\"[^\"]*\"/\1\"$numeric\"/" config.yml
rm config.yml.bak
grep -q "^  version: \"$numeric\"" config.yml || {
	echo "set-version: could not set info.version in build/config.yml" >&2
	exit 1
}

# update:build-assets regenerates nfpm.yaml from the Wails template, which
# would drop our maintainer and homepage changes: keep ours and stamp it.
cp linux/nfpm/nfpm.yaml linux/nfpm/nfpm.yaml.keep
(cd .. && wails3 task common:update:build-assets)
mv linux/nfpm/nfpm.yaml.keep linux/nfpm/nfpm.yaml
# It also writes the iOS project, which Moraina does not build.
rm -rf ios

# The template puts its own LSMinimumSystemVersion into the Info.plist
# files; stamp the one the macOS build targets (MACOS_MIN in
# darwin/Taskfile.yml).
macos_min=$(sed -nE "s/^  MACOS_MIN: '([0-9.]+)'.*/\1/p" darwin/Taskfile.yml)
[[ $macos_min =~ ^[0-9]+\.[0-9]+$ ]] || {
	echo "set-version: no MACOS_MIN in build/darwin/Taskfile.yml" >&2
	exit 1
}
for f in darwin/Info.plist darwin/Info.dev.plist; do
	sed -i.bak -E "/<key>LSMinimumSystemVersion<\/key>/{n;s/<string>[^<]*<\/string>/<string>$macos_min.0<\/string>/;}" "$f"
	rm "$f.bak"
	grep -A1 '<key>LSMinimumSystemVersion</key>' "$f" | grep -q "<string>$macos_min.0</string>" || {
		echo "set-version: could not set LSMinimumSystemVersion in build/$f" >&2
		exit 1
	}
done
sed -i.bak -E "s/^version: \"[^\"]*\"/version: \"$full\"/" linux/nfpm/nfpm.yaml
rm linux/nfpm/nfpm.yaml.bak

# The MSIX manifests are not generated; their versions have four parts.
for f in windows/msix/app_manifest.xml windows/msix/template.xml; do
	sed -i.bak -E "s/([[:space:]])Version=\"[0-9.]+\"/\1Version=\"$numeric.0\"/" "$f"
	rm "$f.bak"
done

echo "set-version: assets $numeric, Linux packages $full"
