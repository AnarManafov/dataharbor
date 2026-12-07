// Loads a directory listing and commits it only when the fetch succeeds and no
// newer load has started meanwhile. Keeping fetch and commit apart is what lets
// a failed navigation leave the current directory and its listing untouched.

/**
 * @param {Object} deps
 * @param {(path: string) => Promise<any>} deps.fetchListing - Fetches the
 *   listing of a directory. Rejects when the directory cannot be listed.
 * @param {(path: string, listing: any) => void} deps.commit - Applies a fetched
 *   listing as the current directory.
 * @returns {(path: string, options?: {isCurrent?: () => boolean}) => Promise<{status: 'loaded'} | {status: 'failed', error: any} | {status: 'stale'} | {status: 'cancelled'}>}
 *   `stale` means a newer load started before this one finished; its result,
 *   success or failure, was dropped. `isCurrent` is asked once the fetch has
 *   settled; when it answers false the result is dropped as well and the load
 *   is `cancelled`, e.g. because the navigation it was made for was cancelled.
 */
export function createDirectoryLoader({ fetchListing, commit }) {
  let latest = 0;

  return async function load(path, { isCurrent } = {}) {
    const id = ++latest;
    let listing;
    let error;
    let failed = false;
    try {
      listing = await fetchListing(path);
    } catch (e) {
      error = e;
      failed = true;
    }
    if (id !== latest) return { status: "stale" };
    if (isCurrent && !isCurrent()) return { status: "cancelled" };
    if (failed) return { status: "failed", error };
    commit(path, listing);
    return { status: "loaded" };
  };
}
