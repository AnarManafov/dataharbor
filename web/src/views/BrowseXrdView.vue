<template>
	<div class="browse-view">
		<!-- Hidden input, triggered by the toolbar's Upload button, used for the
			 "browse files" affordance. -->
		<input
			ref="fileInputRef"
			type="file"
			multiple
			style="display:none"
			@change="onFilesChosen"
		/>

		<UploadDropZone
			:destDir="currentDirectory"
			:enabled="isBackendOnline"
			@files="onFilesDropped"
		>
		<div class="file-browser-container">
			<!-- Sticky header section that contains toolbar and pagination -->
			<div class="sticky-header-section">
				<div class="toolbar-header">
					<Toolbar :serviceStatusTooltip="serviceStatusTooltip" :serviceStatusColor="serviceStatusColor"
						:currentDirectory="currentDirectory" :initialPath="initialPath" :folderCount="folderCount"
						:fileCount="fileCount" :totalOnPageFileSize="totalOnPageFileSize" :totalFolderCount="totalFolderCount"
						:totalFileCount="totalFileCount" :totalFileSize="cumulativeFileSize" :vfsStat="vfsStat"
						:uploadEnabled="uploadLimits?.upload?.enabled"
						:transferLimits="uploadLimits"
						@changeDirToInitialPath="changeDirToInitialPath" @changeDir="changeDir"
						@uploadClick="openFilePicker" />
				</div>
				<div class="pagination-header">
					<el-pagination background layout="prev, pager, next, jumper" size="small" :page-size="pageSize"
						:total="totalItems" :current-page="currentPage" @current-change="handlePageChange" />
				</div>
			</div>

			<!-- Scrollable content area -->
			<div class="file-table-container">
				<!-- Always show file table (it handles empty states with parent directory) -->
				<FileTable ref="fileTableRef" :tableLoading="tableLoading" :filteredData="filteredData" :filters="filters"
					@selectDir="selectDir" @downloadFile="handleDownloadFile" @selectionChange="handleSelectionChange" />

				<!-- Show empty state overlay when no actual files exist, but still allow table to show parent dir -->
				<div v-if="!tableLoading && tableData.length === 0 && filteredData.length <= 1" class="empty-state-overlay">
					<el-empty description="This directory is empty" />
				</div>

				<!-- Show a button to back to top -->
				<el-backtop :right="40" :bottom="40" />
			</div>

			<!-- Floating batch download action bar -->
			<transition name="slide-up">
				<div v-if="selectedFiles.length > 0" class="batch-action-bar">
					<div class="batch-action-info">
						<el-icon :size="16">
							<Document />
						</el-icon>
						<span>{{ selectedFiles.length }} file{{ selectedFiles.length > 1 ? 's' : '' }} selected
							({{ selectedFilesSize }})</span>
					</div>
					<div class="batch-action-buttons">
						<el-button size="small" @click="clearFileSelection">Clear</el-button>
						<el-button size="small" type="primary" :icon="Download" @click="handleBatchDownload">
							Download as .tar.gz
						</el-button>
					</div>
				</div>
			</transition>
		</div>
		</UploadDropZone>

		<UploadConfirmDialog
			v-model="uploadDialogVisible"
			:destDir="currentDirectory"
			:files="uploadCandidates"
			:limits="uploadLimits?.upload"
			@confirm="onUploadConfirm"
			@cancel="onUploadCancel"
		/>

		<UploadProgressPanel
			:state="uploadService.state"
			@pause="uploadService.pauseAll"
			@resume="uploadService.resumeAll"
			@abort="uploadService.abortAll"
			@dismiss="onDismissUploadPanel"
		/>
	</div>
</template>

<script lang="ts" setup>
import { getNamespaces, getItemsInDir, getBackendHealth, getPagedItemsInDir, getVirtualFSStat, pingXrd, getTransferLimits } from '@/api/api';
import { onMounted, onBeforeUnmount, ref, watch, getCurrentInstance, computed } from 'vue';
import { useRouter, onBeforeRouteUpdate, isNavigationFailure, NavigationFailureType } from 'vue-router';
import { ElMessage, ElMessageBox } from 'element-plus';
import { Folder, Document, Download, Upload as UploadIcon } from '@element-plus/icons-vue';
import { useStorage } from '@vueuse/core'
import { displayErrorMessage, joinPaths } from '@/utils/utils';
import { escapeHtml } from '@/utils/escapeHtml';
import { segmentsToPath, browseLocation, parseBrowseParams, resolveBrowseTarget } from '@/utils/browsePath';
import { createDirectoryLoader } from '@/utils/directoryLoader';
import { installNavigationCounter } from '@/utils/navigationCounter';
import Toolbar from '../components/partials/BrowserXrdToolbar.vue';
import FileTable from '../components/partials/BrowserXrdFileTable.vue';
import { DownloadService } from '@/services/downloadService';
import { useNetworkStats } from '@/composables/useNetworkStats';
import UploadDropZone from '@/components/upload/UploadDropZone.vue';
import UploadConfirmDialog from '@/components/upload/UploadConfirmDialog.vue';
import UploadProgressPanel from '@/components/upload/UploadProgressPanel.vue';
import { uploadService } from '@/services/uploadService';

