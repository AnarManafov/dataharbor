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
import { getInitialDirPath, getItemsInDir, getBackendHealth, getPagedItemsInDir, getVirtualFSStat, pingXrd, getTransferLimits } from '@/api/api';
import { onMounted, onBeforeUnmount, ref, watch, getCurrentInstance, computed } from 'vue';
import { useRouter, onBeforeRouteUpdate } from 'vue-router';
import { ElMessage, ElMessageBox } from 'element-plus';
import { Folder, Document, Download, Upload as UploadIcon } from '@element-plus/icons-vue';
import { useStorage } from '@vueuse/core'
import { displayErrorMessage, joinPaths } from '@/utils/utils';
import { escapeHtml } from '@/utils/escapeHtml';
import { pathToSegments, segmentsToPath } from '@/utils/browsePath';
import { createDirectoryLoader } from '@/utils/directoryLoader';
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
// Set when the backend goes offline, so the watcher below reloads the listing
// only on a genuine reconnect and not on the first health check after mount.
let connectionLost = false;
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
 * @returns {void}
 */
const fetchBackendServiceStatus = (): void => {
	getBackendHealth()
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
 * This function is called when the component is mounted.
 * It performs the following tasks:
 * 1. Sends a health check to the backend service periodically.
 * 2. Makes an immediate call to fetch the backend service status.
 * 3. Retrieves the initial directory path and sets it as the current directory if there is no value in the storage.
 * 4. Sets the initial path value to the home directory.
 * 5. Retrieves the Xrd host name.
 * 6. Handles any errors that occur during the process, displaying an error message and forcing a backend service health check.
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

	// Get the initial directory path.
	// This needs to be done before any other browsing operation.
	getInitialDirPath()
		.then(async resp => {
			// Normalise the configured initial dir ("/data/" -> "/data") so it
			// compares equal to paths read back from the URL (segmentsToPath).
			let homeDir = segmentsToPath(resp.data.data)
			initialPath.value = homeDir
			fetchVFSStat(homeDir)

			// Resolve where to land. The route path (props.path) is the source of
			// truth for "stay where you were" across a reload, since navigation
			// keeps it in the URL. When it is absent — e.g. an OIDC re-login
			// redirected away and dropped it — fall back to the server's initial
			// directory rather than the persisted currentDirectory: that path may
			// no longer be accessible after a backend restart / re-login, and
			// restoring it desynced the listing from the path bar.
			// props.path is already decoded by Vue Router; a bare /browse gives '/'.
			const targetPath = props.path && props.path !== '/' ? props.path : homeDir;

			// Single authoritative load: loadDirectory lists the directory and,
			// on success, sets currentDirectory, so the path bar, the stored path
			// and the listing all agree.
			const result = await loadDirectory(targetPath)
			initialLoadDone.value = true
			if (result.status === 'failed') {
				// A reload or pasted link to a directory that cannot be listed.
				// There is no previous directory to stay in, so show the initial
				// directory instead of a stale persisted path over an empty table.
				currentDirectory.value = homeDir
				tableData.value = []
				if (targetPath !== homeDir) {
					router.replace({ name: 'browse', params: { path: pathToSegments(homeDir) } })
				}
			}
		})
		.catch((error) => {
			if (error) {
				displayErrorMessage(error)
				// Force check the backend health
				fetchBackendServiceStatus()
			}
		})

	// Send a health check periodically
	interval = window.setInterval(() => {
		fetchBackendServiceStatus();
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
			// Regular directory navigation
			// IMPORTANT: Calculate the target path but DON'T update currentDirectory yet
			// We need to verify user has permission to access this directory first
			const targetPath = joinPaths(currentDirectory.value, row.name);
			console.log('Attempting to navigate to: %s', targetPath);

			try {
				// Show loading state but DON'T clear tableData yet
				// If navigation fails (e.g., access denied), the user stays in the current
				// directory with its listing intact, avoiding a stuck empty state (GH-44)
				tableLoading.value = true;

				// Try to list the target directory BEFORE navigating
				// This will trigger authorization check and fail fast if user doesn't have access
				const resp = await getItemsInDir(targetPath);

				// Success! User has permission, now we can safely navigate
				currentDirectory.value = targetPath;
				console.log('selectDir: %s', currentDirectory.value);

				// Update the table with the new directory contents
				if (resp.data.items != null) {
					tableData.value = resp.data.items;
					pageSize.value = resp.data.pageSize;
					totalPages.value = resp.data.totalPages;
					totalItems.value = resp.data.totalItems;
					totalFileCount.value = resp.data.totalFileCount;
					totalFolderCount.value = resp.data.totalFolderCount;
					cumulativeFileSize.value = filters.prettyBytes(resp.data.cumulativeFileSize);
					if (resp.data.queryTimeMs != null) updateQueryTime(resp.data.queryTimeMs);
				} else {
					tableData.value = [];
				}

				// Push the new path to the router ONLY after successful navigation
				routerPushNewPath(currentDirectory.value);
			} catch (error) {
				// Authorization or other error occurred
				// currentDirectory.value is unchanged, so no path corruption
				console.error('Failed to navigate to directory:', targetPath, error);

				// The error will be displayed by the global error handler (auth:access-denied event)
				// or by the API error normalization in api.js
				ElMessage({
					message: error.message || 'You do not have permission to access this directory',
					type: 'error',
					duration: 5000,
					showClose: true
				});
			} finally {
				tableLoading.value = false;
			}
		}
	} else {
		// File selected - redirect to download handler
		handleDownloadFile(row);
	}
}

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

		DownloadService.downloadFile(filePath, row.name);

		ElMessage({
			type: 'success',
			message: `Download started: ${row.name} — see your browser's downloads`,
			duration: 5000
		});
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

		DownloadService.downloadBatch(currentDirectory.value, fileNames);

		ElMessage({
			type: 'success',
			message: `Download started: ${fileNames.length} files — see your browser's downloads`,
			duration: 5000
		});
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
 * the previous directory.
 * @param {Object} to - The new route that we are navigating to.
 */
