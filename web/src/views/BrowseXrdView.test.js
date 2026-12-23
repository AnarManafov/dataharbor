import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { h } from "vue";
import { mount, flushPromises } from "@vue/test-utils";
import { createRouter, createMemoryHistory, RouterView } from "vue-router";

// The view under test is real; everything it talks to is replaced, so the tests
// observe exactly which directories it asks the backend to list.
const api = vi.hoisted(() => ({
  getNamespaces: vi.fn(),
  getItemsInDir: vi.fn(),
  getBackendHealth: vi.fn(),
  getPagedItemsInDir: vi.fn(),
  getVirtualFSStat: vi.fn(),
  pingXrd: vi.fn(),
  getTransferLimits: vi.fn(),
}));
const displayErrorMessage = vi.hoisted(() => vi.fn());

vi.mock("@/api/api", () => api);
vi.mock("@/utils/utils", () => ({
  displayErrorMessage,
  joinPaths: (base, relative) => `${base.replace(/\/$/, "")}/${relative.replace(/^\//, "")}`,
}));
// The view's Element Plus components are auto-imported from this module.
vi.mock("element-plus", () => {
  const stub = { render: () => null };
  return {
    ElMessage: Object.assign(vi.fn(), { warning: vi.fn() }),
    ElMessageBox: { confirm: vi.fn() },
    ElPagination: {
      name: "PaginationStub",
      props: ["currentPage", "total", "pageSize"],
      render: () => null,
    },
    ElEmpty: stub,
    ElBacktop: stub,
    ElIcon: stub,
    ElButton: {
      render() {
        return h("button", this.$slots.default?.());
      },
    },
  };
});
vi.mock("@/services/downloadService", () => ({
  DownloadService: { downloadFile: vi.fn(), downloadBatch: vi.fn() },
}));
vi.mock("@/services/uploadService", async () => {
  const { reactive } = await import("vue");
  return {
    uploadService: {
      state: reactive({ status: "idle" }),
      reset: vi.fn(),
      enumerate: vi.fn(),
      prepare: vi.fn(),
      start: vi.fn(),
    },
  };
});
vi.mock("@/composables/useNetworkStats", () => ({
  useNetworkStats: () => ({
    updateLatency: vi.fn(),
    updateQueryTime: vi.fn(),
    _isPinging: { value: false },
  }),
}));

const slotStub = {
  default: {
    inheritAttrs: false,
    render() {
      return this.$slots.default?.();
    },
  },
};
const emptyStub = { default: { inheritAttrs: false, render: () => null } };
vi.mock("@/components/partials/BrowserXrdToolbar.vue", () => ({
  default: { name: "ToolbarStub", props: ["currentDirectory", "initialPath"], render: () => null },
}));
vi.mock("@/components/partials/BrowserXrdFileTable.vue", () => ({
  default: {
    name: "FileTableStub",
    props: ["filteredData", "tableLoading"],
    methods: { clearSelection() {} },
    render: () => null,
  },
}));
vi.mock("@/components/upload/UploadDropZone.vue", () => ({
  default: { ...slotStub.default, name: "DropZoneStub" },
}));
vi.mock("@/components/upload/UploadConfirmDialog.vue", () => emptyStub);
vi.mock("@/components/upload/UploadProgressPanel.vue", () => emptyStub);

// The real browse route, so the tests follow its path and props. The other
// views and the auth composable it pulls in are not needed.
const viewStub = { default: { render: () => null } };
vi.mock("@/views/HomeView.vue", () => viewStub);
vi.mock("@/views/AboutView.vue", () => viewStub);
vi.mock("@/views/DocumentationView.vue", () => viewStub);
vi.mock("@/views/LoginView.vue", () => viewStub);
vi.mock("@/components/partials/OidcCallbackComponent.vue", () => viewStub);
vi.mock("@/components/partials/OidcCallbackError.vue", () => viewStub);
vi.mock("@/composables/useAuth", () => ({ useAuth: () => ({}) }));

