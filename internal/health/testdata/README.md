# Test data

All files here are **synthetic**: written by hand from smartctl's JSON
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
