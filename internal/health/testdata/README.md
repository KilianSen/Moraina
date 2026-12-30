# Test data

All files here but the captured ones listed at the end are **synthetic**: written by hand from smartctl's JSON
output format (smartmontools 7.x, `smartctl -j -a`), not captured from real
drives. Model names are real product names so that the vendor-specific
rules (Samsung's attribute 177) are exercised; serial numbers are made up.

- `smartctl-nvme.json`: an NVMe SSD, healthy, 3% used.
- `smartctl-ata-ssd.json`: a Samsung SATA SSD with Wear_Leveling_Count and
  Total_LBAs_Written, exit status 0.
- `smartctl-ata-hdd-failing.json`: a hard disk with reallocated and pending
  sectors, SMART status failed, exit status 0x18 (DISK FAILING and a
  pre-fail attribute at threshold) plus 0x40 (error log entries).
- `smartctl-open-failed.json`: smartctl could not open the device
  (permission denied), exit status 2.
- `smartctl-standby.json`: the disk was asleep and `-n standby` left it so.

Self-tests (`smartctl -j -c -A -l selftest`), synthetic in the same way:

- `smartctl-selftest-ata-running.json`: a hard disk running an extended
  test, 60% remaining; one earlier short test passed.
- `smartctl-selftest-ata-failed.json`: a hard disk older than 65,536 hours
  (the log's hours wrap) whose last short test failed with a read failure
  at an LBA; exit status 0x80 (errors in the self-test log).
- `smartctl-selftest-nvme.json`: an NVMe SSD running an extended test, 40%
  done; an earlier extended test failed in segment 3.
- `smartctl-selftest-standby.json`: the disk was asleep, `-n standby` left
  it so.

macOS I/O counters, synthetic in the same way (written from the format of
`ioreg -r -c IOBlockStorageDriver -d 2 -l -w0 -a`, not captured on a Mac):

- `ioreg-blockstorage.plist`: an internal Apple SSD (disk0), an external
  hard disk in a USB enclosure (disk4), and a driver with no media below it
  (an empty card reader).

Captured on an Apple silicon Mac (macOS 27, internal APPLE SSD AP0512Z),
with the serial number replaced by `FAKESERIAL000001` and every UUID by
zeros:

- `ioreg-identity-apple-ssd.plist`: `ioreg -r -c IOBlockStorageDevice -d 7
  -l -w0 -a`, the drive's identity down to its APFS containers (disk3, the
  one `/` lies on, is synthesized on disk0s2).
- `ioreg-blockstorage-apple-ssd.plist`: `ioreg -r -c IOBlockStorageDriver
  -d 2 -l -w0 -a`, the I/O counters (the child IOMedia's BSD name is
  printed only with `-l`).
