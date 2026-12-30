# Test data

Captured on an Apple silicon Mac (macOS 27), every UUID replaced by zeros:

- `diskutil-info-root-snapshot.plist`: `diskutil info -plist /`, the
  signed system snapshot `/` is mounted from (MediaName is empty).
- `diskutil-info-apfs-container.plist`: `diskutil info -plist disk3`, its
  APFS container (the ParentWholeDisk), which names the drive.
