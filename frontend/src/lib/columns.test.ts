import { describe, expect, it } from "vitest";
import type { Item } from "./api";
import {
  COLUMN_GAP,
  attributesOf,
  avgFileSize,
  columnsOf,
  dateSamples,
  fitColumns,
  fitWidth,
  roughMeasure,
  savedOf,
  shortOwner,
  showSaved,
} from "./columns";

const item = (over: Partial<Item>): Item => ({
  id: 1,
  parent: 0,
  name: "x",
  isDir: false,
  size: 1000,
  alloc: 1000,
  files: 0,
  dirs: 0,
  mtime: 0,
  error: false,
  link: false,
  linkTarget: "",
  mount: false,
  hasChildren: false,
  depth: 1,
  expanded: false,
  parentSize: 0,
  more: 0,
  ...over,
});

describe("columns", () => {
  it("keeps known columns from the settings, in display order", () => {
    expect(columnsOf(["owner", "bogus", "folders"])).toEqual(["folders", "owner"]);
    expect(columnsOf(null)).toEqual([]);
  });

  it("counts savings like the backend (scan.Saved)", () => {
    expect(savedOf(item({ size: 1000, alloc: 400 }))).toBe(600);
    expect(savedOf(item({ size: 1000, alloc: 4096 }))).toBe(0); // slack
    expect(savedOf(item({ size: 1000, alloc: 0, cloud: true }))).toBe(0);
    expect(savedOf(item({ size: 1000, alloc: 0, linked: true }))).toBe(0);
    expect(savedOf(item({ size: 1000, alloc: 0, link: true }))).toBe(0);
    expect(savedOf(item({ isDir: true, size: 1000, alloc: 0, cloud: true }))).toBe(1000);
    // Below 1% of the size it is not worth a cell.
    expect(showSaved(item({ size: 100_000, alloc: 99_950 }))).toBe(false);
    expect(showSaved(item({ size: 100_000, alloc: 90_000 }))).toBe(true);
  });

  it("averages a folder's files only", () => {
    expect(avgFileSize(item({ isDir: true, size: 1000, alloc: 2000, files: 4 }), "size")).toBe(250);
    expect(avgFileSize(item({ isDir: true, size: 1000, alloc: 2000, files: 4 }), "alloc")).toBe(500);
    expect(avgFileSize(item({ isDir: true, files: 0 }), "size")).toBeNull();
    expect(avgFileSize(item({}), "size")).toBeNull();
  });

  it("lists attributes as letters in a fixed order", () => {
    const letters = (over: Partial<Item>) =>
      attributesOf(item(over))
        .map((a) => a.letter)
        .join("");
    expect(letters({})).toBe("");
    expect(letters({ hidden: true, link: true })).toBe("HL");
    expect(letters({ cloud: true, alloc: 0 })).toBe("O");
    expect(letters({ alloc: 500 })).toBe("C");
    expect(letters({ linked: true, alloc: 0 })).toBe("K");
    expect(letters({ isDir: true, mount: true })).toBe("M");
  });

  it("drops the optional columns first, then Modified and Files, when narrow", () => {
    const tracks = [
      { id: "size", width: 84 },
      { id: "share", width: 96 },
      { id: "files", width: 72 },
      { id: "folders", width: 60 },
      { id: "owner", width: 104 },
      { id: "modified", width: 92 },
    ];
    const order = ["owner", "folders", "modified", "files"];
    const extras = new Set(["folders", "owner"]);
    const ids = (w: number) => fitColumns(w, tracks, order, extras).map((t) => t.id);
    expect(ids(0)).toEqual(tracks.map((t) => t.id)); // not measured yet
    expect(ids(2000)).toEqual(["size", "share", "files", "folders", "owner", "modified"]);
    expect(ids(650)).toEqual(["size", "share", "files", "folders", "modified"]);
    // Without room for names next to an extra, the extras go, the defaults stay.
    expect(ids(540)).toEqual(["size", "share", "files", "modified"]);
    expect(ids(450)).toEqual(["size", "share", "files"]);
    expect(ids(300)).toEqual(["size", "share"]);
  });

  it("shortens owners to the account", () => {
    expect(shortOwner("NT AUTHORITY\\SYSTEM")).toBe("SYSTEM");
    expect(shortOwner("alice")).toBe("alice");
  });
});

describe("column widths", () => {
  const measure = roughMeasure(13);
  const count = (locale: string) => new Intl.NumberFormat(locale);
  const date = (locale: string) => {
    const f = new Intl.DateTimeFormat(locale, { year: "numeric", month: "short", day: "numeric", timeZone: "UTC" });
    return (unix: number) => f.format(new Date(unix * 1000));
  };

  it("fits counts in the millions with German separators", () => {
    const text = count("de-DE").format(9_871_915);
    expect(text).toBe("9.871.915");
    const w = fitWidth([text], 72, measure);
    expect(w).toBeGreaterThanOrEqual(Math.ceil(measure(text) + COLUMN_GAP));
    expect(w).toBeGreaterThan(72);
    // A billion files still fits, and small counts keep the default.
    expect(fitWidth([count("de-DE").format(1_234_567_890)], 72, measure)).toBeGreaterThan(w);
    expect(fitWidth([count("de-DE").format(42)], 72, measure)).toBe(72);
  });

  it("measures digits as zeros, so the width only changes with the digit count", () => {
    expect(fitWidth(["1.111.111"], 0, measure)).toBe(fitWidth(["9.999.999"], 0, measure));
  });

  it("fits the longest short date of the locale", () => {
    for (const locale of ["de-DE", "fr-FR", "ja-JP", "en-US"]) {
      const samples = dateSamples(date(locale));
      expect(samples).toHaveLength(12);
      const w = fitWidth(samples, 92, measure);
      for (const s of samples) {
        expect(measure(s) + COLUMN_GAP).toBeLessThanOrEqual(w);
      }
    }
    // "28. Sept. 2026" is wider than the old fixed 92 px.
    expect(date("de-DE")(Date.UTC(2026, 8, 28) / 1000)).toBe("28. Sept. 2026");
    expect(fitWidth(dateSamples(date("de-DE")), 92, measure)).toBeGreaterThan(92);
    expect(fitWidth(dateSamples(date("ja-JP")), 92, measure)).toBeGreaterThan(92);
  });
});