const { routes } = await import("@/router");
const { installNavigationCounter } = await import("@/utils/navigationCounter");
const { uploadService } = await import("@/services/uploadService");
const { DownloadService } = await import("@/services/downloadService");
const { ElMessage, ElMessageBox } = await import("element-plus");
const browseRoute = routes.find((route) => route.name === "browse");

const HOME = "/data";
const NS = "hebe";
// The namespaces response: the configured initial dir is raw, trailing slash included.
const namespaces = () => ({ data: { data: [{ name: NS, initialDir: `${HOME}/` }] } });
// Directories the fake backend refuses to list.
let denied;
let mounted;

function listing(path) {
  return {
    data: {
      code: 200,
      items: [{ name: `file-in-${path}`, type: "file", size: 1 }],
      pageSize: 500,
      totalPages: 1,
      totalItems: 1,
      totalFileCount: 1,
      totalFolderCount: 0,
      cumulativeFileSize: 1,
    },
  };
}

// Another page to leave the browse view for.
const ABOUT = "/about";
const aboutRoute = { path: ABOUT, name: "about", component: { render: () => null } };

// setupRouter runs before the first navigation, as the app's own guards do.
async function mountAt(url, { setupRouter } = {}) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [browseRoute, aboutRoute],
  });
  setupRouter?.(router);
  router.push(url);
  await router.isReady();
  // Watch the navigations the view makes from here on.
  vi.spyOn(router, "push");
  vi.spyOn(router, "replace");
  const wrapper = mount(
    { render: () => h(RouterView) },
    {
      global: {
        plugins: [router],
        config: {
          globalProperties: {
            $app_colors: { online: "green", offline: "red" },
            $filters: { prettyBytes: (n) => `${n} B` },
          },
        },
      },
    },
  );
  mounted = wrapper;
  await flushPromises();
  return { router, wrapper };
}

const currentDirectory = (wrapper) =>
  wrapper.findComponent({ name: "ToolbarStub" }).props("currentDirectory");
const shownFiles = (wrapper) =>
  wrapper
    .findComponent({ name: "FileTableStub" })
    .props("filteredData")
    .map((row) => row.name)
    .filter((name) => name !== "..");
const listedPaths = () => api.getItemsInDir.mock.calls.map(([path]) => path);
const openDir = async (wrapper, name) => {
  wrapper.findComponent({ name: "FileTableStub" }).vm.$emit("selectDir", { type: "dir", name });
  await flushPromises();
};

beforeEach(() => {
  sessionStorage.clear();
  uploadService.state.status = "idle";
  vi.clearAllMocks();
  denied = new Set();
  api.getNamespaces.mockResolvedValue(namespaces());
  api.getItemsInDir.mockImplementation(async (path) => {
    if (denied.has(path)) throw new Error(`permission denied: ${path}`);
    return listing(path);
  });
  api.getBackendHealth.mockResolvedValue({ data: { data: "ok" } });
  api.getVirtualFSStat.mockResolvedValue({ data: { data: null } });
  api.pingXrd.mockResolvedValue({ data: {} });
  api.getTransferLimits.mockResolvedValue({ data: { data: null } });
});

afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
});

