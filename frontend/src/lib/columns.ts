import { type Item, type Mode, sizeOf } from "./api";
import { formatBytes, formatPercent } from "./format";

/** An optional tree column (Settings > Display, or right-click on the tree's header). */
export type ColumnId = "folders" | "avgSize" | "saved" | "attributes" | "owner";

/** What the tree sorts each folder's children by (DiskService.RowsBy). */
export type SortKey = "size" | "dirs" | "avgSize" | "saved";

export interface ColumnDef {
  id: ColumnId;
  /** The header. */
  label: string;
  /** The name in the column chooser. */
  title: string;
  /** What the column shows: the header's tooltip and the chooser's hint. */
  description: string;
  width: number;
  /** The order the column sorts by, if it sorts. */
  sort?: SortKey;
  /** Left-aligned text rather than a right-aligned number. */
  text?: boolean;
}

/**
 * The optional columns, in the order shown (between Files and Modified). The
 * last ones go first when the pane is too narrow for all of them.
 */
export const OPTIONAL_COLUMNS: readonly ColumnDef[] = [
  {
    id: "folders",
    label: "Folders",
    title: "Folders",
    description: "How many folders a folder holds, all levels down.",
    width: 60,
    sort: "dirs",
  },
  {
    id: "avgSize",
    label: "Avg. file",
    title: "Average file size",
    description: "A folder's size divided by the number of files in it.",
    width: 72,
    sort: "avgSize",
  },
  {
    id: "saved",
    label: "Saved",
    title: "Compression savings",
    description:
      "How much less space a file or folder takes on disk than its size: compressed (NTFS, APFS, Btrfs) or sparse files, and hard links counted elsewhere. For a folder it is the net of everything in it.",
    width: 72,
    sort: "saved",
  },
  {
    id: "attributes",
    label: "Attr.",
    title: "Attributes",
    description: "Hidden, link, mount point, online-only, compressed, hard link.",
    width: 48,
    text: true,
  },
  {
    id: "owner",
    label: "Owner",
    title: "Owner",
    description: "Who owns the file or folder. Read from the disk for the rows on screen.",
    width: 104,
    text: true,
  },
];

const KNOWN = new Set<string>(OPTIONAL_COLUMNS.map((c) => c.id));

/** The known column IDs of a list from the settings, in display order. */
export function columnsOf(ids: readonly string[] | null | undefined): ColumnId[] {
  const set = new Set(ids?.filter((id) => KNOWN.has(id)));
  return OPTIONAL_COLUMNS.filter((c) => set.has(c.id)).map((c) => c.id);
}

/**
 * How much less a node allocates on disk than its size, or 0 (scan.Saved):
 * links, cloud placeholders and further hard links of a file allocate
 * nothing of their own, which saves nothing.
 */
export function savedOf(it: Item): number {
  if (it.link || (!it.isDir && (it.cloud || it.linked)) || it.alloc >= it.size) {
    return 0;
  }
  return it.size - it.alloc;
}

/** The savings worth showing: at least 1% of the size. */
export const showSaved = (it: Item, saved = savedOf(it)) => saved > 0 && saved * 100 >= it.size;

/** The average size of a folder's files, or null (a file, an empty folder). */
export function avgFileSize(it: Item, mode: Mode): number | null {
  return it.isDir && it.files > 0 ? Math.round(sizeOf(it, mode) / it.files) : null;
}

export interface Attribute {
  letter: string;
  label: string;
}

/** A node's attributes, as letters in a fixed order with what each means. */
export function attributesOf(it: Item): Attribute[] {
  const out: Attribute[] = [];
  if (it.hidden) {
    out.push({ letter: "H", label: "Hidden or system" });
  }
  if (it.link) {
    out.push({ letter: "L", label: it.followed ? "Link, followed" : "Link (symbolic link or junction)" });
  }
  if (it.mount && it.isDir) {
    out.push({ letter: "M", label: "Mount point (another drive)" });
  }
  if (it.cloud) {
    out.push({ letter: "O", label: "Online-only (cloud placeholder)" });
  }
  if (!it.isDir && showSaved(it)) {
    out.push({ letter: "C", label: "Compressed or sparse (smaller on disk)" });
  }
  if (it.linked) {
    out.push({ letter: "K", label: "Hard link (its data is counted on another name)" });
  }
  return out;
}

/** The tooltip of a Saved cell. */
export function savedTitle(it: Item, saved: number): string {
  return `${formatBytes(saved)} (${formatPercent(saved, it.size)}) less on disk than the size of ${formatBytes(it.size)}`;
}

/** An owner without its domain ("NT AUTHORITY\SYSTEM" → "SYSTEM"). */
export const shortOwner = (owner: string) => owner.slice(owner.lastIndexOf("\\") + 1);

/** A fixed column: its width and where it stands in the drop order. */
export interface Track {
  id: string;
  width: number;
}

/** The narrowest the name column gets. */
export const NAME_MIN = 160;
/**
 * The room kept for names before an optional column is shown: names
 * squeezed to their minimum by extras are worse than fewer extras.
 */
export const NAME_ROOM = 200;
/** Room the row takes besides its columns (insets and padding). */
const ROW_CHROME = 16;

/**
 * The columns that fit a pane `width` wide, in display order. `tracks` are
 * all wanted columns in display order; `dropOrder` lists the IDs that may
 * go, the first to go first; `extras` are the optional ones among them, which
 * fit only while names keep NAME_ROOM. A width of 0 (not measured yet, or
 * tests) keeps them all.
 */
export function fitColumns<T extends Track>(
  width: number,
  tracks: readonly T[],
  dropOrder: readonly string[],
  extras: ReadonlySet<string> = new Set(),
): T[] {
  if (width <= 0) {
    return [...tracks];
  }
  const dropped = new Set<string>();
  let total = ROW_CHROME + tracks.reduce((a, t) => a + t.width, 0);
  const fits = () => {
    const extra = tracks.some((t) => extras.has(t.id) && !dropped.has(t.id));
    return total + (extra ? NAME_ROOM : NAME_MIN) <= width;
  };
  for (const id of dropOrder) {
    if (fits()) {
      break;
    }
    const t = tracks.find((x) => x.id === id);
    if (t) {
      dropped.add(id);
      total -= t.width;
    }
  }
  return tracks.filter((t) => !dropped.has(t.id));
}
