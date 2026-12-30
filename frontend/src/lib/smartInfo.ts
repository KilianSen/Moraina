import { type HealthData, HealthProtocol, type SmartAttribute } from "./api";
import { formatBytes, formatCount } from "./format";

/**
 * What the drive health figures mean: an explanation of each well-known
 * ATA SMART attribute and NVMe health log field, which direction is bad,
 * and their raw values formatted sensibly. The meanings follow the
 * smartmontools drive database and the makers' documents; where vendors
 * disagree, the caveat says so.
 */

/** Which way a value goes when the drive gets worse. */
export type Better = "lower" | "higher" | "info";

/** How an attribute's raw value is shown. */
type RawKind = "count" | "hours" | "temp" | "lba" | "vendor" | "percent";

export interface AttrInfo {
  /** A plain name. */
  name: string;
  /** What it measures. */
  what: string;
  /** Which direction of the raw value is worse ("info" when neither is). */
  better: Better;
  raw: RawKind;
  /** Vendor quirks worth knowing. */
  caveat?: string;
}

const PACKED =
  "The raw value is vendor-specific and often packed (several numbers in one), so it is not a count: go by the normalized value.";
const WEAR_NORM =
  "The normalized value counts down from 100 as the flash wears; the drive is out of its rating near 0.";