// Define props
const props = defineProps({
	// Storage namespace from the URL (/browse/<ns>/...); '' on a bare /browse.
	ns: {
		type: String,
		required: false,
		default: ''
	},
	path: {
		type: String,
		required: false,
		default: ''
	}
});

const router = useRouter();
const { appContext } = getCurrentInstance();
const app_colors = appContext.config.globalProperties.$app_colors;
const filters = appContext.config.globalProperties.$filters;

const initialPath = ref("");
const isBackendOnline = ref(false);
// Set once the initial directory has been resolved and loaded on mount. Guards
// the reconnect watcher below from racing that first load (see its comment).
const initialLoadDone = ref(false);
// Set once the server's initial directory is known. Until then a bare /browse
// cannot be resolved to a directory, so route updates are not loaded; the mount
// load reads the route when the initial directory arrives.
let initialDirResolved = false;
// Storage namespaces published by the backend; the first is the default. Only
// a URL concept for now: the API is called with the absolute path alone.
// Entries are { name, initialDir } with initialDir normalised.
let namespaceList: { name: string; initialDir: string }[] = [];
const currentNamespace = ref("");
// fullPath of a URL replace whose directory is already listed, so the route
// guard lets it through without listing it again.
let quietReplaceTarget: string | null = null;
// Set when the backend goes offline, so the watcher below reloads the listing
// only on a genuine reconnect and not on the first health check after mount.
let connectionLost = false;
// Set when the view unmounts. Requests started before that may still answer;
// their continuations must not drive the global router or raise toasts on the
// page the user went to.
let unmounted = false;
const vfsStat = ref(null);

const { updateLatency, updateQueryTime, _isPinging } = useNetworkStats();

const PAGE_SIZE = 500;

// The current directory path. A ref property
const currentDirectory = ref(useStorage('currentDirectory', '', sessionStorage));

// FileTable ref for clearing selection
const fileTableRef = ref(null);
// Batch selection state
const selectedFiles = ref([]);
// Computed total size of selected files
const selectedFilesSize = computed(() => {
	const total = selectedFiles.value.reduce((acc, f) => acc + (f.size || 0), 0);
	return filters.prettyBytes(total);
});

// computed ref
// The tooltip text based on the backend service status
const serviceStatusTooltip = computed(() => {
	return isBackendOnline.value ? 'Backend service is ONLINE' : 'Backend service is OFFLINE'
})
//// the color of the service status
const serviceStatusColor = computed(() => {
	return isBackendOnline.value ? app_colors.online : app_colors.offline
})

// Origin table data received from backend API
const tableData = ref([]);
// Define currentPage as a reactive property
const currentPage = ref(1); // default page
// Define pageSize as a reactive property
const pageSize = ref(10); // default page size
// Define totalPages as a reactive property
const totalPages = ref(0);
// Define total number of items
const totalItems = ref(0);
// Computed property of the table data.
// A filter or other modifiers can be added to change the data representation for the user
const filteredData = computed(() => {
	let data = [...tableData.value];
	let parentDirItem = null;

	// Check if we should show the ".." folder (parent directory)
	const shouldShowParentDir = currentDirectory.value && initialPath.value &&
		currentDirectory.value !== initialPath.value &&
		currentDirectory.value.startsWith(initialPath.value);

	if (shouldShowParentDir) {
		parentDirItem = {
			name: '..',
			type: 'dir',
			size: 0,
			dateTime: '',
			date_time: '',
			isParentDir: true
		};
	}

	// Apply any filtering logic here (search, type filters, etc.)
	// ... existing filter logic can be added here ...

	// Apply sorting to the data (excluding the parent directory)
	// Note: The sorting logic would go here when it's implemented
	// For now, we'll just maintain the original order

	// Add the parent directory at the top if it should be shown
	if (parentDirItem) {
		data.unshift(parentDirItem);
	}

	return data;
});

// Define the table loading state
const tableLoading = ref(false);

// Computed properties to count folders and files
const folderCount = computed(() => {
	return filteredData.value.filter(item => item.type === 'dir' && item.name !== '..').length;
});
const fileCount = computed(() => {
	return filteredData.value.filter(item => item.type !== 'dir').length;
});
// Computed property to calculate the total size of the files
const totalOnPageFileSize = computed(() => {
	const totalSize = filteredData.value
		.filter(item => item.type !== 'dir')
		.reduce((acc, item) => acc + item.size, 0);
	return filters.prettyBytes(totalSize);
});

// Declare totalFileCount variable
const totalFileCount = ref(0);
// Declare totalFolderCount variable
const totalFolderCount = ref(0);
// Declare cumulativeFileSize variable
const cumulativeFileSize = ref("");

let interval: number | undefined;

// Clear file selection when navigating to a different directory
watch(currentDirectory, () => {
	clearFileSelection();
});

/**
 * Watcher to check the backend service status.
 *
 * @param {boolean} newValue - The new value of the backend service status.
 * @returns {void}
 */
