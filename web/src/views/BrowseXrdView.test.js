import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { h } from "vue";
import { mount, flushPromises } from "@vue/test-utils";
import { createRouter, createMemoryHistory, RouterView } from "vue-router";
import { segmentsToPath } from "@/utils/browsePath";

// The view under test is real; everything it talks to is replaced, so the tests
// observe exactly which directories it asks the backend to list.
const api = vi.hoisted(() => ({
  getInitialDirPath: vi.fn(),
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
    ElMessage: vi.fn(),
    ElMessageBox: { confirm: vi.fn() },
    ElPagination: stub,
    ElEmpty: stub,
    ElBacktop: stub,
    ElIcon: stub,
    ElButton: stub,
  };
});
vi.mock("@/services/downloadService", () => ({ DownloadService: {} }));
vi.mock("@/services/uploadService", () => ({
  uploadService: { state: { status: "idle" }, reset: vi.fn() },
}));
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
vi.mock("@/components/upload/UploadDropZone.vue", () => slotStub);
vi.mock("@/components/upload/UploadConfirmDialog.vue", () => emptyStub);
vi.mock("@/components/upload/UploadProgressPanel.vue", () => emptyStub);

const { default: BrowseXrdView } = await import("./BrowseXrdView.vue");

const HOME = "/data";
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

async function mountAt(url) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      {
        path: "/browse/:path(.*)*",
        name: "browse",
        component: BrowseXrdView,
        props: (route) => ({ path: segmentsToPath(route.params.path) }),
      },
    ],
  });
  router.push(url);
  await router.isReady();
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
  vi.clearAllMocks();
  denied = new Set();
  api.getInitialDirPath.mockResolvedValue({ data: { data: HOME } });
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
    const { wrapper } = await mountAt("/browse/data/run1");

    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
  });

  it("lists a clicked folder exactly once and moves the URL to it", async () => {
    const { router, wrapper } = await mountAt("/browse");
    api.getItemsInDir.mockClear();

    await openDir(wrapper, "run1");

    expect(listedPaths()).toEqual(["/data/run1"]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/data/run1");
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
  });

  it("stays in the current directory when a clicked folder cannot be listed", async () => {
    const { router, wrapper } = await mountAt("/browse/data/run1");
    denied.add("/data/run1/secret");

    await openDir(wrapper, "secret");

    expect(router.currentRoute.value.fullPath).toBe("/browse/data/run1");
    expect(currentDirectory(wrapper)).toBe("/data/run1");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1"]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
    expect(displayErrorMessage.mock.calls[0][0].message).toContain("/data/run1/secret");
  });

  it("stays in the current directory when Back leads to one that cannot be listed", async () => {
    const { router, wrapper } = await mountAt("/browse/data/run1");
    await openDir(wrapper, "sub");
    expect(currentDirectory(wrapper)).toBe("/data/run1/sub");
    denied.add("/data/run1");

    router.back();
    await flushPromises();

    expect(router.currentRoute.value.fullPath).toBe("/browse/data/run1/sub");
    // The address bar is put back as well.
    expect(router.options.history.location).toBe("/browse/data/run1/sub");
    expect(currentDirectory(wrapper)).toBe("/data/run1/sub");
    expect(shownFiles(wrapper)).toEqual(["file-in-/data/run1/sub"]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
  });

  it("keeps the address bar and the listing together on two quick Backs", async () => {
    const { router, wrapper } = await mountAt("/browse/data");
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

    expect(router.currentRoute.value.fullPath).toBe("/browse/data");
    expect(router.options.history.location).toBe("/browse/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
  });

  it("goes up with '..' through the route, listing the parent once", async () => {
    const { router, wrapper } = await mountAt("/browse/data/run1");
    api.getItemsInDir.mockClear();

    await openDir(wrapper, "..");

    expect(listedPaths()).toEqual([HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
  });

  it("falls back to the initial directory when the URL's directory cannot be listed", async () => {
    denied.add("/data/secret");
    const { router, wrapper } = await mountAt("/browse/data/secret");

    expect(listedPaths()).toEqual(["/data/secret", HOME]);
    expect(router.currentRoute.value.fullPath).toBe("/browse/data");
    expect(currentDirectory(wrapper)).toBe(HOME);
    expect(shownFiles(wrapper)).toEqual([`file-in-${HOME}`]);
    expect(displayErrorMessage).toHaveBeenCalledOnce();
  });

  it("escapes a directory name from the URL in the error message", async () => {
    denied.add("/data/<b>x</b>");
    await mountAt("/browse/data/%3Cb%3Ex%3C%2Fb%3E");

    const message = displayErrorMessage.mock.calls[0][0].message;
    expect(message).toContain("&lt;b&gt;x&lt;/b&gt;");
    expect(message).not.toContain("<b>");
  });

  it("does not list anything for a navigation made before the initial directory is known", async () => {
    let resolveInitialDir;
    api.getInitialDirPath.mockReturnValue(
      new Promise((resolve) => {
        resolveInitialDir = resolve;
      }),
    );
    const { router, wrapper } = await mountAt("/browse/data/run1");

    await router.push("/browse");
    await flushPromises();
    expect(listedPaths()).toEqual([]);

    resolveInitialDir({ data: { data: HOME } });
    await flushPromises();

    // The mount load lands on the latest URL, not the one the page opened with.
    expect(listedPaths()).toEqual([HOME]);
    expect(currentDirectory(wrapper)).toBe(HOME);
  });
});
