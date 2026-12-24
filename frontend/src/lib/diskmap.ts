/**
 * Helpers of the disk map view (components/DiskMap.tsx): decoding the cells
 * the backend sends, laying them out in a grid, and their colors.
 */

/** What a cell shows: the values of internal/diskmap's Class. */
export const CellClass = {
  Free: 0,
  Unknown: 1,
  Used: 2,
  File: 3,
  Shared: 4,
  Fragmented: 5,
  Meta: 6,
} as const;
export type CellClass = (typeof CellClass)[keyof typeof CellClass];

/** Marks a file of the map that is not a node of the scan ($MFT). */
export const NO_NODE = 4294967295;

/** The most cells the map asks for. */
export const MAX_CELLS = 32768;
/** A cell's side and the gap between cells, in CSS pixels. */
export const CELL = 8;
export const GAP = 1;

/** What each class is called, in the legend and the tooltip, and what it means. */
export const CLASSES: { id: CellClass; label: string; hint: string }[] = [
  { id: CellClass.File, label: "Files", hint: "Files of the scan, each in one piece" },
  { id: CellClass.Fragmented, label: "Fragmented", hint: "Files of the scan in more than one piece" },
  { id: CellClass.Shared, label: "Shared", hint: "Data shared by several files (reflinks, snapshots)" },
  { id: CellClass.Meta, label: "Metadata", hint: "The filesystem's own structures (the NTFS master file table)" },
  { id: CellClass.Used, label: "Other files", hint: "In use, but not by a file of this scan" },
  { id: CellClass.Unknown, label: "Free or other", hint: "Free, or in use by files outside this scan" },
  { id: CellClass.Free, label: "Free", hint: "Nothing stored here" },
];

/** The classes the legend lists: with a volume bitmap, free and used space are told apart. */
export function legendClasses(hasBitmap: boolean): CellClass[] {
  return CLASSES.map((c) => c.id).filter((id) =>
    hasBitmap ? id !== CellClass.Unknown : id !== CellClass.Free && id !== CellClass.Used,
  );
}

export function classLabel(c: number): string {
  return CLASSES.find((x) => x.id === c)?.label ?? "Unknown";
}

const LIGHT: Record<CellClass, string> = {
  [CellClass.Free]: "#ffffff",
  [CellClass.Unknown]: "#dcdde1",
  [CellClass.Used]: "#9fa3ab",
  [CellClass.File]: "hsl(212 62% 54%)",
  [CellClass.Shared]: "hsl(268 48% 60%)",
  [CellClass.Fragmented]: "hsl(356 72% 52%)",
  [CellClass.Meta]: "hsl(166 56% 38%)",
};
const DARK: Record<CellClass, string> = {
  [CellClass.Free]: "#2e2e2e",
  [CellClass.Unknown]: "#3d3e42",
  [CellClass.Used]: "#6c7078",
  [CellClass.File]: "hsl(212 58% 52%)",
  [CellClass.Shared]: "hsl(268 45% 62%)",
  [CellClass.Fragmented]: "hsl(356 70% 56%)",
  [CellClass.Meta]: "hsl(166 50% 42%)",
};

/** The fill of a cell of class c; an unknown value draws as Unknown. */
export function classColor(c: number, dark: boolean): string {
  const palette: Partial<Record<number, string>> = dark ? DARK : LIGHT;
  return palette[c] ?? palette[CellClass.Unknown] ?? "";
}

/** The map's background, which shows through the gaps between cells. */
export const mapBackground = (dark: boolean) => (dark ? "#1a1a1a" : "#ebebeb");

/** Decodes a Go []byte, which arrives as base64; null or "" is empty. */
export function decodeBytes(b64: string | null | undefined): Uint8Array {
  if (!b64) {
    return new Uint8Array(0);
  }
  const s = atob(b64);
  const out = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) {
    out[i] = s.charCodeAt(i);
  }
  return out;
}

/** A grid of square cells: `pitch` is a cell's side plus the gap. */
export interface Grid {
  cols: number;
  rows: number;
  /** cols × rows, at most MAX_CELLS. */
  count: number;
  pitch: number;
}

/**
 * The grid of CELL-pixel cells that fills a width × height box; the cells
 * grow when that would be more than `max` of them.
 */