/** The well-known ATA SMART attributes, by ID. */
export const ATA_ATTRS: Record<number, AttrInfo> = {
  1: {
    name: "Read error rate",
    what: "Errors while reading from the platters.",
    better: "info",
    raw: "vendor",
    caveat: `${PACKED} Seagate drives show huge raw numbers here that are normal.`,
  },
  2: {
    name: "Throughput performance",
    what: "Overall throughput, as the drive measures it.",
    better: "higher",
    raw: "vendor",
  },
  3: {
    name: "Spin-up time",
    what: "How long the platters take to reach speed.",
    better: "info",
    raw: "vendor",
    caveat:
      "Raw is often milliseconds, sometimes packed. A normalized value falling over time hints at a tiring motor.",
  },
  4: { name: "Start/stop count", what: "How often the spindle started and stopped.", better: "info", raw: "count" },
  5: {
    name: "Reallocated sectors",
    what: "Sectors that went bad and were replaced with spares. Any at all is worth a backup; a growing number is a drive on its way out.",
    better: "lower",
    raw: "count",
  },
  7: {
    name: "Seek error rate",
    what: "Errors while positioning the heads.",
    better: "info",
    raw: "vendor",
    caveat: `${PACKED} Seagate's raw value counts seeks as well as errors.`,
  },
  8: { name: "Seek time performance", what: "Average seek performance.", better: "higher", raw: "vendor" },
  9: {
    name: "Power-on hours",
    what: "How long the drive has been powered on.",
    better: "info",
    raw: "hours",
    caveat: "Some drives count minutes or half-minutes; smartctl knows which.",
  },
  10: {
    name: "Spin retry count",
    what: "Spin-ups that needed more than one try: a sign of motor or power trouble.",
    better: "lower",
    raw: "count",
  },
  11: {
    name: "Calibration retry count",
    what: "Head calibrations that needed another try.",
    better: "lower",
    raw: "count",
  },
  12: { name: "Power cycles", what: "How often the drive was powered on.", better: "info", raw: "count" },
  13: {
    name: "Soft read error rate",
    what: "Read errors the drive corrected on its own.",
    better: "info",
    raw: "vendor",
  },
  22: {
    name: "Helium level",
    what: "The helium left in a sealed drive.",
    better: "higher",
    raw: "vendor",
    caveat: "Watch the normalized value: it drops as helium leaks.",
  },
  170: {
    name: "Reserved blocks",
    what: "Spare flash blocks still available.",
    better: "higher",
    raw: "vendor",
    caveat: "Vendor-specific; on many SSDs the normalized value is the share left.",
  },
  171: {
    name: "Program failures",
    what: "Flash writes that failed and were moved to other blocks.",
    better: "lower",
    raw: "count",
  },
  172: { name: "Erase failures", what: "Flash erases that failed.", better: "lower", raw: "count" },
  173: {
    name: "Wear leveling",
    what: "How evenly the flash is worn.",
    better: "info",
    raw: "vendor",
    caveat: WEAR_NORM,
  },
  174: {
    name: "Unexpected power losses",
    what: "Power lost without the drive being told first.",
    better: "info",
    raw: "count",
  },
  177: {
    name: "Wear leveling count",
    what: "Samsung's wear indicator.",
    better: "info",
    raw: "count",
    caveat: `${WEAR_NORM} The raw value is the average erase count of a block.`,
  },
  179: { name: "Used reserved blocks", what: "Spare blocks used up, across the drive.", better: "lower", raw: "count" },
  180: { name: "Unused reserved blocks", what: "Spare blocks still available.", better: "higher", raw: "count" },
  181: { name: "Program failures", what: "Flash writes that failed.", better: "lower", raw: "count" },
  182: { name: "Erase failures", what: "Flash erases that failed.", better: "lower", raw: "count" },
  183: {
    name: "Runtime bad blocks / SATA downshifts",
    what: "Blocks that went bad in use (Samsung), or links that fell back to a slower SATA speed (others).",
    better: "lower",
    raw: "count",
    caveat: "Its meaning differs by maker.",
  },
  184: {
    name: "End-to-end errors",
    what: "Data that got corrupted inside the drive between its cache and the media.",
    better: "lower",
    raw: "count",
  },
  187: {
    name: "Reported uncorrectable errors",
    what: "Reads the drive could not correct and reported to the computer as failed. Data may already be damaged.",
    better: "lower",
    raw: "count",
  },
  188: {
    name: "Command timeouts",
    what: "Commands that were aborted because the drive did not answer in time.",
    better: "lower",
    raw: "vendor",
    caveat:
      "Seagate packs three counters into the raw value; loose cables and power trouble raise it too, so it is not used for the verdict.",
  },
  189: {
    name: "High-fly writes",
    what: "Writes while the head flew higher than it should (shock, vibration).",
    better: "lower",
    raw: "count",
  },
  190: {
    name: "Airflow temperature",
    what: "The temperature of the air inside the drive.",
    better: "info",
    raw: "temp",
    caveat: "Some drives count 100 minus the temperature as the normalized value.",
  },
  191: { name: "G-sense errors", what: "Shocks the drive felt.", better: "lower", raw: "count" },
  192: {
    name: "Emergency retracts",
    what: "Times the heads were parked because the power went.",
    better: "info",
    raw: "count",
  },
  193: {
    name: "Load cycles",
    what: "How often the heads were parked and loaded again.",
    better: "info",
    raw: "count",
    caveat: "Laptop and green drives are rated for 300,000 to 600,000; aggressive power saving can wear this out fast.",
  },
  194: {
    name: "Temperature",
    what: "The drive's temperature.",
    better: "info",
    raw: "temp",
    caveat:
      "The raw value often packs the lowest and highest temperature seen as well; the lowest byte is the current one.",
  },
  195: {
    name: "Hardware ECC recovered",
    what: "Errors the drive's error correction repaired.",
    better: "info",
    raw: "vendor",
    caveat: PACKED,
  },
  196: {
    name: "Reallocation events",
    what: "How often sectors were remapped (successful or not).",
    better: "lower",
    raw: "count",
  },
  197: {
    name: "Pending sectors",
    what: "Sectors that could not be read and wait to be remapped when they are next written. If they read back fine later, the count drops again.",
    better: "lower",
    raw: "count",
  },
  198: {
    name: "Offline uncorrectable",
    what: "Sectors the drive's own surface scan could not read.",
    better: "lower",
    raw: "count",
  },
  199: {
    name: "Interface CRC errors",
    what: "Data garbled on its way through the cable or connector, not on the disk. Reseat or replace the cable if it keeps growing.",
    better: "lower",
    raw: "count",
    caveat: "The counter never goes down: only its growth matters.",
  },
  200: { name: "Write error rate", what: "Errors while writing.", better: "lower", raw: "vendor" },
  201: { name: "Soft read errors", what: "Off-track or soft read errors.", better: "lower", raw: "vendor" },
  202: {
    name: "Life used / data address marks",
    what: "Percentage of the rated life used (Crucial, Micron) or address mark errors (hard disks).",
    better: "info",
    raw: "vendor",
    caveat: "Its meaning differs by maker.",
  },
  220: {
    name: "Disk shift",
    what: "How far the platters shifted relative to the spindle (shock).",
    better: "lower",
    raw: "vendor",
  },
  222: { name: "Loaded hours", what: "Hours with the heads loaded.", better: "info", raw: "hours" },
  223: { name: "Load retries", what: "Head loads that needed another try.", better: "lower", raw: "count" },
  224: { name: "Load friction", what: "Friction when the heads load.", better: "lower", raw: "vendor" },
  226: { name: "Load-in time", what: "Time the heads take to load.", better: "info", raw: "vendor" },
  230: {
    name: "Head amplitude / life curve",
    what: "Head flying height (hard disks) or the flash's life curve (some SSDs).",
    better: "info",
    raw: "vendor",
    caveat: "Its meaning differs by maker.",
  },
  231: {
    name: "SSD life left",
    what: "The share of the rated life left.",
    better: "higher",
    raw: "vendor",
    caveat: "On some hard disks this is a temperature.",
  },
  232: {
    name: "Available reserved space",
    what: "Spare flash left, as a share of the original.",
    better: "higher",
    raw: "vendor",
  },
  233: {
    name: "Media wearout indicator",
    what: "Intel's (and others') wear indicator.",
    better: "info",
    raw: "vendor",
    caveat: WEAR_NORM,
  },
  234: {
    name: "Thermal throttling / vendor",
    what: "Vendor-specific: often how long the drive slowed down from heat.",
    better: "info",
    raw: "vendor",
  },
  235: {
    name: "Power-loss recovery",
    what: "Recoveries after an unexpected power loss.",
    better: "info",
    raw: "count",
  },
  240: { name: "Head flying hours", what: "Hours the heads spent over the platters.", better: "info", raw: "hours" },
  241: {
    name: "Data written",
    what: "Everything the computer has written to the drive.",
    better: "info",
    raw: "lba",
    caveat:
      "Counted in 512-byte sectors by most hard disks, Samsung and Crucial; in 32 MiB or GiB by others. Moraina converts it only where the unit is known.",
  },
  242: {
    name: "Data read",
    what: "Everything the computer has read from the drive.",
    better: "info",
    raw: "lba",
    caveat: "Units as for data written.",
  },
  246: {
    name: "Host sectors written",
    what: "Sectors the computer wrote (Crucial, Micron).",
    better: "info",
    raw: "count",
  },
  247: { name: "Host program pages", what: "Flash pages written for the computer.", better: "info", raw: "count" },
  248: {
    name: "Background program pages",
    what: "Flash pages the drive wrote on its own (garbage collection).",
    better: "info",
    raw: "count",
  },
  250: { name: "Read error retries", what: "Reads that needed another try.", better: "lower", raw: "count" },
  254: {
    name: "Free-fall events",
    what: "Times the drive sensed a fall and parked its heads.",
    better: "info",
    raw: "count",
  },
};

