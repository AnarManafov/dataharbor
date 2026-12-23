import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { DownloadService } from "./downloadService";

const DOWNLOAD_URL = "https://dataharbor.test/api/v1/xrd/download";

const frames = () => [...document.querySelectorAll("iframe")];

// jsdom does not load frames, so the tests put the document in place that the
// browser would, and fire the event it would fire.
function loadInFrame(frame, doc) {
  Object.defineProperty(frame, "contentDocument", { configurable: true, get: () => doc });
  frame.dispatchEvent(new Event("load"));
}
function documentWith(text, url = DOWNLOAD_URL) {
  const doc = document.implementation.createHTMLDocument();
  doc.body.textContent = text;
  Object.defineProperty(doc, "URL", { value: url });
  return doc;
}

let submitted;

beforeEach(() => {
  vi.spyOn(console, "log").mockImplementation(() => {});
  submitted = [];
  vi.spyOn(HTMLFormElement.prototype, "submit").mockImplementation(function () {
    submitted.push({
      method: this.method,
      action: this.getAttribute("action"),
      target: this.target,
      fields: [...new FormData(this).entries()],
    });
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  document.body.replaceChildren();
});

describe("DownloadService", () => {
  it("requests a file in a hidden frame", () => {
    DownloadService.downloadFile("/data/a b.root", "a b.root", vi.fn());

    expect(frames()).toHaveLength(1);
    expect(frames()[0].hidden).toBe(true);
    expect(frames()[0].getAttribute("src")).toBe("/api/v1/xrd/download?path=%2Fdata%2Fa%20b.root");
  });

  it("reports the server's reason and removes the frame", () => {
    const onError = vi.fn();
    DownloadService.downloadFile("/data/a.root", "a.root", onError);

    loadInFrame(frames()[0], documentWith('{"code":429,"error":"Too many concurrent downloads."}'));

    expect(onError).toHaveBeenCalledExactlyOnceWith("Too many concurrent downloads.");
    expect(frames()).toHaveLength(0);
  });

  it.each([
    ["an HTML error page", () => documentWith("502 Bad Gateway")],
    ["JSON without a reason", () => documentWith('{"code":500}')],
    ["JSON that is not an object", () => documentWith("null")],
    ["a page the app may not read", () => null],
  ])("reports a generic reason for %s", (_, makeDocument) => {
    const onError = vi.fn();
    DownloadService.downloadFile("/data/a.root", "a.root", onError);

    loadInFrame(frames()[0], makeDocument());

    expect(onError).toHaveBeenCalledExactlyOnceWith(
      "the server did not accept the download request",
    );
  });

  it("reports nothing while the frame still has its initial empty document", () => {
    const onError = vi.fn();
    DownloadService.downloadFile("/data/a.root", "a.root", onError);

    loadInFrame(frames()[0], documentWith("", "about:blank"));

    expect(onError).not.toHaveBeenCalled();
    expect(frames()).toHaveLength(1);
  });

  it("gives concurrent requests their own frames and errors", () => {
    const onErrorA = vi.fn();
    const onErrorB = vi.fn();
    DownloadService.downloadFile("/data/a.root", "a.root", onErrorA);
    DownloadService.downloadFile("/data/b.root", "b.root", onErrorB);
    const [frameA, frameB] = frames();

    expect(frameA.name).not.toBe(frameB.name);
    expect(frameA.src).toContain("a.root");
    expect(frameB.src).toContain("b.root");

    loadInFrame(frameB, documentWith('{"error":"denied"}'));

    expect(onErrorA).not.toHaveBeenCalled();
    expect(onErrorB).toHaveBeenCalledExactlyOnceWith("denied");
    expect(frames()).toEqual([frameA]);
  });

  it("posts a batch request to its own frame", () => {
    const onError = vi.fn();
    DownloadService.downloadFile("/data/a.root", "a.root", vi.fn());
    DownloadService.downloadBatch("/data", ["a.root", "b.root"], onError);
    const batchFrame = frames()[1];

    expect(submitted).toEqual([
      {
        method: "post",
        action: "/api/v1/xrd/download/batch",
        target: batchFrame.name,
        fields: [
          ["basePath", "/data"],
          ["files", "a.root"],
          ["files", "b.root"],
        ],
      },
    ]);
    expect(document.querySelector("form")).toBeNull();

    loadInFrame(batchFrame, documentWith('{"error":"denied"}'));
    expect(onError).toHaveBeenCalledExactlyOnceWith("denied");
  });

  it("removes old frames on the next request, but none that may still wait", () => {
    vi.useFakeTimers();
    DownloadService.downloadFile("/data/a.root", "a.root", vi.fn());
    const [frameA] = frames();

    vi.advanceTimersByTime(60 * 60 * 1000);
    DownloadService.downloadFile("/data/b.root", "b.root", vi.fn());
    expect(frames()).toHaveLength(2);

    vi.advanceTimersByTime(90 * 60 * 1000);
    DownloadService.downloadFile("/data/c.root", "c.root", vi.fn());
    expect(frames()).toHaveLength(2);
    expect(frames()).not.toContain(frameA);
  });
});
