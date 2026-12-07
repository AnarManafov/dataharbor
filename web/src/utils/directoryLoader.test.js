import { describe, it, expect, vi } from "vitest";
import { createDirectoryLoader } from "./directoryLoader";

// A fetch whose promises the test settles by hand, keyed by path.
function deferredFetch() {
  const pending = {};
  const fetchListing = vi.fn(
    (path) =>
      new Promise((resolve, reject) => {
        pending[path] = { resolve, reject };
      }),
  );
  return { fetchListing, pending };
}

describe("createDirectoryLoader", () => {
  it("commits the listing when the fetch succeeds", async () => {
    const commit = vi.fn();
    const load = createDirectoryLoader({
      fetchListing: async (path) => ({ items: [path] }),
      commit,
    });

    await expect(load("/data")).resolves.toEqual({ status: "loaded" });
    expect(commit).toHaveBeenCalledExactlyOnceWith("/data", { items: ["/data"] });
  });

  it("fetches once per load", async () => {
    const fetchListing = vi.fn(async () => ({}));
    const load = createDirectoryLoader({ fetchListing, commit: vi.fn() });

    await load("/data");
    expect(fetchListing).toHaveBeenCalledExactlyOnceWith("/data");
  });

  it("does not commit when the fetch fails, and reports the error", async () => {
    const commit = vi.fn();
    const error = new Error("permission denied");
    const load = createDirectoryLoader({
      fetchListing: async () => {
        throw error;
      },
      commit,
    });

    await expect(load("/secret")).resolves.toEqual({ status: "failed", error });
    expect(commit).not.toHaveBeenCalled();
  });

  it("drops a slow response that a newer load has superseded", async () => {
    const commit = vi.fn();
    const { fetchListing, pending } = deferredFetch();
    const load = createDirectoryLoader({ fetchListing, commit });

    const first = load("/slow");
    const second = load("/fast");
    pending["/fast"].resolve("fast listing");
    pending["/slow"].resolve("slow listing");

    await expect(second).resolves.toEqual({ status: "loaded" });
    await expect(first).resolves.toEqual({ status: "stale" });
    expect(commit).toHaveBeenCalledExactlyOnceWith("/fast", "fast listing");
  });

  it("reports a superseded failure as stale, not failed", async () => {
    const commit = vi.fn();
    const { fetchListing, pending } = deferredFetch();
    const load = createDirectoryLoader({ fetchListing, commit });

    const first = load("/denied");
    const second = load("/ok");
    pending["/denied"].reject(new Error("permission denied"));
    pending["/ok"].resolve("ok listing");

    await expect(first).resolves.toEqual({ status: "stale" });
    await expect(second).resolves.toEqual({ status: "loaded" });
    expect(commit).toHaveBeenCalledExactlyOnceWith("/ok", "ok listing");
  });

  it("keeps working after a failure", async () => {
    const commit = vi.fn();
    const fetchListing = vi
      .fn()
      .mockRejectedValueOnce(new Error("permission denied"))
      .mockResolvedValueOnce("listing");
    const load = createDirectoryLoader({ fetchListing, commit });

    await load("/denied");
    await expect(load("/data")).resolves.toEqual({ status: "loaded" });
    expect(commit).toHaveBeenCalledExactlyOnceWith("/data", "listing");
  });
});

describe("createDirectoryLoader with isCurrent", () => {
  it("commits when the caller is still current", async () => {
    const commit = vi.fn();
    const load = createDirectoryLoader({ fetchListing: async () => "listing", commit });

    await expect(load("/data", { isCurrent: () => true })).resolves.toEqual({ status: "loaded" });
    expect(commit).toHaveBeenCalledExactlyOnceWith("/data", "listing");
  });

  it("drops the listing when the caller is no longer current", async () => {
    const commit = vi.fn();
    const { fetchListing, pending } = deferredFetch();
    const load = createDirectoryLoader({ fetchListing, commit });
    let current = true;

    const result = load("/slow", { isCurrent: () => current });
    current = false;
    pending["/slow"].resolve("slow listing");

    await expect(result).resolves.toEqual({ status: "cancelled" });
    expect(commit).not.toHaveBeenCalled();
  });

  it("does not report a failure once the caller is no longer current", async () => {
    const { fetchListing, pending } = deferredFetch();
    const load = createDirectoryLoader({ fetchListing, commit: vi.fn() });

    const result = load("/denied", { isCurrent: () => false });
    pending["/denied"].reject(new Error("permission denied"));

    await expect(result).resolves.toEqual({ status: "cancelled" });
  });

  it("reports a superseded load as stale even when the caller is no longer current", async () => {
    const commit = vi.fn();
    const { fetchListing, pending } = deferredFetch();
    const load = createDirectoryLoader({ fetchListing, commit });

    const first = load("/slow", { isCurrent: () => false });
    const second = load("/fast");
    pending["/slow"].resolve("slow listing");
    pending["/fast"].resolve("fast listing");

    await expect(first).resolves.toEqual({ status: "stale" });
    await expect(second).resolves.toEqual({ status: "loaded" });
    expect(commit).toHaveBeenCalledExactlyOnceWith("/fast", "fast listing");
  });
});