watch(isBackendOnline, async (newValue) => {
	if (!newValue) {
		displayErrorMessage(new Error('Backend service is offline.'))
		// Clear the table data
		tableData.value = [];
		connectionLost = true;
	}
	else {
		ElMessage({
			message: 'Backend service is online.',
			type: 'success',
		})
		// Reload the current directory only on a genuine reconnect — i.e. the
		// backend was seen offline after the initial mount load resolved the
		// directory. Loading here during the first connect would race
		// onMounted's initial-directory resolution and could restore a stale
		// persisted path, leaving the listing showing one folder while the path
		// bar shows another; it would also list the directory a second time.
		if (connectionLost && initialLoadDone.value && currentDirectory.value) {
			connectionLost = false;
			loadDirectory(currentDirectory.value);
		}
	}
});

/**
 * Function to fetch the backend service status.
 *
 * @returns {Promise<void>} Settles once isBackendOnline is updated.
 */
const fetchBackendServiceStatus = (): Promise<void> => {
	return getBackendHealth()
		.then(resp => {
			isBackendOnline.value = (resp.data.data == 'ok') ? true : false;
		})
		.catch(() => {
			isBackendOnline.value = false
		});
};

/**
 * Ping the XRD server to measure latency.
 * Runs periodically alongside health checks.
 */
const fetchXrdLatency = (): void => {
	if (_isPinging.value) return;
	_isPinging.value = true;
	pingXrd()
		.then(resp => {
			if (resp.data?.data?.latencyMs != null) {
				updateLatency(resp.data.data.latencyMs, resp.data.data.connectMs);
			}
		})
		.catch(() => {
			// Silently fail — latency will show as N/A
		})
		.finally(() => {
			_isPinging.value = false;
		});
};

/**
 * Retrieves the storage namespaces with their initial directories (one request
 * that gates all browsing) and loads the directory the URL names, falling back
 * to the default namespace's initial directory. Puts the namespace and
 * directory into the URL when it lacked them.
 *
 * Called on mount and retried from the periodic health check until it
 * succeeds, so a failed first request does not leave the view dead until a
 * page reload. It is a no-op while a request is in flight and once the
 * namespaces are known, so the directory is listed exactly once. Only the
 * first failure is reported to the user. The reconnect watcher does not
 * list the directory again: initialLoadDone is only set by this load.
 */
let namespacesLoading = false;
let namespacesLoadFailed = false;
const loadNamespaces = (): void => {
	if (unmounted || initialDirResolved || namespacesLoading) return;
	// Get the namespaces and the initial directory in one request.
	// This needs to be done before any other browsing operation.
	namespacesLoading = true
	getNamespaces()
		.then(async resp => {
			if (unmounted) return;
			const namespaces = Array.isArray(resp.data?.data) ? resp.data.data : [];
			if (namespaces.length === 0) {
				throw new Error('The backend published no storage namespace to browse.');
			}
			// Normalise the configured initial dirs ("/data/" -> "/data") so they
			// compare equal to paths read back from the URL (segmentsToPath).
			namespaceList = namespaces.map(entry => ({
				name: entry.name,
				initialDir: segmentsToPath(entry.initialDir)
			}));
			initialDirResolved = true

			// Resolve where to land. The route (props.ns, props.path) is the
			// source of truth for "stay where you were" across a reload, since
			// navigation keeps it in the URL. When the path is absent — e.g. an
			// OIDC re-login redirected away and dropped it — fall back to the
			// server's initial directory rather than the persisted
			// currentDirectory: that path may no longer be accessible after a
			// backend restart / re-login, and restoring it desynced the listing
			// from the path bar. A bare /browse, a namespace without a path and
			// an unknown namespace all land on the default namespace's initial
			// directory.
			// The props follow the route, so a navigation made while the
			// namespaces were still being fetched is the one that is loaded here.
			const target = resolveTarget({ ns: props.ns, path: props.path });
			if (target.unknownNamespace) showUnknownNamespace(props.ns);
			setCurrentNamespace(target.namespace);
			const homeDir = initialPath.value
			fetchVFSStat(homeDir)

			// Single authoritative load: loadDirectory lists the directory and,
			// on success, sets currentDirectory, so the path bar, the stored path
			// and the listing all agree.
			const result = await loadDirectory(target.path)
			if (unmounted) return;
			initialLoadDone.value = true
			if (result.status === 'failed') {
				// A reload or pasted link to a directory that cannot be listed.
				// There is no previous directory to stay in, so show the initial
				// directory instead of a stale persisted path over an empty table.
				currentDirectory.value = homeDir
				tableData.value = []
				if (target.path !== homeDir) {
					// The route guard lists the initial directory. When that
					// fails as well, the guard aborts the navigation; put the
					// initial directory into the URL anyway, so that the URL
					// and the path bar agree.
					const location = browseLocation(target.namespace, homeDir)
					const failure = await router.replace(location)
					if (!unmounted && isNavigationFailure(failure, NavigationFailureType.aborted)) {
						replaceUrlQuietly(location)
					}
					return
				}
			}
			// Put the namespace and directory into the URL (/browse ->
			// /browse/<ns>/<initial dir>) without listing the directory again.
			if (result.status !== 'stale' && !target.canonical) {
				replaceUrlQuietly(browseLocation(target.namespace, target.path))
			}
		})
		.catch((error) => {
			if (!error || unmounted) return
			// Report the first failure only: a retry that fails again stays
			// quiet instead of raising the same error every health check.
			if (namespacesLoadFailed) {
				console.debug('Retrying the namespaces failed again: %o', error)
				return
			}
			namespacesLoadFailed = true
			displayErrorMessage(error)
			// Force check the backend health
			fetchBackendServiceStatus()
		})
		.finally(() => {
			namespacesLoading = false
		})
}

