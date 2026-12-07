import { describe, it, expect } from "vitest";
import { escapeHtml } from "./escapeHtml";

describe("escapeHtml", () => {
  it("leaves a plain path unchanged", () => {
    expect(escapeHtml("/data/run 42/file.root")).toBe("/data/run 42/file.root");
  });

  it("escapes markup in a directory name", () => {
    expect(escapeHtml('/data/<img src=x onerror="alert(1)">')).toBe(
      "/data/&lt;img src=x onerror=&quot;alert(1)&quot;&gt;",
    );
  });

  it("escapes ampersands and single quotes", () => {
    expect(escapeHtml("a&b'c")).toBe("a&amp;b&#39;c");
  });
});
