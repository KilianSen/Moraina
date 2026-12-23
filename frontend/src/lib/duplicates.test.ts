import { describe, expect, it } from "vitest";
import {
  allChosen,
  chooseInGroup,
  dirOf,
  inFolder,
  kept,
  markers,
  others,
  othersOfAll,
  othersOutside,
} from "./duplicates";

const g1 = {
  files: [
    { id: 1, path: "C:\\a\\x.bin", mtime: 100 },
    { id: 2, path: "C:\\b\\x.bin", mtime: 300 },
    { id: 3, path: "C:\\b\\c\\x.bin", mtime: 200 },
  ],
};
const g2 = {
  files: [
    { id: 4, path: "C:\\d\\y.bin", mtime: 50 },
    { id: 5, path: "C:\\e\\y.bin", mtime: 50 },
  ],
};

describe("duplicates", () => {
  it("keeps the newest or the oldest", () => {
    expect(kept(g1.files, "newest")?.id).toBe(2);
    expect(kept(g1.files, "oldest")?.id).toBe(1);
    expect(others(g1.files, "newest")).toEqual([1, 3]);
    expect(others(g1.files, "oldest")).toEqual([2, 3]);
    // Ties go to the first path, and exactly one copy is kept.
    expect(others(g2.files, "newest")).toEqual([5]);
    expect(others(g2.files, "oldest")).toEqual([5]);
    expect(othersOfAll([g1, g2], "newest")).toEqual([1, 3, 5]);
  });

  it("marks newest and oldest only when they differ", () => {
    expect(markers(g1.files)).toEqual({ newest: 2, oldest: 1 });
    expect(markers(g2.files)).toEqual({});
  });

  it("keeps the copies in a folder", () => {
    expect(othersOutside([g1, g2], "C:\\b", true)).toEqual([1]);
    expect(othersOutside([g1, g2], "c:\\B\\", true)).toEqual([1]);
    expect(othersOutside([g1, g2], "C:\\b\\c", false)).toEqual([1, 2]);
    // Not a prefix of the folder name: C:\b is not inside C:\bb.
    expect(inFolder("C:\\bb\\x", "C:\\b", true)).toBe(false);
    expect(inFolder("/home/u/x", "/home", false)).toBe(true);
    // A group with no copy there is left alone.
    expect(othersOutside([g2], "C:\\b", true)).toEqual([]);
  });

  it("finds the folder of a path", () => {
    expect(dirOf("C:\\b\\x.bin")).toBe("C:\\b");
    expect(dirOf("/x.bin")).toBe("/");
    expect(dirOf("C:\\pagefile.sys")).toBe("C:\\");
    expect(dirOf("/home/x")).toBe("/home");
  });

  it("tells when every copy is chosen", () => {
    expect(allChosen(g1, new Set([1, 2]))).toBe(false);
    expect(allChosen(g1, new Set([1, 2, 3, 9]))).toBe(true);
    expect(allChosen({ files: null }, new Set([1]))).toBe(false);
  });

  it("decides one group at a time", () => {
    expect(chooseInGroup(new Set([2, 5]), g1.files, "newest").sort()).toEqual([1, 3, 5]);
  });
});
