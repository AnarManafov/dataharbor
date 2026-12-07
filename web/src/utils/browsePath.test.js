import { describe, it, expect } from "vitest";
import { pathToSegments, segmentsToPath } from "./browsePath";

const roundTrip = (p) => segmentsToPath(pathToSegments(p));

describe("pathToSegments", () => {
  it("splits a plain path", () => {
    expect(pathToSegments("/ceres/cool/slivova")).toEqual(["ceres", "cool", "slivova"]);
  });

  it("returns an empty array for root and empty input", () => {
    expect(pathToSegments("/")).toEqual([]);
    expect(pathToSegments("")).toEqual([]);
  });

  it("drops double and trailing slashes", () => {
    expect(pathToSegments("//a///b//")).toEqual(["a", "b"]);
    expect(pathToSegments("/a/b/")).toEqual(["a", "b"]);
  });

  it("does not URI-encode segments", () => {
    expect(pathToSegments("/a b/x#y/q?r/100%/Größe/日本語")).toEqual([
      "a b", "x#y", "q?r", "100%", "Größe", "日本語",
    ]);
  });
});

describe("segmentsToPath", () => {
  it("builds an absolute path", () => {
    expect(segmentsToPath(["a", "b"])).toBe("/a/b");
  });

  it("returns root for empty input", () => {
    expect(segmentsToPath([])).toBe("/");
    expect(segmentsToPath(undefined)).toBe("/");
    expect(segmentsToPath(null)).toBe("/");
    expect(segmentsToPath("")).toBe("/");
  });

  it("drops empty segments", () => {
    expect(segmentsToPath(["", "a", "", "b", ""])).toBe("/a/b");
  });

  it("accepts a string input split on '/'", () => {
    expect(segmentsToPath("a/b/c")).toBe("/a/b/c");
    expect(segmentsToPath("/a//b/")).toBe("/a/b");
  });
});

describe("round trip", () => {
  it.each([
    ["/", "/"],
    ["/ceres/cool/slivova", "/ceres/cool/slivova"],
    ["/my dir/file name.txt", "/my dir/file name.txt"],
    ["/x#y", "/x#y"],
    ["/q?r", "/q?r"],
    ["/100%/%2F", "/100%/%2F"],
    ["/Größe/日本語", "/Größe/日本語"],
    ["//a//b//", "/a/b"],
    ["/a/b/", "/a/b"],
    ["", "/"],
  ])("%j -> %j", (input, expected) => {
    expect(roundTrip(input)).toBe(expected);
  });
});
