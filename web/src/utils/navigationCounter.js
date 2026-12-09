import { isNavigationFailure, NavigationFailureType } from "vue-router";

// Counts the navigations a router starts. Installed once per router; the app
// router installs it before its auth guard, which waits for the backend, so a
// navigation is counted as soon as it starts and not only once it is
// authenticated.
const counters = new WeakMap();

/**
 * Installs the counter on a router that does not have it yet.
 *
 * @param {import('vue-router').Router} router
 * @returns {() => number} The number of navigations started so far. It also
 *   grows when a push is answered with "duplicated": that push cancels the
 *   navigation in flight just the same, though no guard runs for it.
 */
export function installNavigationCounter(router) {
  let counter = counters.get(router);
  if (!counter) {
    counter = { count: 0 };
    counters.set(router, counter);
    router.beforeEach(() => {
      counter.count++;
    });
    router.afterEach((_to, _from, failure) => {
      if (isNavigationFailure(failure, NavigationFailureType.duplicated)) counter.count++;
    });
  }
  return () => counter.count;
}