/**
 * This function is called when the component is mounted.
 * It performs the following tasks:
 * 1. Sends a health check to the backend service periodically.
 * 2. Makes an immediate call to fetch the backend service status.
 * 3. Loads the namespaces and the directory the URL names (loadNamespaces).
 *    Until that succeeds, each periodic health check that finds the backend
 *    online retries it.
 */
onMounted(() => {
	// Listen for authorization errors from API interceptor
	const handleAuthDenied = (event) => {
		ElMessage({
			message: event.detail.message,
			type: 'error',
			duration: 10000,
			showClose: true,
			dangerouslyUseHTMLString: true
		});
	};

	window.addEventListener('auth:access-denied', handleAuthDenied);

	// Cleanup listener when component unmounts
	onBeforeUnmount(() => {
		window.removeEventListener('auth:access-denied', handleAuthDenied);
	});

	loadNamespaces()

	// Send a health check periodically
	interval = window.setInterval(() => {
		// Until the namespaces are known, retry them once the health check
		// finds the backend online. Not left to the isBackendOnline watcher:
		// it fires only on a change, and the namespaces request can fail on
		// its own (500, timeout) while the health check stays fine.
		fetchBackendServiceStatus().then(() => {
			if (!initialDirResolved && isBackendOnline.value) loadNamespaces();
		});
		fetchXrdLatency();
	}, 60000);
	// Make the first call immediately
	fetchBackendServiceStatus()
	fetchXrdLatency()
})

/**
 * Function to change the current directory to the initial path.
 *
 * @returns {void}
 */
const changeDirToInitialPath = async () => {
	console.log('User forced to change the directory to the initial path: %s', initialPath.value);
	// Push the new path to the router; the route guard loads it and updates
	// currentDirectory once the listing succeeds.
	routerPushNewPath(initialPath.value);
}

/**
 * Function to change the directory based on the breadcrumb.
 *
 * @param {number} index - The index of the breadcrumb item.
 * @returns {void}
 */
const changeDir = async (index: number) => {
	// Add initial path, as it's subtracted when populating the data in breadcrumb.
	let initialIndex = initialPath.value.split("/").length - 1;
	index += initialIndex;

	console.log('changeDir index: %d', index);
	const targetPath = currentDirectory.value.split("/").filter((_, i) => i <= index).join('/')

	// Push the new path to the router; the route guard loads it and updates
	// currentDirectory once the listing succeeds.
	routerPushNewPath(targetPath);
}

/**
 * Function to select a directory or download a file.
 *
 * @param {Object} row - The row object that contains the file or directory information.
 * @returns {void}
 */
const selectDir = async (row: { type: string; name: string; }) => {
	console.log('selectDir row element: %s', row.name);
	if (row.type == 'dir') {
		if (row.name === '..') {
			// Navigate up one level
			const pathParts = currentDirectory.value.split('/').filter(part => part !== '');
			if (pathParts.length > 0) {
				pathParts.pop(); // Remove the last directory
				const parentPath = pathParts.length > 0 ? '/' + pathParts.join('/') : '/';

				// Make sure we don't go above the initial path
				if (parentPath === initialPath.value ||
					(initialPath.value.startsWith(parentPath) && parentPath !== '/') ||
					(parentPath.startsWith(initialPath.value) && parentPath.length >= initialPath.value.length)) {
					console.log('selectDir go up to: %s', parentPath);

					// Push the new path to the router; the route guard loads it
					// and updates currentDirectory once the listing succeeds.
					routerPushNewPath(parentPath);
				}
			}
		} else {
			// Regular directory navigation. The route guard lists the target
			// before the navigation goes through, so a directory the user may
			// not read fails fast and the current listing stays intact (GH-44).
			// Listing it here as well would ask the backend twice.
			routerPushNewPath(joinPaths(currentDirectory.value, row.name));
		}
	} else {
		// File selected - redirect to download handler
		handleDownloadFile(row);
	}
}

/**
 * Starts a download and reports it. The browser does not tell the page when a
 * download begins, so the first message only says that it was requested. If the
 * server rejects the request, an error takes that message's place, however late
 * and also when the user has left this view by then.
 * @param {string} label - What is being downloaded, as shown to the user
 * @param {Function} start - Starts the download; gets the error callback
 */
const startDownload = (label: string, start: (onError: (reason: string) => void) => void) => {
	start((reason) => {
		notice.close();
		ElMessage({
			type: 'error',
			message: `Download failed: ${label} — ${reason}`,
			duration: 10000,
			showClose: true
		});
	});
	const notice = ElMessage({
		type: 'info',
		message: `Download requested: ${label} — see your browser's downloads`,
		duration: 5000
	});
};

/**
 * Handle file download. The transfer itself is owned by the browser's native
 * download engine (we only start it), so progress and completion show up in
 * the browser's downloads UI, not in the app.
 * @param {Object} row - The file row object
 */
