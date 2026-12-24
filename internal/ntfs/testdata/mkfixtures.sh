#!/usr/bin/env bash
# Builds the NTFS test images in this directory with ntfs-3g in Docker, and
# a golden listing of each as ntfs-3g sees it (golden.tsv). Run from any
# directory; needs Docker with FUSE (--device /dev/fuse).
#
#   internal/ntfs/testdata/mkfixtures.sh
#
# Images are written gzip-compressed (*.raw.gz); the tests decompress them.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
export MSYS_NO_PATHCONV=1 # Git Bash: keep /dev/fuse and container paths as they are

docker build -q -t moraina-ntfs3g - >/dev/null <<'DOCKER'
FROM ubuntu:24.04
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends ntfs-3g attr && rm -rf /var/lib/apt/lists/*
DOCKER

# name size sector cluster
configs=(
  "c4k 48M 512 4096"
  "c512 24M 512 512"
  "c64k 64M 4096 65536"
)
for c in "${configs[@]}"; do
  read -r name size sector cluster <<<"$c"
  echo "== $name"
  docker run --rm --memory 1g --device /dev/fuse --cap-add SYS_ADMIN --security-opt apparmor:unconfined \
    -v "$here:/out" moraina-ntfs3g bash /out/populate.sh "$name" "$size" "$sector" "$cluster"
done
