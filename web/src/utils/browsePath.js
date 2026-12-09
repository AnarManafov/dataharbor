// Conversion between a filesystem path and the segments of the `browse` route.
//
// The browse URL carries the directory as real path segments
// (`/browse/ceres/cool/slivova`), not as one encoded string. Vue Router encodes
// each segment on the way out and decodes it on the way in, so these helpers
// never encode or decode anything themselves.

/**
 * Split a filesystem path into its non-empty segments.
 * Empty segments from double or trailing slashes are dropped; '/' and '' give [].
 *
 * @param {string} path - Absolute or relative path, e.g. '/ceres/cool/slivova'
 * @returns {string[]} e.g. ['ceres', 'cool', 'slivova']
 */
export function pathToSegments(path) {
    if (typeof path !== 'string') return [];
    return path.split('/').filter(segment => segment !== '');
}

/**
 * Join route segments back into an absolute path: leading '/', no trailing
 * slash, no empty segments. [], undefined, null and '' give '/'.
 * Vue Router may hand a repeatable param over as a single string; a string is
 * split on '/' first.
 *
 * @param {string | string[] | undefined | null} segments
 * @returns {string} e.g. '/ceres/cool/slivova'
 */
export function segmentsToPath(segments) {
    let list;
    if (Array.isArray(segments)) {
        list = segments.flatMap(segment => pathToSegments(String(segment)));
    } else if (typeof segments === 'string') {
        list = pathToSegments(segments);
    } else {
        list = [];
    }
    return '/' + list.join('/');
}

// ---------------------------------------------------------------------------
// Browse route: /browse/<namespace>/<path...>
//
// The first segment after /browse names the storage namespace, the rest is the
// directory inside it (/browse/hebe/ceres/cool/slivova). The namespace is a
// URL concept only: the API is still called with the absolute path.
// ---------------------------------------------------------------------------

/**
 * Route params for a directory in a namespace.
 *
 * The namespace is required. With an empty `ns` param the optional segment
 * drops out of the URL and the first directory would be read back as the
 * namespace (`/browse/data/run1` for '/data/run1'). A bare /browse is never
 * built here: links to it are written as the plain string '/browse'.
 *
 * @param {string} namespace - e.g. 'hebe'; must be a non-empty string
 * @param {string} path - Absolute directory path, e.g. '/ceres/cool'
 * @returns {{ ns: string, path: string[] }}
 * @throws {Error} When namespace is not a non-empty string.
 */
export function browseRouteParams(namespace, path) {
    if (typeof namespace !== 'string' || namespace === '') {
        throw new Error(`A browse URL needs a storage namespace (path: ${String(path)})`);
    }
    return { ns: namespace, path: pathToSegments(path) };
}

/**
 * Route location of a directory in a namespace.
 *
 * @param {string} namespace - Must be a non-empty string, see browseRouteParams
 * @param {string} path
 * @returns {{ name: 'browse', params: { ns: string, path: string[] } }}
 * @throws {Error} When namespace is not a non-empty string.
 */
export function browseLocation(namespace, path) {
    return { name: 'browse', params: browseRouteParams(namespace, path) };
}

/**
 * Read the namespace and the absolute directory path from browse route params.
 * A bare /browse gives { ns: '', path: '/' }.
 *
 * @param {{ ns?: string | string[], path?: string | string[] }} params
 * @returns {{ ns: string, path: string }}
 */
export function parseBrowseParams(params) {
    const ns = typeof params?.ns === 'string' ? params.ns : '';
    return { ns, path: segmentsToPath(params?.path) };
}

/**
 * Decide which directory a browse URL stands for.
 *
 * - no namespace (/browse): the default namespace's initial directory
 * - an unknown namespace: the same, flagged with unknownNamespace
 * - a known namespace without a path (/browse/hebe): its initial directory
 * - otherwise the namespace and path from the URL
 *
 * `canonical` tells whether the URL already names that directory. When it is
 * false, the URL should be replaced with browseLocation(namespace, path).
 *
 * @param {{ ns: string, path: string }} parsed - From parseBrowseParams
 * @param {{ name: string, initialDir: string }[]} namespaces - Known namespaces,
 *   the first is the default; initialDir normalised with segmentsToPath
 * @returns {{ namespace: string, path: string, unknownNamespace: boolean, canonical: boolean }}
 */
export function resolveBrowseTarget(parsed, namespaces) {
    const entry = parsed.ns === '' ? undefined : namespaces.find(n => n.name === parsed.ns);
    const unknownNamespace = parsed.ns !== '' && entry === undefined;
    const { name: namespace, initialDir } = entry ?? namespaces[0];
    const path = entry && parsed.path !== '/' ? parsed.path : initialDir;
    const canonical = namespace === parsed.ns && path === parsed.path;
    return { namespace, path, unknownNamespace, canonical };
}
