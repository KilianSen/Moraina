import { describe, expect, it } from "vitest";
import { OTHER_SEGMENT, stackLabel, stackSegments } from "./stacked";

describe("stackSegments", () => {
  it("groups slivers under 1% and the unlisted rest into one other segment", () => {
    const segs = stackSegments(
      [
        { key: "a", size: 900 },
        { key: "b", size: 5 },
        { key: "c", size: 80 },
        { key: "d", size: 0 },
      ],
      15,
    );
    expect(segs.map((s) => s.key)).toEqual(["a", "c", OTHER_SEGMENT]);
    expect(segs[2]).toEqual({ key: OTHER_SEGMENT, size: 20, members: ["b"] });
  });
  it("draws nothing for an empty total", () => {
    expect(stackSegments([{ key: "a", size: 0 }])).toEqual([]);
  });
  it("has no other segment when nothing is small", () => {
    expect(stackSegments([{ key: "a", size: 1 }]).map((s) => s.key)).toEqual(["a"]);
  });
});

describe("stackLabel", () => {
  it("names the segments with their shares", () => {
    const segs = stackSegments([
      { key: "mp4", size: 700 },
      { key: "jpg", size: 295 },
      { key: "txt", size: 5 },
    ]);
    expect(stackLabel("Space by type", segs, (k) => `.${k}`)).toBe(
      "Space by type: .mp4 70%, .jpg 30%, other less than 1%",
    );
  });
});
