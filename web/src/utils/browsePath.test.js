import { describe, it, expect } from "vitest";
import {
  pathToSegments,
  segmentsToPath,
  browseRouteParams,
  browseLocation,
  parseBrowseParams,
  resolveBrowseTarget,
} from "./browsePath";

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

describe("browse route params", () => {
  it("builds params from a namespace and a path", () => {
    expect(browseRouteParams("hebe", "/ceres/cool/slivova")).toEqual({
      ns: "hebe",
      path: ["ceres", "cool", "slivova"],
    });
    expect(browseRouteParams("hebe", "/")).toEqual({ ns: "hebe", path: [] });
  });

  it("builds a named location", () => {
    expect(browseLocation("hebe", "/a/b")).toEqual({
      name: "browse",
      params: { ns: "hebe", path: ["a", "b"] },
    });
  });

  it("refuses to build a URL without a namespace", () => {
    // An empty ns drops out of the URL and the first directory would be read
    // back as the namespace: /browse/data/run1.
    for (const ns of ["", undefined, null, 42]) {
      expect(() => browseRouteParams(ns, "/data/run1")).toThrow(/namespace/);
      expect(() => browseLocation(ns, "/data/run1")).toThrow(/namespace/);
      expect(() => browseLocation(ns, "/")).toThrow(/namespace/);
    }
  });

  it("parses params back", () => {
    expect(parseBrowseParams({ ns: "hebe", path: ["ceres", "cool"] })).toEqual({
      ns: "hebe",
      path: "/ceres/cool",
    });
    expect(parseBrowseParams(browseRouteParams("hebe", "/hebe/x"))).toEqual({
      ns: "hebe",
      path: "/hebe/x",
    });
  });

  it("parses a bare /browse", () => {
    expect(parseBrowseParams({})).toEqual({ ns: "", path: "/" });
    expect(parseBrowseParams({ ns: "", path: [] })).toEqual({ ns: "", path: "/" });
    expect(parseBrowseParams(undefined)).toEqual({ ns: "", path: "/" });
  });
});

describe("resolveBrowseTarget", () => {
  const context = [
    { name: "hebe", initialDir: "/data" },
    { name: "other", initialDir: "/scratch" },
  ];

  it("sends a bare /browse to the default namespace's initial directory", () => {
    expect(resolveBrowseTarget({ ns: "", path: "/" }, context)).toEqual({
      namespace: "hebe",
      path: "/data",
      unknownNamespace: false,
      canonical: false,
    });
  });

  it("sends a namespace without a path to the initial directory", () => {
    expect(resolveBrowseTarget({ ns: "hebe", path: "/" }, context)).toEqual({
      namespace: "hebe",
      path: "/data",
      unknownNamespace: false,
      canonical: false,
    });
  });

  it("treats /browse/<ns> as canonical when the initial directory is the root", () => {
    const rootContext = [{ name: "hebe", initialDir: "/" }];
    expect(resolveBrowseTarget({ ns: "hebe", path: "/" }, rootContext)).toMatchObject({
      path: "/",
      canonical: true,
    });
  });

  it("keeps a known namespace and path", () => {
    expect(resolveBrowseTarget({ ns: "hebe", path: "/hebe/x" }, context)).toEqual({
      namespace: "hebe",
      path: "/hebe/x",
      unknownNamespace: false,
      canonical: true,
    });
  });

  it("uses the initial directory of the namespace in the URL", () => {
    expect(resolveBrowseTarget({ ns: "other", path: "/" }, context)).toEqual({
      namespace: "other",
      path: "/scratch",
      unknownNamespace: false,
      canonical: false,
    });
  });

  it("flags an unknown namespace and falls back to the default", () => {
    expect(resolveBrowseTarget({ ns: "nope", path: "/x" }, context)).toEqual({
      namespace: "hebe",
      path: "/data",
      unknownNamespace: true,
      canonical: false,
    });
  });
});
