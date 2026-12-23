import { describe, expect, it } from "vitest";
import { filterValue, keyOf, removeRange, setFilter, tokens } from "./searchQuery";

describe("tokens", () => {
  it("splits at spaces outside quotes", () => {
    expect(tokens(' *.iso  path:"Program Files" -x ')).toEqual([
      { text: "*.iso", start: 1, end: 6 },
      { text: 'path:"Program Files"', start: 8, end: 28 },
      { text: "-x", start: 29, end: 31 },
    ]);
  });
  it("handles an empty query", () => {
    expect(tokens("   ")).toEqual([]);
  });
});

describe("keyOf", () => {
  it("finds keys before an operator", () => {
    expect(keyOf("size>1GB")).toBe("size");
    expect(keyOf("-Type:video")).toBe("type");
    expect(keyOf("modified<2025")).toBe("modified");
    expect(keyOf("report")).toBe("");
    expect(keyOf("*.iso")).toBe("");
  });
});

describe("setFilter", () => {
  it("appends a new term", () => {
    expect(setFilter("report", "size", "size>1GB")).toBe("report size>1GB");
    expect(setFilter("", "kind", "is:file")).toBe("is:file");
  });
  it("replaces the term in place", () => {
    expect(setFilter("a size>1GB b", "size", "size>10MB")).toBe("a size>10MB b");
    expect(setFilter("a age>1y b", "modified", "newer:30d")).toBe("a newer:30d b");
  });
  it("removes all terms of the filter", () => {
    expect(setFilter("size>1GB a size<2GB", "size", "")).toBe("a");
  });
  it("leaves other is: terms to their controls", () => {
    expect(setFilter("is:tagged is:folder", "kind", "is:file")).toBe("is:tagged is:file");
    expect(setFilter("is:tagged is:folder", "cleanup", "safety:safe")).toBe("safety:safe is:folder");
    expect(setFilter("type:file type:video", "type", "type:audio")).toBe("type:file type:audio");
  });
  it("keeps quoted values intact", () => {
    expect(setFilter('path:"a  b" x', "size", "size>1MB")).toBe('path:"a  b" x size>1MB');
  });
});

describe("filterValue", () => {
  it("returns the owned term", () => {
    expect(filterValue("x is:folder", "kind")).toBe("is:folder");
    expect(filterValue("x is:tagged", "kind")).toBe("");
    expect(filterValue("x is:tagged", "cleanup")).toBe("is:tagged");
    expect(filterValue("x older:1y", "modified")).toBe("older:1y");
  });
});

describe("removeRange", () => {
  it("removes a term and the doubled space", () => {
    expect(removeRange("a size>1GB b", 2, 10)).toBe("a b");
  });
});

describe("setFilter with odd spacing", () => {
  it("inserts at the right place", () => {
    expect(setFilter("  a   size>1GB  b", "size", "size<1MB")).toBe("a size<1MB b");
  });
});