export function gridFor(width: number, height: number, max = MAX_CELLS): Grid {
  let pitch = CELL + GAP;
  const fit = (p: number) => ({
    cols: Math.max(0, Math.floor((width + GAP) / p)),
    rows: Math.max(0, Math.floor((height + GAP) / p)),
  });
  let { cols, rows } = fit(pitch);
  while (cols * rows > max) {
    pitch++;
    ({ cols, rows } = fit(pitch));
  }
  return { cols, rows, count: cols * rows, pitch };
}

/** Where the cells of a grid start, to center them in the box. */
export function gridOffset(grid: Grid, cells: number, width: number, height: number) {
  const rows = Math.ceil(cells / Math.max(1, grid.cols));
  const w = grid.cols * grid.pitch - GAP;
  const h = rows * grid.pitch - GAP;
  return { x: Math.max(0, Math.floor((width - w) / 2)), y: Math.max(0, Math.floor((height - h) / 2)) };
}

/** The cell at x, y (relative to the grid's start), or -1 off the cells. */
export function cellAt(grid: Grid, cells: number, x: number, y: number): number {
  if (x < 0 || y < 0 || grid.cols === 0) {
    return -1;
  }
  const col = Math.floor(x / grid.pitch);
  const row = Math.floor(y / grid.pitch);
  if (col >= grid.cols) {
    return -1;
  }
  const i = row * grid.cols + col;
  return i < cells ? i : -1;
}

/** "12.3%": the share of mapped bytes in fragmented files, as the backend gives it (0–100). */
export function formatFragmentation(percent: number): string {
  if (!Number.isFinite(percent) || percent <= 0) {
    return "0%";
  }
  if (percent < 0.1) {
    return "<0.1%";
  }
  return `${percent >= 10 ? percent.toFixed(0) : percent.toFixed(1)}%`;
}

/** How the backend divides the volume into cells (DiskMapCells). */
export interface CellLayout {
  count: number;
  /** Fine buckets the volume is summed in, each bucketBytes wide. */
  buckets: number;
  bucketBytes: number;
  total: number;
}

/**
 * The byte range of the volume cell `index` covers. Cells cover whole fine
 * buckets, so they differ by a bucket in width: the range is worked out as
 * the backend does (diskmap.Map.CellBytes), not as index × bytes per cell.
 */
export function cellRange(l: CellLayout, index: number): { from: number; to: number } {
  if (l.count <= 0 || l.buckets <= 0) {
    return { from: 0, to: 0 };
  }
  const lo = Math.floor((index * l.buckets) / l.count);
  const hi = Math.floor(((index + 1) * l.buckets) / l.count);
  return { from: lo * l.bucketBytes, to: Math.min(hi * l.bucketBytes, l.total) };
}

/**
 * The cell a key moves the keyboard cursor to in a grid of `cols` columns
 * and `count` cells, or null for a key that does not move it. Arrows move
 * by a cell or a row, Home and End to the start and end of the row,
 * Ctrl+Home and Ctrl+End to the first and last cell, Page Up and Page Down
 * by `page` rows.
 */
export function stepCell(
  index: number,
  key: string,
  cols: number,
  count: number,
  page = 8,
  ctrl = false,
): number | null {
  if (count <= 0 || cols <= 0) {
    return null;
  }
  const rowStart = index - (index % cols);
  let next: number;
  switch (key) {
    case "ArrowLeft":
      next = index - 1;
      break;
    case "ArrowRight":
      next = index + 1;
      break;
    case "ArrowUp":
      next = index - cols;
      break;
    case "ArrowDown":
      next = index + cols;
      break;
    case "PageUp":
      next = index - cols * page;
      break;
    case "PageDown":
      next = index + cols * page;
      break;
    case "Home":
      next = ctrl ? 0 : rowStart;
      break;
    case "End":
      next = ctrl ? count - 1 : rowStart + cols - 1;
      break;
    default:
      return null;
  }
  if ((key === "ArrowUp" || key === "PageUp") && next < 0) {
    next = index % cols; // the top row
  }
  if ((key === "ArrowDown" || key === "PageDown") && next >= count) {
    next = index; // no cell below
    while (next + cols < count) {
      next += cols;
    }
  }
  return Math.max(0, Math.min(count - 1, next));
}
