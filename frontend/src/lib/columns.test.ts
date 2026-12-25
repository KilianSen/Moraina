import { describe, expect, it } from "vitest";
import type { Item } from "./api";
import { attributesOf, avgFileSize, columnsOf, fitColumns, savedOf, shortOwner, showSaved } from "./columns";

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