/** What a value's direction means, as a short hint. */
export const BETTER_TEXT: Record<Better, string> = {
  lower: "Lower is better",
  higher: "Higher is better",
  info: "Informational",
};

/** The low 32 bits: vendors put other things in the upper bytes of a counter. */
const low32 = (n: number) => (n > 0xffffffff ? n % 0x100000000 : n);

/** Hours as days or years: "26,280 h · 3.0 years". */
export function formatHours(h: number): string {
  if (!Number.isFinite(h) || h < 0) {
    return "–";
  }
  const days = h / 24;
  const span = days >= 365 ? `${(days / 365).toFixed(1)} years` : days >= 2 ? `${Math.floor(days)} days` : null;
  return span ? `${formatCount(h)} h · ${span}` : `${formatCount(h)} h`;
}

/**
 * An attribute's raw value, formatted for what it counts. h gives the data
 * written and read where the backend knew the unit of 241/242.
 */
export function formatRaw(a: SmartAttribute, h: Pick<HealthData, "dataWritten" | "dataRead">): string {
  const info = ATA_ATTRS[a.id];
  const smartctl = a.rawString?.length ? a.rawString : "";
  switch (info?.raw) {
    case "hours":
      return formatHours(low32(a.raw));
    case "temp": {
      const t = a.raw % 256;
      const range = /\(([^)]*)\)/.exec(smartctl);
      return range ? `${t} °C (${range[1] ?? ""})` : `${t} °C`;
    }
    case "lba": {
      const bytes = a.id === 241 ? h.dataWritten : a.id === 242 ? h.dataRead : null;
      return bytes !== null ? `${formatCount(a.raw)} · ${formatBytes(bytes)}` : smartctl || formatCount(a.raw);
    }
    case "count":
      return formatCount(low32(a.raw));
    case "percent":
      return `${low32(a.raw)}%`;
    case "vendor":
    case undefined:
      return smartctl || formatCount(a.raw);
  }
}

/** Whether a known attribute's raw count is worth a warning (a "lower is better" counter above 0). */
export function rawWarns(a: SmartAttribute): boolean {
  const info = ATA_ATTRS[a.id];
  return info?.better === "lower" && info.raw === "count" && low32(a.raw) > 0;
}

/** One field of the NVMe health log, as the detail table shows it. */
export interface NVMeField {
  key: string;
  name: string;
  value: string;
  what: string;
  better: Better;
  /** The value is worse than it should be. */
  bad?: boolean;
}