describe("BrowseXrdView directory loading", () => {
  it("lists the initial directory once on a bare /browse", async () => {
    const { wrapper } = await mountAt("/browse");

    expect(listedPaths()).toEqual([HOME]);
    expect(currentDirectory(wrapper)).toBe(HOME);
  });

  it("lists the directory from the URL once", async () => {
    const { wrapper } = await mountAt("/browse/hebe/data/run1");

    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
  });

  it("lists a clicked folder exactly once and moves the URL to it", async () => {
    const { router, wrapper } = await mountAt("/browse");
    api.getItemsInDir.mockClear();

    await openDir(wrapper, "run1");

    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
  });

  it("stays in the current directory when a clicked folder cannot be listed", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    denied.add("/data/run1/secret");

    await openDir(wrapper, "secret");

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
    expect(displayErrorMessage.mock.calls[0][0].message).toContain("/data/run1/secret");
  });

  it("stays in the current directory when Back leads to one that cannot be listed", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    await openDir(wrapper, "sub");
    expect(currentDirectory(wrapper)).toBe("/data/run1/sub");
    denied.add("/data/run1");

    router.back();
    await flushPromises();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1/sub");
    // The address bar is put back as well.
    expect(router.options.history.location).toBe("/browse/hebe/data/run1/sub");
    expect(currentDirectory(wrapper)).toBe("/data/run1/sub");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1/sub"]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
  });

  it("keeps the address bar and the listing together on two quick Backs", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data");
    await openDir(wrapper, "run1");
    await openDir(wrapper, "sub");

    // Hold every listing back until the test releases it.
    const pending = [];
    api.getItemsInDir.mockImplementation(
      (path) => new Promise((resolve) => pending.push(() => resolve(listing(path)))),
    );
    router.back();
    await flushPromises();
    router.back();
    await flushPromises();
    pending.forEach((release) => release());
    await flushPromises();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(router.options.history.location).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
  });

  it("goes up with '..' through the route, listing the parent once", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    api.getItemsInDir.mockClear();

    await openDir(wrapper, "..");

    expect(listedPaths()).toEqual([HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
  });

  it("falls back to the initial directory when the URL's directory cannot be listed", async () => {
    denied.add("/data/secret");
    const { router, wrapper } = await mountAt("/browse/hebe/data/secret");

    expect(listedPaths()).toEqual(["/data/secret", HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
  });

  it("escapes a directory name from the URL in the error message", async () => {
    denied.add("/data/<b>x</b>");
    await mountAt("/browse/hebe/data/%3Cb%3Ex%3C%2Fb%3E");

    const message = displayErrorMessage.mock.calls[0][0].message;
    expect(message).toContain("&lt;b&gt;x&lt;/b&gt;");
    expect(message).not.toContain("<b>");
  });

  it("does not list anything for a navigation made before the namespaces are known", async () => {
    let resolveNamespaces;
    api.getNamespaces.mockReturnValue(
      new Promise((resolve) => {
        resolveNamespaces = resolve;
      }),
    );
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");

    await router.push("/browse");
    await flushPromises();
    expect(listedPaths()).toEqual([]);

    resolveNamespaces(namespaces());
    await flushPromises();

    // The mount load lands on the latest URL, not the one the page opened with.
    expect(listedPaths()).toEqual([HOME]);
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(api.getNamespaces).toHaveBeenCalledOnce();
  });
});

describe("BrowseXrdView navigation before the namespaces are known", () => {
  // A directory restored from sessionStorage shows in the path bar before the
  // namespaces arrive; clicking its breadcrumb must not build a URL without a
  // namespace (/browse/data would read "data" as the namespace).
  const clickBreadcrumb = async (wrapper, index) => {
    wrapper.findComponent({ name: "ToolbarStub" }).vm.$emit("changeDir", index);
    await flushPromises();
  };

  it("ignores in-view navigation while the namespaces are pending", async () => {
    sessionStorage.setItem("currentDirectory", "/data/run1");
    let resolveNamespaces;
    api.getNamespaces.mockReturnValue(
      new Promise((resolve) => {
        resolveNamespaces = resolve;
      }),
    );
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    expect(currentDirectory(wrapper)).toBe("/data/run1");

    await clickBreadcrumb(wrapper, 1);
    await openDir(wrapper, "sub");
    wrapper.findComponent({ name: "ToolbarStub" }).vm.$emit("changeDirToInitialPath");
    await flushPromises();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(router.push).not.toHaveBeenCalled();
    expect(listedPaths()).toEqual([]);

    resolveNamespaces(namespaces());
    await flushPromises();

    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(displayErrorMessage).not.toHaveBeenCalled();
  });

  it("leaves the URL alone when the namespaces cannot be fetched", async () => {
    sessionStorage.setItem("currentDirectory", "/data/run1");
    api.getNamespaces.mockRejectedValue(new Error("backend offline"));
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    displayErrorMessage.mockClear();

    await clickBreadcrumb(wrapper, 1);
    await openDir(wrapper, "sub");

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(router.push).not.toHaveBeenCalled();
    expect(listedPaths()).toEqual([]);
    expect(displayErrorMessage).not.toHaveBeenCalled();
  });
});

// A promise the test settles by hand.
function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("BrowseXrdView after the user has left it", () => {
  it("does not pull the user back when the namespaces arrive late", async () => {
    const pending = deferred();
    api.getNamespaces.mockReturnValue(pending.promise);
    const { router } = await mountAt("/browse");

    await router.push(ABOUT);
    pending.resolve(namespaces());
    await flushPromises();

    expect(router.currentRoute.value.fullPath).toBe(ABOUT);
    expect(router.replace).not.toHaveBeenCalled();
    expect(listedPaths()).toEqual([]);
    expect(displayErrorMessage).not.toHaveBeenCalled();
  });

  it("does not pull the user back when the URL's directory fails to list late", async () => {
    denied.add("/data/secret");
    const release = holdListings();
    const { router } = await mountAt("/browse/hebe/data/secret");
    expect(listedPaths()).toEqual(["/data/secret"]);

    await router.push(ABOUT);
    await release();

    expect(router.currentRoute.value.fullPath).toBe(ABOUT);
    expect(router.replace).not.toHaveBeenCalled();
    expect(listedPaths()).toEqual(["/data/secret"]);
    expect(displayErrorMessage).not.toHaveBeenCalled();
  });

  it("does not report a namespaces failure that arrives late", async () => {
    const pending = deferred();
    api.getNamespaces.mockReturnValue(pending.promise);
    const { router } = await mountAt("/browse");
    const healthChecks = api.getBackendHealth.mock.calls.length;

    await router.push(ABOUT);
    pending.reject(new Error("namespaces failed"));
    await flushPromises();

    expect(displayErrorMessage).not.toHaveBeenCalled();
    expect(api.getBackendHealth).toHaveBeenCalledTimes(healthChecks);
  });
});

describe("BrowseXrdView retrying the namespaces", () => {
  const HEALTH_INTERVAL = 60000;
  // Only the health check interval is faked: flushPromises needs real timers.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });
  const healthTick = async () => {
    vi.advanceTimersByTime(HEALTH_INTERVAL);
    await flushPromises();
  };

  it("loads the URL's directory once the namespaces arrive on a retry", async () => {
    api.getNamespaces.mockRejectedValueOnce(new Error("namespaces failed"));
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    expect(listedPaths()).toEqual([]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();

    await healthTick();

    expect(api.getNamespaces).toHaveBeenCalledTimes(2);
    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(displayErrorMessage).toHaveBeenCalledOnce();

    // Browsing works again, with the namespace in the URL.
    await openDir(wrapper, "sub");
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1/sub");

    // Further health checks neither fetch the namespaces nor list again.
    await healthTick();
    expect(api.getNamespaces).toHaveBeenCalledTimes(2);
    expect(listedPaths()).toEqual(["/data/run1", "/data/run1/sub"]);
  });

  it("lists the directory once when the retry follows a reconnect", async () => {
    api.getNamespaces.mockRejectedValueOnce(new Error("namespaces failed"));
    // Online at mount; the health check forced by the failure finds the
    // backend offline, so the reconnect watcher sees it come back below.
    api.getBackendHealth
      .mockResolvedValueOnce({ data: { data: "ok" } })
      .mockRejectedValueOnce(new Error("offline"));
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    expect(api.getBackendHealth).toHaveBeenCalledTimes(2);
    expect(displayErrorMessage.mock.calls.map(([e]) => e.message)).toContain(
      "Backend service is offline.",
    );
    expect(listedPaths()).toEqual([]);

    await healthTick();

    expect(api.getNamespaces).toHaveBeenCalledTimes(2);
    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
  });

  it("reports a namespaces failure once however often the retry fails", async () => {
    api.getNamespaces.mockRejectedValue(new Error("namespaces failed"));
    await mountAt("/browse/hebe/data/run1");

    await healthTick();
    await healthTick();
    await healthTick();

    expect(api.getNamespaces).toHaveBeenCalledTimes(4);
    expect(listedPaths()).toEqual([]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
  });

  it("does not retry while the backend is offline", async () => {
    api.getNamespaces.mockRejectedValue(new Error("namespaces failed"));
    api.getBackendHealth.mockRejectedValue(new Error("offline"));
    await mountAt("/browse/hebe/data/run1");

    await healthTick();

    expect(api.getNamespaces).toHaveBeenCalledOnce();
  });

  it("does not retry the namespaces from a health check that answers after the user left", async () => {
    api.getNamespaces.mockRejectedValueOnce(new Error("namespaces failed"));
    const { router } = await mountAt("/browse/hebe/data/run1");
    const health = deferred();
    api.getBackendHealth.mockReturnValueOnce(health.promise);

    await healthTick();
    await router.push(ABOUT);
    health.resolve({ data: { data: "ok" } });
    await flushPromises();

    expect(api.getNamespaces).toHaveBeenCalledOnce();
    expect(router.currentRoute.value.fullPath).toBe(ABOUT);
  });

  it("fetches the namespaces only once on the happy path", async () => {
    const { wrapper } = await mountAt("/browse/hebe/data/run1");

    await healthTick();

    expect(api.getNamespaces).toHaveBeenCalledOnce();
    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(currentDirectory(wrapper)).toBe("/data/run1");
  });
});

describe("BrowseXrdView namespaces", () => {
  it("replaces a bare /browse with the default namespace and the initial directory", async () => {
    const { router, wrapper } = await mountAt("/browse");

    expect(listedPaths()).toEqual([HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    // Replaced, not pushed: Back does not lead to the bare /browse again.
    expect(router.replace).toHaveBeenCalled();
    expect(router.push).not.toHaveBeenCalled();
    expect(currentDirectory(wrapper)).toBe(HOME);
  });

  it("opens the initial directory for a namespace without a path", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe");

    expect(listedPaths()).toEqual([HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(displayErrorMessage).not.toHaveBeenCalled();
  });

  it("opens / for a namespace whose initial directory is the root", async () => {
    api.getNamespaces.mockResolvedValue({ data: { data: [{ name: NS, initialDir: "/" }] } });
    const { router, wrapper } = await mountAt("/browse");

    expect(listedPaths()).toEqual(["/"]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe");
    expect(currentDirectory(wrapper)).toBe("/");
  });

  it("strips the namespace and lists the absolute path", async () => {
    const { wrapper } = await mountAt("/browse/hebe/hebe/x");

    expect(listedPaths()).toEqual(["/hebe/x"]);
    expect(currentDirectory(wrapper)).toBe("/hebe/x");
  });

  it("reports an unknown namespace on mount and falls back to the default", async () => {
    const { router, wrapper } = await mountAt("/browse/%3Ci%3Enope%3C%2Fi%3E/data/run1");

    expect(listedPaths()).toEqual([HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(router.push).not.toHaveBeenCalled();
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
    const message = displayErrorMessage.mock.calls[0][0].message;
    expect(message).toContain("&lt;i&gt;nope&lt;/i&gt;");
    expect(message).not.toContain("<i>");
  });

  it("aborts an in-app navigation to an unknown namespace", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    api.getItemsInDir.mockClear();

    await router.push("/browse/other/data/run1/sub");
    await flushPromises();

    expect(listedPaths()).toEqual([]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(displayErrorMessage).toHaveBeenCalledOnce();
    expect(displayErrorMessage.mock.calls[0][0].message).toContain("other");
  });

  it("redirects an in-app navigation to a bare /browse to the initial directory", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");
    api.getItemsInDir.mockClear();

    await router.push("/browse");
    await flushPromises();

    expect(listedPaths()).toEqual([HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
  });

  it("keeps the namespace in URLs built by the view", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data/run1");

    await openDir(wrapper, "sub dir");
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1/sub%20dir");

    wrapper.findComponent({ name: "ToolbarStub" }).vm.$emit("changeDirToInitialPath");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
  });

  it("reports a backend without namespaces", async () => {
    api.getNamespaces.mockResolvedValue({ data: { data: [] } });
    await mountAt("/browse");

    expect(listedPaths()).toEqual([]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
  });
});

// Holds every listing back until the returned release() is awaited, which
// answers them in the order they were asked, until none is left.
function holdListings() {
  const pending = [];
  api.getItemsInDir.mockImplementation(
    (path) =>
      new Promise((resolve, reject) =>
        pending.push(() =>
          denied.has(path) ? reject(new Error(`permission denied: ${path}`)) : resolve(listing(path)),
        ),
      ),
  );
  return async () => {
    while (pending.length) {
      pending.splice(0).forEach((answer) => answer());
      await flushPromises();
    }
  };
}

const tableLoading = (wrapper) =>
  wrapper.findComponent({ name: "FileTableStub" }).props("tableLoading");

describe("BrowseXrdView navigation cancelled while its listing loads", () => {
  it("drops the listing when the home button pushes the current directory meanwhile", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data");
    const release = holdListings();

    await openDir(wrapper, "run1");
    wrapper.findComponent({ name: "ToolbarStub" }).vm.$emit("changeDirToInitialPath");
    await flushPromises();
    await release();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
    expect(tableLoading(wrapper)).toBe(false);
    expect(displayErrorMessage).not.toHaveBeenCalled();
  });

  it("drops the listing when a bare /browse is redirected to the current directory meanwhile", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data");
    const release = holdListings();

    await openDir(wrapper, "run1");
    await router.push("/browse");
    await release();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
    expect(tableLoading(wrapper)).toBe(false);
  });

  it("drops the listing when a navigation to an unknown namespace is rejected meanwhile", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data");
    const release = holdListings();

    await openDir(wrapper, "run1");
    await router.push("/browse/other/x");
    await release();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
    expect(tableLoading(wrapper)).toBe(false);
  });

  it("does not report a failed listing of a cancelled navigation", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data");
    denied.add("/data/secret");
    const release = holdListings();

    await openDir(wrapper, "secret");
    wrapper.findComponent({ name: "ToolbarStub" }).vm.$emit("changeDirToInitialPath");
    await flushPromises();
    await release();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(displayErrorMessage).not.toHaveBeenCalled();
  });

  // A navigation to a browse URL waits for the auth check before it reaches
  // the view; the listing of the folder opened before must not land meanwhile.
  it.each([
    ["an unknown namespace", "/browse/other/x"],
    ["a bare /browse", "/browse"],
  ])("drops the listing when a navigation to %s waits for the auth check meanwhile", async (_, url) => {
    let authCheck = null;
    const { router, wrapper } = await mountAt("/browse/hebe/data", {
      // As in the app: the counter first, then the auth guard.
      setupRouter: (r) => {
        installNavigationCounter(r);
        r.beforeEach(async () => {
          if (authCheck) await authCheck.promise;
        });
      },
    });
    const release = holdListings();

    await openDir(wrapper, "run1");
    authCheck = deferred();
    router.push(url);
    await flushPromises();
    await release();
    authCheck.resolve();
    await flushPromises();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
    expect(tableLoading(wrapper)).toBe(false);
  });

  it("lets the user's navigation win over a refresh after an upload", async () => {
    const { router, wrapper } = await mountAt("/browse/hebe/data");
    const release = holdListings();

    await openDir(wrapper, "run1");
    uploadService.state.status = "completed";
    await flushPromises();
    await release();

    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data/run1");
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
    expect(tableLoading(wrapper)).toBe(false);
  });
});

describe("BrowseXrdView unreadable directory on load", () => {
  it("puts the initial directory into the URL when it cannot be listed either", async () => {
    denied.add("/data/secret");
    denied.add(HOME);
    const { router, wrapper } = await mountAt("/browse/hebe/data/secret");

    expect(listedPaths()).toEqual(["/data/secret", HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/hebe/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([]);
    expect(displayErrorMessage).toHaveBeenCalledTimes(2);
  });
});

describe("BrowseXrdView pages", () => {
  const pagination = (wrapper) => wrapper.findComponent({ name: "PaginationStub" });
  const changePage = async (wrapper, page) => {
    pagination(wrapper).vm.$emit("current-change", page);
    await flushPromises();
  };
  const page = (path, n) => ({ data: { code: 200, items: [{ name: `page-${n}-of-${path}`, type: "file", size: 1 }] } });

  it("shows the requested page", async () => {
    const { wrapper } = await mountAt("/browse/hebe/data");
    api.getPagedItemsInDir.mockImplementation(async (path, n) => page(path, n));

    await changePage(wrapper, 2);

    expect(api.getPagedItemsInDir).toHaveBeenCalledWith(HOME, 2, 500);
    expect(shownFiles(wrapper)).toEqual([`page-2-of-${HOME}`]);
    expect(pagination(wrapper).props("currentPage")).toBe(2);
  });

  it("starts a newly opened directory on its first page", async () => {
    const { wrapper } = await mountAt("/browse/hebe/data");
    api.getPagedItemsInDir.mockImplementation(async (path, n) => page(path, n));
    await changePage(wrapper, 2);

    await openDir(wrapper, "run1");

    expect(pagination(wrapper).props("currentPage")).toBe(1);
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
  });

  it("drops a page that arrives after another directory was opened", async () => {
    const { wrapper } = await mountAt("/browse/hebe/data");
    let answerPage;
    api.getPagedItemsInDir.mockImplementation(
      (path, n) =>
        new Promise((resolve) => {
          answerPage = () => resolve(page(path, n));
        }),
    );

    await changePage(wrapper, 2);
    await openDir(wrapper, "run1");
    answerPage();
    await flushPromises();

    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
    expect(pagination(wrapper).props("currentPage")).toBe(1);
  });

  it("reports a page that cannot be listed, escaped, and stays on the current page", async () => {
    const { wrapper } = await mountAt("/browse/hebe/data");
    api.getPagedItemsInDir.mockRejectedValue(new Error("<b>denied</b>"));

    await changePage(wrapper, 2);

    expect(displayErrorMessage).toHaveBeenCalledOnce();
    const message = displayErrorMessage.mock.calls[0][0].message;
    expect(message).toContain(HOME);
    expect(message).toContain("&lt;b&gt;denied&lt;/b&gt;");
    expect(message).not.toContain("<b>");
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
    expect(pagination(wrapper).props("currentPage")).toBe(1);
  });
});

describe("BrowseXrdView uploads before the first directory is listed", () => {
  // The path bar shows the previous session's directory meanwhile.
  it.each([
    ["the namespaces are pending", () => new Promise(() => {})],
    ["the namespaces failed", () => Promise.reject(new Error("namespaces failed"))],
  ])("refuses dropped files while %s", async (_, answer) => {
    sessionStorage.setItem("currentDirectory", "/data/old");
    api.getNamespaces.mockImplementation(answer);
    const { wrapper } = await mountAt("/browse/hebe/data/run1");

    wrapper.findComponent({ name: "DropZoneStub" }).vm.$emit("files", { kind: "files", files: [{}] });
    await flushPromises();

    expect(uploadService.enumerate).not.toHaveBeenCalled();
    expect(uploadService.prepare).not.toHaveBeenCalled();
    expect(ElMessage.warning).toHaveBeenCalledOnce();
  });
});

describe("BrowseXrdView upload errors", () => {
  it("shows why a dropped selection cannot be read", async () => {
    const { wrapper } = await mountAt("/browse/hebe/data");
    uploadService.enumerate.mockRejectedValue(new Error("<i>unreadable</i>"));

    wrapper.findComponent({ name: "DropZoneStub" }).vm.$emit("files", { kind: "files", files: [{}] });
    await flushPromises();

    expect(displayErrorMessage).toHaveBeenCalledOnce();
    expect(displayErrorMessage.mock.calls[0][0].message).toBe(
      "Failed to read selection: &lt;i&gt;unreadable&lt;/i&gt;",
    );
  });
});

describe("BrowseXrdView downloads", () => {
  const REASON = "Too many concurrent downloads.";
  // Every toast the view shows, with its close function.
  let toasts;

  beforeEach(() => {
    toasts = [];
    ElMessage.mockImplementation((options) => {
      const toast = { ...options, close: vi.fn() };
      toasts.push(toast);
      return toast;
    });
    ElMessageBox.confirm.mockResolvedValue("confirm");
  });

  afterEach(() => {
    ElMessage.mockReset();
    ElMessageBox.confirm.mockReset();
  });

  const mountBrowse = async () => {
    const mountedAt = await mountAt("/browse");
    toasts.length = 0; // drop what the mount itself reported
    return mountedAt;
  };
  const table = (wrapper) => wrapper.findComponent({ name: "FileTableStub" });
  const downloadFile = async (wrapper, name) => {
    table(wrapper).vm.$emit("downloadFile", { type: "file", name });
    await flushPromises();
  };

  it("announces a requested file without claiming success", async () => {
    const { wrapper } = await mountBrowse();

    await downloadFile(wrapper, "a.root");

    expect(DownloadService.downloadFile).toHaveBeenCalledExactlyOnceWith(
      `${HOME}/a.root`,
      "a.root",
      expect.any(Function),
    );
    expect(toasts).toHaveLength(1);
    expect(toasts[0].type).toBe("info");
    expect(toasts[0].message).toContain("Download requested: a.root");
  });

  it("replaces the announcement of the rejected file only", async () => {
    const { wrapper } = await mountBrowse();
    await downloadFile(wrapper, "a.root");
    await downloadFile(wrapper, "b.root");

    DownloadService.downloadFile.mock.calls[1][2](REASON);

    expect(toasts[0].close).not.toHaveBeenCalled();
    expect(toasts[1].close).toHaveBeenCalledOnce();
    expect(toasts).toHaveLength(3);
    expect(toasts[2]).toMatchObject({
      type: "error",
      message: `Download failed: b.root — ${REASON}`,
    });
  });

  it("reports a rejection that arrives after the user left the view", async () => {
    const { router, wrapper } = await mountBrowse();
    await downloadFile(wrapper, "a.root");
    await router.push(ABOUT);
    await flushPromises();

    DownloadService.downloadFile.mock.calls[0][2](REASON);

    expect(toasts.at(-1)).toMatchObject({ type: "error" });
  });

  it("reports a rejected batch download", async () => {
    const { wrapper } = await mountBrowse();
    table(wrapper).vm.$emit("selectionChange", [
      { name: "a.root", size: 1 },
      { name: "b.root", size: 1 },
    ]);
    await flushPromises();
    const buttons = wrapper.findAll("button");
    await buttons.find((button) => button.text().includes("Download as")).trigger("click");
    await flushPromises();

    expect(DownloadService.downloadBatch).toHaveBeenCalledExactlyOnceWith(
      HOME,
      ["a.root", "b.root"],
      expect.any(Function),
    );
    expect(toasts.map((toast) => toast.type)).toEqual(["info"]);

    DownloadService.downloadBatch.mock.calls[0][2](REASON);

    expect(toasts[0].close).toHaveBeenCalledOnce();
    expect(toasts[1]).toMatchObject({
      type: "error",
      message: `Download failed: 2 files — ${REASON}`,
    });
  });
});