const handleDownloadFile = async (row: { name: string; size?: number }) => {
	const filePath = joinPaths(currentDirectory.value, row.name);

	try {
		// Show confirmation dialog
		await ElMessageBox.confirm(
			'Do you want to download this file?',
			filePath,
			{
				confirmButtonText: 'Download',
				cancelButtonText: 'Cancel',
				type: 'info'
			}
		);

		startDownload(row.name, (onError) => DownloadService.downloadFile(filePath, row.name, onError));
	} catch (error) {
		if (error === 'cancel' || error === 'close') {
			console.log('Download cancelled by user');
		} else {
			console.error('Download error:', error);
			ElMessage({
				type: 'error',
				message: `Download error: ${error instanceof Error ? error.message : 'Unknown error'}`,
				duration: 5000
			});
		}
	}
}

/**
 * Handle selection change from FileTable
 */
const handleSelectionChange = (selection: any[]) => {
	selectedFiles.value = selection;
};

/**
 * Clear file selection
 */
const clearFileSelection = () => {
	selectedFiles.value = [];
	fileTableRef.value?.clearSelection();
};

/**
 * Handle batch download of selected files as tar.gz
 */
const handleBatchDownload = async () => {
	if (selectedFiles.value.length === 0) return;

	const fileNames = selectedFiles.value.map(f => f.name);
	const totalSize = selectedFiles.value.reduce((acc, f) => acc + (f.size || 0), 0);

	try {
		await ElMessageBox.confirm(
			`Download ${fileNames.length} file${fileNames.length > 1 ? 's' : ''} (${filters.prettyBytes(totalSize)}) as a .tar.gz archive?`,
			'Batch Download',
			{
				confirmButtonText: 'Download',
				cancelButtonText: 'Cancel',
				type: 'info'
			}
		);

		startDownload(`${fileNames.length} file${fileNames.length > 1 ? 's' : ''}`, (onError) =>
			DownloadService.downloadBatch(currentDirectory.value, fileNames, onError));
	} catch (error) {
		if (error === 'cancel' || error === 'close') {
			console.log('Batch download cancelled by user');
		} else {
			console.error('Batch download error:', error);
			ElMessage({
				type: 'error',
				message: `Batch download error: ${error instanceof Error ? error.message : 'Unknown error'}`,
				duration: 5000
			});
		}
	}
};

/**
 * Function to get the virtual filesystem statistics.
 *
 * @param {string} path - The path to get stats for.
 * @returns {void}
 */
const fetchVFSStat = (path: string = '/') => {
	getVirtualFSStat(path)
		.then(resp => { vfsStat.value = resp.data.data })
		.catch((error) => {
			if (error) {
				console.warn('Failed to fetch VFS stats:', error.message);
				vfsStat.value = null;
			}
		})
}

/**
 * Executes before the route is updated, i.e. on every navigation between
 * directories: a click, the breadcrumb, back/forward. Lists the target first
 * and lets the navigation through only when that succeeds. A failed listing
 * aborts the navigation, so the URL, the path bar and the table all stay on
 * the previous directory. A listing is committed only while its navigation is
 * still the one going through.
 * @param {Object} to - The new route that we are navigating to.
 */
// Counts the navigations the router starts (already installed by the app
// router, ahead of its auth guard). A guard load whose navigation is no longer
// the latest is dropped, so the table never shows a directory the URL does not.
const latestNavigation = installNavigationCounter(router);
onBeforeRouteUpdate(async (to) => {
	console.debug('onBeforeRouteUpdate to: %o', to);
	// Before the namespaces and the initial directory are known there is
	// nothing to resolve a bare /browse against. Let the navigation through;
	// the mount load picks the final route up.
	if (!initialDirResolved) return;
	// The mount load already listed this directory; it only fixes the URL.
	if (quietReplaceTarget !== null && to.fullPath === quietReplaceTarget) return;
	// Vue Router has already decoded the segments.
	const parsed = parseBrowseParams(to.params);
	const target = resolveTarget(parsed);
	if (target.unknownNamespace) {
		showUnknownNamespace(parsed.ns);
		return false;
	}
	// A bare /browse or /browse/<ns>: go to the namespace's initial directory
	// instead. The redirected navigation comes back here and lists it.
	if (!target.canonical) return browseLocation(target.namespace, target.path);
	const navigation = latestNavigation();
	const isCurrent = () => navigation === latestNavigation();
	let result = await loadDirectory(target.path, { isCurrent });
	// 'stale' while this navigation is still the latest: a refresh of the
	// current directory (an upload finished, the backend came back) started
	// meanwhile and took the listing over. The user's navigation wins: list
	// the target again.
	while (result.status === 'stale' && isCurrent()) {
		result = await loadDirectory(target.path, { isCurrent });
	}
	if (result.status === 'failed') return false;
	if (result.status === 'loaded') setCurrentNamespace(target.namespace);
	// 'stale' or 'cancelled': the router has started another navigation and
	// cancelled this one already; answering false as well would make it step
	// the history back a second time.
});

/**
 * Fetches the listing of a directory without touching any view state.
 *
 * @param {string} path - The directory to list.
 * @returns {Promise<Object>} - The listing payload of the backend.
 * @throws {Error} When the backend refuses or fails to list the directory.
 */