let latestNavigation = 0;
onBeforeRouteUpdate(async (to) => {
	console.debug('onBeforeRouteUpdate to: %o', to);
	// Vue Router has already decoded the segments; a bare /browse means the
	// initial directory.
	const navigation = ++latestNavigation;
	const path = segmentsToPath(to.params.path);
	const result = await loadDirectory(path !== '/' ? path : initialPath.value);
	if (result.status === 'failed') return false;
	// 'stale': a newer load owns the listing now. When that is a newer
	// navigation, the router has already cancelled this one; answering false
	// as well would make it step the history back a second time. When it is a
	// refresh of the current directory, abort, or the URL would end up over a
	// listing that is not its own.
	if (result.status === 'stale' && navigation === latestNavigation) return false;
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
const loadDirectory = async (path, options = {}) => {
	let pathTmp = path || initialPath.value;
	if (Array.isArray(pathTmp)) {
		pathTmp = pathTmp.join('/');
	}
	// Show the loading spinner. The table keeps the previous listing meanwhile.
	tableLoading.value = true;
	const result = await directoryLoader(pathTmp, options);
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
	let pathTmp = _path || initialPath.value;
	if (Array.isArray(pathTmp)) {
		pathTmp = pathTmp.join('/');
	}

	// Pass real segments; Vue Router encodes each one, so the URL reads
	// /browse/ceres/cool/slivova rather than one %2F-encoded string.
	router.push({ name: 'browse', params: { path: pathToSegments(pathTmp) } });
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
		// Another directory or page was shown meanwhile; this one is moot.
		if (version !== listingVersion) return;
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
 * Clears the interval if it exists.
 */
onBeforeUnmount(() => {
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
