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