const fetchListing = async (path: string) => {
	console.log("Listing dir: " + path);
	const resp = await getItemsInDir(path);
	// An empty directory has no items and is not an error; only an actual
	// error code and message is.
	if (resp.data.items == null && resp.data.code != 200 && resp.data.error != "") {
		throw new Error(resp.data.error);
	}
	return resp.data;
};

// Bumped whenever the table gets new content (a directory listing or a page
// of it), so a page response that arrives after newer content is dropped.
let listingVersion = 0;

/**
 * Makes a fetched listing the current directory: updates the path bar, the
 * stored path and the table in one step.
 *
 * @param {string} path - The directory the listing belongs to.
 * @param {Object} data - The listing payload returned by fetchListing.
 */
const applyListing = (path: string, data) => {
	listingVersion++;
	currentDirectory.value = path;
	// A new listing starts on its first page.
	currentPage.value = 1;
	if (data.items != null) {
		tableData.value = data.items;
		pageSize.value = data.pageSize;
		totalPages.value = data.totalPages;
		totalItems.value = data.totalItems;
		totalFileCount.value = data.totalFileCount;
		totalFolderCount.value = data.totalFolderCount;
		cumulativeFileSize.value = filters.prettyBytes(data.cumulativeFileSize);
		if (data.queryTimeMs != null) updateQueryTime(data.queryTimeMs);
	} else {
		// Empty directory
		tableData.value = [];
		pageSize.value = PAGE_SIZE;
		totalPages.value = 0;
		totalItems.value = 0;
		totalFileCount.value = 0;
		totalFolderCount.value = 0;
		cumulativeFileSize.value = "0 B";
	}
};

// Fetch-then-commit: nothing changes until the listing has arrived, and a
// response that a newer load has overtaken is dropped.
const directoryLoader = createDirectoryLoader({ fetchListing, commit: applyListing });

/**
 * Loads a directory and, when the listing succeeds, makes it the current one.
 * On failure it reports the error and leaves the current directory and its
 * listing as they were (GH-44).
 *
 * @param {string} path - The path of the directory to load. If not provided, the initial path value will be used.
 * @param {Object} [options] - Passed to the directory loader.
 * @param {() => boolean} [options.isCurrent] - Asked before the result is used;
 *   when it answers false the result is dropped silently ('cancelled').
 * @returns {Promise<{status: 'loaded' | 'failed' | 'stale' | 'cancelled', error?: Error}>}
 */
const loadDirectory = async (path, options: { isCurrent?: () => boolean } = {}) => {
	let pathTmp = path || initialPath.value;
	if (Array.isArray(pathTmp)) {
		pathTmp = pathTmp.join('/');
	}
	// Show the loading spinner. The table keeps the previous listing meanwhile.
	tableLoading.value = true;
	// A listing that answers after the view has unmounted is dropped silently.
	const result = await directoryLoader(pathTmp, {
		isCurrent: () => !unmounted && (!options.isCurrent || options.isCurrent())
	});
	// A newer load is in flight and owns the spinner.
	if (result.status === 'stale') return result;
	tableLoading.value = false;
	if (result.status === 'failed') {
		// Check the backend health
		fetchBackendServiceStatus();
		// The message is rendered as HTML. The path can come straight from a
		// URL and the backend may echo it in its error, so escape both.
		displayErrorMessage(new Error(`Error received from the backend while listing: ${escapeHtml(pathTmp)}<br>${escapeHtml(result.error.message)}`));
	}
	return result;
};

/**
 * Function to navigate to a new path using the router.
 *
 * @param {string | string[]} _path - The new path to navigate to.
 * @returns {void}
 */
const routerPushNewPath = (_path) => {
	console.log('routerPushNewPath: %s', _path);
	// Until the namespaces have arrived there is no namespace to put into the
	// URL, and a URL without one would read the first directory as the
	// namespace. Ignore the click: when the backend is down the view already
	// reports it, and when it is slow the mount load lands the user shortly.
	if (!initialDirResolved || currentNamespace.value === '') {
		console.debug('routerPushNewPath: namespaces not known yet, ignoring %s', _path);
		return;
	}
	let pathTmp = _path || initialPath.value;
	if (Array.isArray(pathTmp)) {
		pathTmp = pathTmp.join('/');
	}

	// Pass real segments; Vue Router encodes each one, so the URL reads
	// /browse/hebe/ceres/cool/slivova rather than one %2F-encoded string.
	router.push(browseLocation(currentNamespace.value, pathTmp));
};

/**
 * Resolves the directory a browse URL stands for against the namespaces the
 * backend published. Only valid once initialDirResolved is set.
 *
 * @param {{ ns: string, path: string }} parsed - The namespace and path from the URL.
 */
const resolveTarget = (parsed: { ns: string; path: string }) =>
	resolveBrowseTarget(parsed, namespaceList);

/**
 * Makes a namespace the current one: URLs built by the view carry it, and the
 * home button, breadcrumb and ".." use its initial directory.
 *
 * @param {string} name - A namespace the backend published.
 */
const setCurrentNamespace = (name: string) => {
	const entry = namespaceList.find(n => n.name === name) ?? namespaceList[0];
	currentNamespace.value = entry.name;
	initialPath.value = entry.initialDir;
};

