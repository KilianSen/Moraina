import { describe, expect, it } from "vitest";
import { displayName, displayParts, hasHiddenChars } from "./display";

describe("displayName", () => {
  it("leaves ordinary names alone", () => {
    for (const s of ["report.pdf", "Müller – Ölbild.jpg", "日本語.txt", "עברית.doc", "👩‍💻 notes.md", ""]) {
      expect(displayName(s)).toBe(s);
      expect(hasHiddenChars(s)).toBe(false);
    }
  });

  it("shows bidi overrides, isolates and marks", () => {
    expect(displayName("invoice\u202Efdp.exe")).toBe("invoice⟨U+202E⟩fdp.exe");
    expect(displayName("a\u202Ab\u202Cc")).toBe("a⟨U+202A⟩b⟨U+202C⟩c");
    expect(displayName("x\u2066y\u2069")).toBe("x⟨U+2066⟩y⟨U+2069⟩");
    expect(displayName("\u200E\u200F\u061C")).toBe("⟨U+200E⟩⟨U+200F⟩⟨U+061C⟩");
  });

  it("shows control characters", () => {
    expect(displayName("two\nlines")).toBe("two⟨U+000A⟩lines");
    expect(displayName("tab\there")).toBe("tab⟨U+0009⟩here");
    expect(displayName("\u0000\u001f\u007f\u0085\u009f")).toBe("⟨U+0000⟩⟨U+001F⟩⟨U+007F⟩⟨U+0085⟩⟨U+009F⟩");
    expect(displayName("a\u2028b")).toBe("a⟨U+2028⟩b");
  });

  it("works more than once (the regex is global)", () => {
    expect(displayName("a\u202Eb")).toBe("a⟨U+202E⟩b");
    expect(displayName("a\u202Eb")).toBe("a⟨U+202E⟩b");
    expect(hasHiddenChars("a\u202Eb")).toBe(true);
    expect(hasHiddenChars("a\u202Eb")).toBe(true);
  });

  it("splits into parts for styling", () => {
    expect(displayParts("plain")).toEqual([{ text: "plain", marker: false }]);
    expect(displayParts("\u202Eab\u202E")).toEqual([
      { text: "⟨U+202E⟩", marker: true },
      { text: "ab", marker: false },
      { text: "⟨U+202E⟩", marker: true },
    ]);
    expect(displayParts("in\u202Efdp.exe")).toEqual([
      { text: "in", marker: false },
      { text: "⟨U+202E⟩", marker: true },
      { text: "fdp.exe", marker: false },
    ]);
  });
});
