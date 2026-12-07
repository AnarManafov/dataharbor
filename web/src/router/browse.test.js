import { describe, it, expect, vi } from "vitest";
import { createRouter, createMemoryHistory } from "vue-router";
import { pathToSegments } from "@/utils/browsePath";

// Keep the real route definitions but avoid loading views, components and
// composables (Element Plus, CSS, auth side effects) that the test does not need.
const stub = { default: { render: () => null } };
vi.mock("@/views/HomeView.vue", () => stub);
vi.mock("@/views/BrowseXrdView.vue", () => stub);
vi.mock("@/views/AboutView.vue", () => stub);
vi.mock("@/views/DocumentationView.vue", () => stub);
vi.mock("@/views/LoginView.vue", () => stub);
vi.mock("@/components/partials/OidcCallbackComponent.vue", () => stub);
vi.mock("@/components/partials/OidcCallbackError.vue", () => stub);
vi.mock("@/composables/useAuth", () => ({ useAuth: () => ({}) }));

const { routes, isOidcCallbackRoute } = await import("@/router");

const router = createRouter({ history: createMemoryHistory(), routes });
const browse = routes.find((r) => r.name === "browse");

function propsFor(location) {
  const resolved = router.resolve(location);
  return { resolved, props: browse.props(resolved) };
}

describe("browse route", () => {
  it("exists with a props function", () => {
    expect(browse).toBeDefined();
    expect(typeof browse.props).toBe("function");
  });

  it("resolves a path to real path segments", () => {
    const r = router.resolve({
      name: "browse",
      params: { path: pathToSegments("/ceres/cool/slivova") },
    });
    expect(r.fullPath).toBe("/browse/ceres/cool/slivova");
  });

  it("resolves the URL back to the same path", () => {
    const { resolved, props } = propsFor("/browse/ceres/cool/slivova");
    expect(resolved.name).toBe("browse");
    expect(props.path).toBe("/ceres/cool/slivova");
  });

  it("maps /browse to the root directory", () => {
    expect(propsFor("/browse").props.path).toBe("/");
    expect(propsFor("/browse/").props.path).toBe("/");
  });

  it("handles a dotted last segment", () => {
    const r = router.resolve({ name: "browse", params: { path: ["dir", "foo.js"] } });
    expect(r.fullPath).toBe("/browse/dir/foo.js");
    expect(propsFor(r.href).props.path).toBe("/dir/foo.js");
  });

  it.each(["a b", "x#y", "q?r", "100%", "Größe", "日本語"])(
    "round trips special segment %j",
    (name) => {
      const path = `/top/${name}/leaf`;
      const r = router.resolve({ name: "browse", params: { path: pathToSegments(path) } });
      expect(r.href).not.toMatch(/%2F/i);
      expect(r.href).not.toContain("%252F");
      expect(propsFor(r.href).props.path).toBe(path);
    },
  );
});

describe("isOidcCallbackRoute", () => {
  it.each(["/oidc-callback", "/oidc-callback-error", "/oidc-callback?code=x&state=y"])(
    "treats %s as an OIDC callback",
    (location) => {
      expect(isOidcCallbackRoute(router.resolve(location))).toBe(true);
    },
  );

  it.each([
    "/browse/x/oidc-callback",
    "/browse/oidc-callback-error",
    "/browse/data/oidc-callback",
    "/browse",
    "/",
  ])("does not treat %s as an OIDC callback", (location) => {
    const resolved = router.resolve(location);
    expect(isOidcCallbackRoute(resolved)).toBe(false);
  });

  it("keeps a browse path named after the callback on the protected route", () => {
    const resolved = router.resolve("/browse/x/oidc-callback");
    expect(resolved.name).toBe("browse");
    expect(resolved.meta.requiresAuth).toBe(true);
  });
});