/**
 * Replaces the URL with the location of the directory that is already listed,
 * without the route guard listing it a second time.
 */
const replaceUrlQuietly = async (location) => {
	const target = router.resolve(location).fullPath;
	quietReplaceTarget = target;
	try {
		await router.replace(location);
	} finally {
		if (quietReplaceTarget === target) quietReplaceTarget = null;
	}
};

/**
 * Reports a namespace from the URL that the backend does not know.
 *
 * @param {string} ns - The namespace as it appeared in the URL.
 */
const showUnknownNamespace = (ns: string) => {
	// The message is rendered as HTML and the namespace comes from the URL.
	displayErrorMessage(new Error(`Unknown storage namespace in the URL: ${escapeHtml(ns)}`));
};

/**
 * Function to handle page change event.
 *
 * @param {number} page - The new page number.
 * @returns {void}
 */
const handlePageChange = async (page: number) => {
	console.log('handlePageChange: %d', page);
	const path = currentDirectory.value;
	const version = ++listingVersion;
	let items;
	try {
		const resp = await getPagedItemsInDir(path, page, PAGE_SIZE);
		// Handle empty directory gracefully - this is normal and not an error.
		// Only an actual error code and message is an error.
		if (resp.data.items == null && resp.data.code != 200 && resp.data.error != "") {
			throw new Error(resp.data.error);
		}
		items = resp.data.items ?? [];
	} catch (error) {
		// Another directory or page was shown meanwhile, or the view is gone;
		// this one is moot.
		if (unmounted || version !== listingVersion) return;
		// Check backend health and show error
		fetchBackendServiceStatus();
		// The message is rendered as HTML; escape the path and the backend's error.
		displayErrorMessage(new Error(`Error received from the backend while listing: ${escapeHtml(path)}<br>${escapeHtml(error.message)}`));
		return;
	}
	// Another directory or page was shown meanwhile; do not overwrite it.
	if (version !== listingVersion) return;
	tableData.value = items;
	currentPage.value = page;
};

/**
 * Called before the component is unmounted.
 * Stops late responses from acting and clears the interval if it exists.
 */
onBeforeUnmount(() => {
	unmounted = true;
	if (interval) {
		clearInterval(interval);
	}
});

// ------------------------------------------------------------------
// Upload flow
// ------------------------------------------------------------------

// Hidden <input type="file"> reference; triggered by the Upload button in
// the toolbar via openFilePicker().
const fileInputRef = ref(null);

// Dialog visibility and the files the user intends to upload (after
// enumeration). Each item is shaped for UploadConfirmDialog.
const uploadDialogVisible = ref(false);
const uploadCandidates = ref([]);

// Raw File/FileSystemEntry source held between drop/picker and the dialog
// confirmation so we can feed it to the uploadService.prepare() later.
// Currently we call prepare() eagerly so the panel reflects the right list;
// kept as a placeholder should the flow ever change to deferred preparation.
// let pendingSource = null;

// Cached server-side transfer limits (fetched once at mount).
const uploadLimits = ref(null);

// Fetch transfer limits once at mount. Intentionally not awaited from
// onMounted — failure is non-fatal (dialog just won't show hints).
getTransferLimits()
	.then((resp) => { uploadLimits.value = resp.data?.data ?? resp.data; })
	.catch(() => { /* limits unavailable; dialog will still work */ });

function openFilePicker() {
	if (fileInputRef.value) {
		fileInputRef.value.value = '';
		fileInputRef.value.click();
	}
}

async function onFilesChosen(evt) {
	const files = evt.target?.files;
	if (!files || !files.length) return;
	await prepareUploadCandidates({ kind: 'files', files });
}

async function onFilesDropped(payload) {
	await prepareUploadCandidates(payload);
}

async function prepareUploadCandidates(payload) {
	// Until the first directory is listed, currentDirectory may still hold the
	// previous session's path, which is not the one on screen.
	if (!initialLoadDone.value) {
		ElMessage.warning('Please wait until the directory has loaded');
		return;
	}
	if (!currentDirectory.value) {
		ElMessage.warning('Please select a destination directory first');
		return;
	}
	let items;
	try {
		items = await uploadService.enumerate(
			payload.kind === 'items' ? payload.items : payload.files
		);
	} catch (err) {
		// The message is rendered as HTML.
		displayErrorMessage(new Error(`Failed to read selection: ${escapeHtml(err?.message ?? String(err))}`));
		return;
	}
	if (!items.length) return;

	// Probe current-dir listing for conflict detection. We rely on the
	// already-loaded tableData so no extra round-trip is needed for the
	// common case where the user uploads into the current view.
	const existing = new Set();
	for (const it of (tableData.value || [])) {
		if (it && it.name) existing.add(it.name);
	}
	uploadCandidates.value = items.map((it) => ({
		relPath: it.relPath,
		size: it.file.size,
		// Heuristic: a top-level-only match counts as a conflict. Subdir
		// conflicts are resolved authoritatively by the server on session
		// creation; we just surface the obvious cases in the dialog.
		conflict: existing.has(it.relPath.split('/')[0]) ? 'exists' : 'none',
	}));

	// Initialize the service's file list up-front so the dialog and panel
	// reflect the same data structure.
	uploadService.prepare(items);
	uploadDialogVisible.value = true;
}