/** The NVMe critical warning bits, in words. */
const WARN_BITS: [number, string][] = [
  [1 << 0, "spare below threshold"],
  [1 << 1, "temperature outside limits"],
  [1 << 2, "reliability degraded"],
  [1 << 3, "read-only"],
  [1 << 4, "power-loss protection failed"],
  [1 << 5, "persistent memory unreliable"],
];

export function warningBits(cw: number): string {
  if (cw === 0) {
    return "None";
  }
  const parts = WARN_BITS.filter(([b]) => (cw & b) !== 0).map(([, t]) => t);
  return parts.length > 0 ? parts.join(", ") : `0x${cw.toString(16).padStart(2, "0")}`;
}

/** The NVMe health log of a drive, field by field, with what each means; empty for other drives. */
export function nvmeFields(h: HealthData): NVMeField[] {
  if (h.protocol !== HealthProtocol.ProtocolNVMe) {
    return [];
  }
  const out: NVMeField[] = [];
  const push = (f: NVMeField | null) => {
    if (f) {
      out.push(f);
    }
  };
  const cw = h.criticalWarning;
  push(
    cw === null
      ? null
      : {
          key: "cw",
          name: "Critical warning",
          value: warningBits(cw),
          what: "Bits the drive sets when something is seriously wrong: spare blocks used up, too hot or cold, reliability degraded, switched to read-only, power-loss protection failed.",
          better: "lower",
          bad: (cw & ~(1 << 1)) !== 0,
        },
  );
  push(
    h.temperature === null
      ? null
      : {
          key: "temp",
          name: "Composite temperature",
          value: `${h.temperature} °C${h.tempWarning ? ` (warning ${h.tempWarning} °C${h.tempCritical ? `, critical ${h.tempCritical} °C` : ""})` : ""}`,
          what: "The drive's overall temperature. Above its warning limit it may slow itself down to cool off; above the critical limit it may shut off.",
          better: "info",
        },
  );
  push(
    h.availableSpare === null
      ? null
      : {
          key: "spare",
          name: "Available spare",
          value: `${h.availableSpare}%${h.availableSpareThreshold ? ` (threshold ${h.availableSpareThreshold}%)` : ""}`,
          what: "Replacement blocks left, as a share of the original. Below the threshold the drive may switch to read-only.",
          better: "higher",
          bad: h.availableSpareThreshold !== null && h.availableSpare < h.availableSpareThreshold,
        },
  );
  push(
    h.percentUsed === null
      ? null
      : {
          key: "used",
          name: "Percentage used",
          value: `${h.percentUsed}%`,
          what: "How much of its rated endurance the drive has used, by its maker's estimate. It may pass 100%: the drive usually keeps working, but out of its rating.",
          better: "lower",
          bad: h.percentUsed >= 100,
        },
  );
  push(
    h.dataWritten === null
      ? null
      : {
          key: "written",
          name: "Data written",
          value: formatBytes(h.dataWritten),
          what: "Everything the computer has written (data units of 512,000 bytes, converted).",
          better: "info",
        },
  );
  push(
    h.dataRead === null
      ? null
      : {
          key: "read",
          name: "Data read",
          value: formatBytes(h.dataRead),
          what: "Everything the computer has read.",
          better: "info",
        },
  );
  push(
    h.powerOnHours === null
      ? null
      : {
          key: "poh",
          name: "Power-on hours",
          value: formatHours(h.powerOnHours),
          what: "How long the drive has been powered on.",
          better: "info",
        },
  );
  push(
    h.powerCycles === null
      ? null
      : {
          key: "cycles",
          name: "Power cycles",
          value: formatCount(h.powerCycles),
          what: "How often the drive was powered on.",
          better: "info",
        },
  );
  push(
    h.unsafeShutdowns === null
      ? null
      : {
          key: "unsafe",
          name: "Unsafe shutdowns",
          value: formatCount(h.unsafeShutdowns),
          what: "Power lost without the drive being told first (a crash, a power cut, a held power button). Usually harmless, but each risks the data being written.",
          better: "lower",
        },
  );
  push(
    h.mediaErrors === null
      ? null
      : {
          key: "media",
          name: "Media and data integrity errors",
          value: formatCount(h.mediaErrors),
          what: "Data the drive found it could not read back correctly. Should be 0.",
          better: "lower",
          bad: h.mediaErrors > 0,
        },
  );
  push(
    h.errorLogEntries === null
      ? null
      : {
          key: "errlog",
          name: "Error log entries",
          value: formatCount(h.errorLogEntries),
          what: "Entries in the drive's error log over its life. Often commands the drive rejected as invalid, which is harmless: alone, this is not a sign of failure.",
          better: "info",
        },
  );
  return out;
}
