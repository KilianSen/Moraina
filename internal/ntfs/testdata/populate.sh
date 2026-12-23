#!/usr/bin/env bash
# Runs inside the container started by mkfixtures.sh: makes one image,
# fills it through ntfs-3g, and writes /out/$name.raw.gz and
# /out/$name.golden.tsv.
set -euo pipefail
name=$1 size=$2 sector=$3 cluster=$4
img=/tmp/$name.raw
truncate -s "$size" "$img"
mkntfs -F -f -q -s "$sector" -c "$cluster" -L "$name" "$img" >/dev/null 2>&1
mkdir -p /mnt/v
ntfs-3g -o streams_interface=xattr "$img" /mnt/v
cd /mnt/v

# utf16hex STRING: the string as UTF-16LE, in hex.
utf16hex() { printf '%s' "$1" | iconv -f utf-8 -t utf-16le | od -An -tx1 -v | tr -d ' \n'; }
# le16/le32 N: N as little-endian hex.
le16() { printf '%02x%02x' $(($1 & 255)) $(($1 >> 8 & 255)); }
le32() { printf '%s%s' "$(le16 $(($1 & 65535)))" "$(le16 $(($1 >> 16 & 65535)))"; }
# reparse PATH TAG SUBST PRINT [FLAGS]: set a mount point (junction) or,
# with FLAGS, a symlink reparse point on PATH, which must be empty.
reparse() {
  local path=$1 tag=$2 subst print data
  subst=$(utf16hex "$3") print=$(utf16hex "$4")
  local sl=$((${#subst} / 2)) pl=$((${#print} / 2))
  if [ $# -ge 5 ]; then
    # symlink: offsets, flags, then the names (no terminators)
    data="$(le16 0)$(le16 $sl)$(le16 $sl)$(le16 $pl)$(le32 "$5")$subst$print"
  else
    # mount point: names each followed by a NUL
    data="$(le16 0)$(le16 $sl)$(le16 $((sl + 2)))$(le16 $pl)${subst}0000${print}0000"
  fi
  local dl=$((${#data} / 2))
  setfattr -h -n system.ntfs_reparse_data -v "0x$(le32 "$tag")$(le16 $dl)0000$data" "$path"
}

blk=/tmp/blk
head -c 4096 /dev/zero | tr '\0' 'x' >"$blk"

# A deep tree.
d=deep
for i in $(seq 1 40); do d="$d/level$i"; done
mkdir -p "$d"
echo deep >"$d/bottom.txt"

# Many files in a few folders (index allocation, a growing MFT), with data
# written in between so that the MFT gets fragmented.
mkdir -p many
for i in $(seq 1 12); do
  mkdir -p "many/d$i"
  for j in $(seq 1 150); do
    printf 'file %d %d\n' "$i" "$j" >"many/d$i/f$j.txt"
  done
  cat "$blk" "$blk" "$blk" >"many/filler$i.bin"
done

# Long and Unicode names.
mkdir -p names
long=$(printf 'L%.0s' $(seq 1 250))
echo long >"names/$long.txt"
echo unicode >"names/Grüße – 日本語 – 😀.txt"
mkdir -p "names/Ünïcödé dir ✓"
echo x >"names/Ünïcödé dir ✓/inner.txt"
echo dots >"names/name with spaces . and.dots"
echo upper >names/CASE.txt

# Hard links: in one folder, across folders, and many (so that the names
# spill into extension records).
mkdir -p links/a links/b links/many
head -c 10000 /dev/zero | tr '\0' 'h' >links/a/data.bin
ln links/a/data.bin links/a/data-again.bin
ln links/a/data.bin links/b/data.bin
head -c 5000 /dev/zero | tr '\0' 'm' >links/many/target.bin
for i in $(seq 1 120); do ln links/many/target.bin "links/many/link-with-a-longish-name-$i.bin"; done

# Reparse points: junctions, a volume mount point, symlinks.
mkdir -p reparse/target reparse/junction reparse/mountpoint
echo t >reparse/target/t.txt
reparse reparse/junction 0xA0000003 '\??\C:\reparse\target' 'C:\reparse\target'
reparse reparse/mountpoint 0xA0000003 '\??\Volume{01234567-89ab-cdef-0123-456789abcdef}\' ''
touch reparse/abs-link reparse/rel-link
mkdir -p reparse/dir-link
reparse reparse/abs-link 0xA000000C '\??\C:\reparse\target\t.txt' 'C:\reparse\target\t.txt' 0
reparse reparse/rel-link 0xA000000C 'target\t.txt' 'target\t.txt' 1
reparse reparse/dir-link 0xA000000C '..\names' '..\names' 1
ln -s target/t.txt reparse/posix-link # ntfs-3g's own symlink kind

# Sparse and (if the cluster size allows) compressed files.
mkdir -p sparse
truncate -s 20M sparse/holes.bin
dd if="$blk" of=sparse/holes.bin bs=4096 seek=1000 conv=notrunc status=none
dd if="$blk" of=sparse/holes.bin bs=4096 seek=3000 conv=notrunc status=none
truncate -s 1M sparse/empty-sparse.bin
mkdir -p compressed
setfattr -h -n system.ntfs_attrib_be -v 0x00000810 compressed 2>/dev/null || true
for i in 1 2 3; do head -c 200000 /dev/zero | tr '\0' 'c' >"compressed/c$i.txt"; done

# Alternate data streams.
mkdir -p ads
echo main >ads/file.txt
setfattr -n user.small -v "a small stream" ads/file.txt
head -c 50000 /dev/zero | tr '\0' 's' >/tmp/big
setfattr -n user.big -v "$(cat /tmp/big)" ads/file.txt
mkdir -p ads/dir
setfattr -n user.dirstream -v "on a folder" ads/dir

# A file with hundreds of fragments (attribute list, extension records):
# fill the volume with one-cluster files and a filler, free every other
# one-cluster file, grow the MFT and write a file into the holes.
mkdir -p frag/holes
hs=$cluster # big enough not to be resident
[ "$hs" -lt 2048 ] && hs=2048
head -c "$hs" /dev/zero | tr "\\0" f >/tmp/cblk
n=1500
[ "$cluster" -le 512 ] && n=3000
[ "$cluster" -ge 65536 ] && n=200
for i in $(seq 1 "$n"); do cp /tmp/cblk "frag/holes/h$i"; done
cat /dev/zero >frag/filler 2>/dev/null || true
for i in $(seq 1 2 "$n"); do rm "frag/holes/h$i"; done
# New files now make the MFT grow into the holes: a fragmented MFT.
mkdir -p frag/mft
for i in $(seq 1 $((n * 3 / 2))); do : >"frag/mft/m$i" 2>/dev/null || break; done
head -c $(((n / 2 - 40) * hs)) /dev/zero | tr '\0' a >frag/a.bin || true
rm frag/filler

# Small (resident) and empty files, and deleted ones.
mkdir -p small
: >small/empty
printf 'tiny' >small/tiny
head -c 600 /dev/zero | tr '\0' 'r' >small/resident
for i in $(seq 1 50); do echo gone >"small/deleted$i"; done
rm small/deleted*
touch -d '2001-02-03 04:05:06' small/tiny

# The golden listing: one line per path, as ntfs-3g reports it:
# inode type size blocks(512 B) links mtime path [-> target]
find . -mindepth 1 -printf '%i\t%y\t%s\t%b\t%n\t%T@\t%P\t%l\n' | LC_ALL=C sort -t$'\t' -k7 >/out/"$name".golden.tsv
getfattr -R -h -d -m 'user\.' . 2>/dev/null | grep -c '^user\.' >/tmp/ads.count || true
echo "streams: $(cat /tmp/ads.count)"
ntfsinfo -h >/dev/null 2>&1 || true

cd /
umount /mnt/v
ntfsinfo -m "$img" 2>/dev/null | grep -iE 'cluster size|mft record size|sector size|volume size' || true
ntfsinfo -i 0 "$img" 2>/dev/null | grep -iE 'runlist|Attribute List|attribute type' | head -20 || true
ntfsinfo -F /frag/a.bin "$img" 2>/dev/null | grep -iE 'attribute list|Dumping attribute' | head -8 || true
gzip -9 -c "$img" >/out/"$name".raw.gz
ls -la /out/"$name".raw.gz