function onUploadCancel() {
	uploadDialogVisible.value = false;
	uploadCandidates.value = [];
}

async function onUploadConfirm(decisions) {
	uploadDialogVisible.value = false;
	const destDir = currentDirectory.value;
	try {
		await uploadService.start(destDir, decisions);
	} catch (err) {
		// The message is rendered as HTML.
		displayErrorMessage(new Error(`Upload failed: ${escapeHtml(err?.message ?? String(err))}`));
	}
	// The directory refresh is driven by the status watcher below, not here:
	// an upload that is paused and later resumed finishes inside resumeAll()'s
	// drive loop, long after this start() call has returned, so refreshing here
	// would miss it.
}

// Refresh the listing whenever an upload batch reaches a successful terminal
// state, so newly uploaded files appear. Watching the status (rather than
// refreshing after start()) catches completions from both the initial run and
// a post-pause resumeAll(); 'completed' is only set when at least one file was
// actually uploaded.
watch(
	() => uploadService.state.status,
	(status) => {
		if (status === 'completed') {
			loadDirectory(currentDirectory.value);
		}
	}
);

function onDismissUploadPanel() {
	// Clears the panel and aborts any server-side sessions still alive, so
	// dismissing a paused/failed batch frees its concurrency slot right away.
	uploadService.reset();
}
</script>

<style scoped>
/* Main container styles */
.browse-view {
	height: 100%;
	display: flex;
	flex-direction: column;
	overflow: hidden;
	/* Hide overflow on the main container */
}

.file-browser-container {
	flex: 1;
	display: flex;
	flex-direction: column;
	height: 100%;
	overflow: hidden;
	/* Hide overflow on the file browser container */
	min-height: 0;
	/* Important: allows flex child to shrink below content size */
}

/* Sticky header section that contains toolbar and pagination */
.sticky-header-section {
	position: sticky;
	top: 0;
	z-index: 1000;
	/* Higher z-index to ensure it stays above content */
	background: var(--el-bg-color);
	border-bottom: 1px solid var(--el-border-color-light);
	box-shadow: 0 2px 4px rgba(0, 0, 0, 0.1);
	overflow: visible;
	/* Allow content to be visible but prevent scrollbars */
	flex-shrink: 0;
	/* Prevent shrinking */
}

.toolbar-header {
	background: var(--el-bg-color);
	color: var(--el-text-color-primary);
	padding: 16px 24px;
	border-bottom: 1px solid var(--el-border-color-lighter);
	overflow: hidden;
	/* Prevent scrollbars on toolbar */
}

.pagination-header {
	display: flex;
	justify-content: center;
	background: var(--el-bg-color);
	padding: 12px 24px;
	border-top: 1px solid var(--el-border-color-lighter);
	overflow: hidden;
	/* Prevent scrollbars on pagination */
}

/* Scrollable file table container */
.file-table-container {
	flex: 1;
	overflow-y: auto;
	overflow-x: hidden;
	/* Hide horizontal scrollbar */
	padding: 16px 24px;
	background: var(--el-bg-color-page);
	min-height: 0;
	/* Important: allows flex child to shrink below content size */
	display: flex;
	flex-direction: column;
	position: relative;
	/* For absolute positioning of empty state overlay */
}

/* Ensure the table has proper spacing from the scrollbar */
:deep(.el-table) {
	margin-right: 8px;
	/* Add margin to prevent overlap with scrollbar */
}

/* Fixed right column styling to prevent scrollbar overlap */
:deep(.el-table .el-table__fixed-right) {
	right: 8px;
	/* Offset the fixed right column to account for scrollbar */
}

/* GitHub-style pagination sizing */
:deep(.el-pagination) {
	font-size: var(--dh-font-size-sm);
}

:deep(.el-pagination .el-pager li) {
	font-size: var(--dh-font-size-sm);
}

/* Responsive adjustments */
@media (max-width: 768px) {

	.toolbar-header,
	.file-table-container,
	.pagination-header {
		padding: 12px 16px;
	}

	/* Adjust table spacing on mobile */
	:deep(.el-table) {
		margin-right: 4px;
	}

	:deep(.el-table .el-table__fixed-right) {
		right: 4px;
	}
}

/* Floating batch download action bar */
.batch-action-bar {
	position: fixed;
	bottom: 0;
	left: 0;
	right: 0;
	display: flex;
	align-items: center;
	justify-content: space-between;
	padding: 12px 24px;
	background: var(--el-bg-color);
	border-top: 1px solid var(--el-border-color-light);
	box-shadow: 0 -2px 12px rgba(0, 0, 0, 0.15);
	z-index: 1001;
}

.batch-action-info {
	display: flex;
	align-items: center;
	gap: 8px;
	font-size: var(--dh-font-size-sm);
	color: var(--el-text-color-primary);
}

.batch-action-buttons {
	display: flex;
	align-items: center;
	gap: 8px;
}

/* Slide-up transition */
.slide-up-enter-active,
.slide-up-leave-active {
	transition: transform 0.3s ease, opacity 0.3s ease;
}

.slide-up-enter-from,
.slide-up-leave-to {
	transform: translateY(100%);
	opacity: 0;
}
</style>
