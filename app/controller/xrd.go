package controller

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"go-hep.org/x/hep/xrootd/xrdfs"

	"github.com/AnarManafov/dataharbor/app/common"
	"github.com/AnarManafov/dataharbor/app/config"
	"github.com/AnarManafov/dataharbor/app/middleware"
	"github.com/AnarManafov/dataharbor/app/request"
	"github.com/AnarManafov/dataharbor/app/response"
)

// StreamingConfig defines buffer size for file streaming
const (
	// Pagination defaults balance user experience with server performance constraints
	defaultPageSize uint32 = 500 // Minimizes round trips while preventing server overload
	minPageSize     uint32 = 5   // Prevents API abuse that could degrade service quality
)

// Download buffer settings are now configured via config.XRD.Download
// Default: 2MB buffer, 4MB flush interval (optimal for multi-GB files over WAN)

// Download slot management prevents resource exhaustion from concurrent
// downloads. It uses the shared per-user SlotManager (see common/slots.go),
// the same mechanism uploads use — the release handle is idempotent, which
// fixes the double-release bug that previously forced this limit to be disabled.
var (
	downloadSlotsOnce sync.Once
	downloadSlots     *common.SlotManager

	// downloadFileSystem opens the storage connection of one download; the
	// returned cleanup closes it. Variable so tests can use another server and
	// observe the cleanup.
	downloadFileSystem = func(ctx context.Context, token string) (xrdfs.FileSystem, func(), error) {
		return common.GetXRDClient().GetFileSystem(ctx, token)
	}
)

// downloadFileCloseTimeout bounds closing the XRootD file after a download. The
// download slot is held for that long at most once streaming is over.
const downloadFileCloseTimeout = 5 * time.Second

// getDownloadSlots returns the lazily-initialized per-user concurrency limiter
// for downloads. The per-user cap comes from xrd.download.max_concurrent_per_user.
func getDownloadSlots() *common.SlotManager {
	downloadSlotsOnce.Do(func() {
		downloadSlots = common.NewSlotManager("download", config.GetConfig().XRD.Download.MaxConcurrentPerUser)
	})
	return downloadSlots
}

// DownloadFile streams files directly from XRootD using native client
// Single-client approach ensures reliability before adding complexity like connection pooling
func DownloadFile(c *gin.Context) {
	filePath := c.Query("path")
	if filePath == "" {
		response.Error(c, http.StatusBadRequest, "File path parameter is required")
		return
	}

	// Validate file path to prevent directory traversal attacks
	if err := validateFilePath(filePath); err != nil {
		response.Error(c, http.StatusBadRequest, "Invalid file path")
		return
	}

	// Rate limiting prevents server resource exhaustion from concurrent downloads
	// Get user token for both authentication and rate limiting
	var userToken string
	if token, exists := middleware.GetUserToken(c); exists {
		userToken = token
	}

	// Enforce the per-user concurrency limit. The release handle is idempotent
	// and deferred, so the slot is freed on every return path.
	slotRelease, slotErr := getDownloadSlots().Acquire(getUserKey(c))
	if slotErr != nil {
		response.Error(c, http.StatusTooManyRequests,
			"Too many concurrent downloads. Please wait for a current download to complete.")
		return
	}
	defer slotRelease()

	// Get filesystem interface using simple client
	ctx := context.Background()
	fs, cleanup, err := downloadFileSystem(ctx, userToken)
	if err != nil {
		common.GetLogger().Errorw("Failed to get filesystem client", "error", err)

		// Check if this is an authorization error
		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "You are not authorized to access the storage system. Please check your credentials.")
			return
		}

		response.Error(c, http.StatusInternalServerError, "Failed to connect to storage")
		return
	}
	defer cleanup()
	// Deferred again, after cleanup, so that it runs before it: the slot must not
	// wait for the storage connection to close.
	defer slotRelease()

	// Get file metadata first
	fileInfo, err := fs.Stat(ctx, filePath)
	if err != nil {
		common.GetLogger().Errorw("Failed to get file info", "error", err, "path", filePath)
		response.Error(c, http.StatusNotFound, "File not found or inaccessible")
		return
	}

	// Log download attempt with unique ID for tracking
	downloadID := fmt.Sprintf("dl_%d", time.Now().UnixNano())
	common.GetLogger().Infow("Starting file download",
		"downloadID", downloadID,
		"path", filePath,
		"size", fileInfo.Size(),
		"user", getUserKey(c))

	// Track download start time for speed calculation
	downloadStartTime := time.Now()
	// Set response headers for browser download
	filename := filepath.Base(filePath)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", sanitizeFilename(filename)))
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")

	// Set the content length - this is actually important for browsers to show progress
	c.Header("Content-Length", fmt.Sprintf("%d", fileInfo.Size()))

	// Add Accept-Ranges header for future resume download support
	c.Header("Accept-Ranges", "bytes")

	// Set status and start streaming immediately
	c.Status(http.StatusOK)

	// Force headers to be sent to trigger download dialog
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}

	// Start streaming file using native client
	streamErr := streamFileSimple(c, fs, filePath, userToken, downloadStartTime, fileInfo.Size(), downloadID)
	if streamErr != nil {
		common.GetLogger().Errorw("Failed to stream file", "downloadID", downloadID, "error", streamErr, "path", filePath)
		// Cannot send error response here as headers are already sent
		return
	}

	// Log successful completion
	common.GetLogger().Infow("Download completed successfully", "downloadID", downloadID, "path", filePath, "user", getUserKey(c))
}

// streamFileSimple implements basic streaming without pooling or parallelism
// This approach prioritizes reliability and debugging over performance optimization
func streamFileSimple(c *gin.Context, fs xrdfs.FileSystem, filePath string, _ string, startTime time.Time, fileSize int64, downloadID string) error {
	// Use request context with longer timeout for large file downloads
	// Calculate timeout based on file size: minimum 5 minutes, plus 1 minute per GB
	timeoutMinutes := max(
		// 5 min base + 1 min per GB
		5+int(fileSize/(1024*1024*1024)),
		// At least 30 minutes for any download
		30)
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeoutMinutes)*time.Minute)
	defer cancel()

	common.GetLogger().Infow("Opening file with simple approach", "downloadID", downloadID, "path", filePath)

	// Multiple open modes attempted because XRootD file permissions can vary by installation
	// OpenModeOtherRead tried first as it matches go-hep library test examples
	file, err := fs.Open(ctx, filePath, xrdfs.OpenModeOtherRead, xrdfs.OpenOptionsNone)
	if err != nil {
		common.GetLogger().Warnw("Failed with OpenModeOtherRead, trying OpenModeOwnerRead", "error", err)
		// Create a new context for the retry attempt
		retryCtx, retryCancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer retryCancel()

		// Fallback needed because some XRootD setups require owner-level permissions
		file, err = fs.Open(retryCtx, filePath, xrdfs.OpenModeOwnerRead, xrdfs.OpenOptionsNone)
		if err != nil {
			common.GetLogger().Errorw("Failed to open file with any mode", "error", err, "path", filePath)
			return fmt.Errorf("failed to open file: %w", err)
		}
	}

	common.GetLogger().Infow("File opened successfully", "downloadID", downloadID, "path", filePath)

	defer func() {
		if closeErr := common.CloseFile(ctx, file, downloadFileCloseTimeout); closeErr != nil {
			common.GetLogger().Errorw("Failed to close file", "error", closeErr, "path", filePath)
		}
	}()

	// Get download buffer settings from configuration
	cfg := config.GetConfig()
	bufferSize := cfg.XRD.Download.BufferSize
	flushInterval := int64(cfg.XRD.Download.FlushInterval)

	// Optimized buffer size for better streaming performance
	buffer := make([]byte, bufferSize)
	offset := int64(0)
	totalRead := int64(0)
	lastFlushTime := time.Now()

	common.GetLogger().Infow("Starting file streaming",
		"downloadID", downloadID,
		"path", filePath,
		"bufferSize", bufferSize,
		"flushInterval", flushInterval)

	// Log progress every 100MB for large files
	progressLogInterval := int64(100 * 1024 * 1024) // 100MB
	nextProgressLog := progressLogInterval

	// Send the first chunk immediately to kickstart browser progress
	n, err := file.ReadAt(buffer, offset)
	if n > 0 {
		// Write first chunk immediately
		if _, writeErr := c.Writer.Write(buffer[:n]); writeErr != nil {
			return fmt.Errorf("failed to write initial chunk to client: %w", writeErr)
		}

		// Flush immediately to start progress indication
		if flusher, ok := c.Writer.(http.Flusher); ok {
			flusher.Flush()
		}

		offset += int64(n)
		totalRead += int64(n)
	}

	if err != nil && err != io.EOF {
		common.GetLogger().Errorw("Initial read error", "error", err, "path", filePath)
		return fmt.Errorf("failed to read initial chunk from file: %w", err)
	}

	// Continue with the rest of the file
	// Note: XRootD ReadAt doesn't return io.EOF, it returns n=0 when no more data
	for err == nil && totalRead < fileSize {
		// ReadAt provides consistent behavior compared to Read() for XRootD protocol
		n, err = file.ReadAt(buffer, offset)

		if n > 0 {
			// Write data immediately
			if _, writeErr := c.Writer.Write(buffer[:n]); writeErr != nil {
				return fmt.Errorf("failed to write to client: %w", writeErr)
			}

			offset += int64(n)
			totalRead += int64(n)

			// Adaptive flushing based on data rate and time
			shouldFlush := false

			// Flush at configured interval (e.g., every 4MB for high-speed connections)
			if totalRead%flushInterval == 0 {
				shouldFlush = true
			}

			// Also flush every 500ms (for slow connections)
			timeSinceLastFlush := time.Since(lastFlushTime)
			if timeSinceLastFlush >= 500*time.Millisecond {
				shouldFlush = true
			}

			if shouldFlush {
				if flusher, ok := c.Writer.(http.Flusher); ok {
					flusher.Flush()
					lastFlushTime = time.Now()
				}
			}

			// Log progress for large files
			if totalRead >= nextProgressLog {
				common.GetLogger().Infow("Download progress",
					"path", filePath,
					"bytesTransferred", totalRead,
					"MB", totalRead/(1024*1024))
				nextProgressLog += progressLogInterval
			}
		}

		// Handle read completion and errors
		if err != nil {
			if err == io.EOF {
				// Check if we've read all expected data
				if totalRead == fileSize {
					common.GetLogger().Infow("File streaming completed successfully", "path", filePath, "totalRead", totalRead, "fileSize", fileSize)
				} else {
					common.GetLogger().Infow("File streaming completed (partial)", "path", filePath, "totalRead", totalRead, "fileSize", fileSize)
				}
				break
			}
			common.GetLogger().Errorw("Read error", "error", err, "path", filePath, "offset", offset)
			return fmt.Errorf("failed to read from file: %w", err)
		}

		// XRootD may return n=0 without error when reaching EOF
		if n == 0 {
			common.GetLogger().Infow("File streaming completed (EOF detected)", "path", filePath, "totalRead", totalRead, "fileSize", fileSize)
			break
		}

		// Client disconnect detection prevents wasted server resources
		// Only check for disconnect if we haven't reached the expected file size
		if totalRead < fileSize {
			select {
			case <-c.Request.Context().Done():
				common.GetLogger().Warnw("Client disconnected during download", "path", filePath, "totalRead", totalRead, "fileSize", fileSize)
				return fmt.Errorf("client disconnected during download")
			default:
				// Continue streaming
			}
		}
	}

	// Final flush to ensure all data is sent
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}

	// Calculate download speed and log completion statistics
	downloadDuration := time.Since(startTime)
	downloadSpeedBytesPerSec := float64(totalRead) / downloadDuration.Seconds()
	downloadSpeedMBPerSec := downloadSpeedBytesPerSec / (1024 * 1024)

	// Determine if download was complete
	isComplete := totalRead == fileSize
	completionStatus := "COMPLETE"
	if !isComplete {
		completionStatus = "PARTIAL"
	}

	common.GetLogger().Infow("File download finished",
		"downloadID", downloadID,
		"path", filePath,
		"user", getUserKey(c),
		"status", completionStatus,
		"totalBytes", totalRead,
		"expectedBytes", fileSize,
		"duration", downloadDuration.String(),
		"speedMBps", fmt.Sprintf("%.2f", downloadSpeedMBPerSec),
		"speedBytesPerSec", fmt.Sprintf("%.0f", downloadSpeedBytesPerSec))

	// Expose server-measured download metrics via trailing headers
	c.Header("X-Download-Duration-Ms", fmt.Sprintf("%d", downloadDuration.Milliseconds()))
	c.Header("X-Download-Speed-Mbps", fmt.Sprintf("%.2f", downloadSpeedMBPerSec))
	c.Header("X-Download-Bytes-Total", fmt.Sprintf("%d", totalRead))

	return nil
}

// ListDirectory uses native XRootD API instead of command-line tools
// Direct API calls provide better error handling and avoid shell command overhead
func ListDirectory(c *gin.Context) {
	query := c.Request.URL.Query().Get("dir")
	if query == "" {
		response.Error(c, http.StatusBadRequest, "Directory parameter is required")
		return
	}

	// Use simple client
	simpleClient := common.GetXRDClient()

	// Get user token for authentication
	var authToken string
	if token, exists := middleware.GetUserToken(c); exists {
		authToken = token
	}

	// List directory contents with reasonable timeout - simple approach like working tests
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second) // Back to 1 minute - tests showed ~3ms
	defer cancel()

	entries, err := simpleClient.ListDirectory(ctx, query, authToken)
	if err != nil {
		common.GetLogger().Errorw("Failed to list directory", "error", err, "path", query)

		// Check if this is an authorization error
		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "You are not authorized to access this directory. Please check your credentials.")
			return
		}

		response.Error(c, http.StatusInternalServerError, "Failed to list directory")
		return
	}

	// Convert native entries to our API format
	apiEntries := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		apiEntry := map[string]any{
			"name":  entry.Name(),
			"isDir": entry.IsDir(),
			"size":  entry.Size(),
			"mtime": entry.ModTime().Unix(),
		}
		apiEntries = append(apiEntries, apiEntry)
	}

	response.JSON(c, http.StatusOK, gin.H{
		"directory": query,
		"entries":   apiEntries,
	})
}

// GetFileInfo retrieves file metadata using native client
func GetFileInfo(c *gin.Context) {
	filePath := c.Query("path")
	if filePath == "" {
		response.Error(c, http.StatusBadRequest, "File path parameter is required")
		return
	}

	// Use simple client
	simpleClient := common.GetXRDClient()

	// Get user token for authentication
	var authToken string
	if token, exists := middleware.GetUserToken(c); exists {
		authToken = token
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	fs, cleanup, err := simpleClient.GetFileSystem(ctx, authToken)
	if err != nil {
		// Check if this is an authorization error
		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "You are not authorized to access the storage system. Please check your credentials.")
			return
		}

		response.Error(c, http.StatusInternalServerError, "Failed to connect to storage")
		return
	}
	defer cleanup()

	fileInfo, err := fs.Stat(ctx, filePath)
	if err != nil {
		// Check if this is an authorization error
		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "You are not authorized to access this file.")
			return
		}

		response.Error(c, http.StatusNotFound, "File not found")
		return
	}

	response.JSON(c, http.StatusOK, gin.H{
		"name":  fileInfo.Name(),
		"size":  fileInfo.Size(),
		"mtime": fileInfo.ModTime().Unix(),
		"isDir": fileInfo.IsDir(),
	})
}

// Namespace describes one browsable XRootD namespace in /browse/<name>/... URLs.
type Namespace struct {
	Name       string `json:"name"`
	InitialDir string `json:"initialDir"`
}

// FetchNamespaces returns the browsable namespaces. Currently exactly one:
// the configured XRootD endpoint.
func FetchNamespaces(c *gin.Context) {
	cfg := config.GetConfig()
	response.Success(c, []Namespace{{Name: cfg.XRD.Namespace, InitialDir: cfg.XRD.InitialDir}})
}

// FetchInitialDir returns the configured initial directory
func FetchInitialDir(c *gin.Context) {
	cfg := config.GetConfig()
	response.Success(c, cfg.XRD.InitialDir)
}

// FetchHostName returns the XRootD server hostname
func FetchHostName(c *gin.Context) {
	cfg := config.GetConfig()
	response.Success(c, cfg.XRD.Host)
}

// FetchDirItemsByPage handles paginated directory listing
func FetchDirItemsByPage(c *gin.Context) {
	var req request.DirectoryItemsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailWithErr(c, *response.SystemErr(err))
		return
	}

	// Validate the page number when pagination is enabled
	if req.Page < 1 {
		response.FailWithErr(c, *response.SystemErr(fmt.Errorf("invalid page number")))
		return
	}

	// Validate the directory path
	dirPath := req.Path
	if len(dirPath) == 0 {
		response.FailWithErr(c, *response.SystemErr(fmt.Errorf("empty directory path to list")))
		return
	}

	// Use simple client
	simpleClient := common.GetXRDClient()

	// Get user token for authentication
	var authToken string
	if token, exists := middleware.GetUserToken(c); exists {
		authToken = token
	}

	// List directory contents with reasonable timeout - simple approach like working tests
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second) // Back to 1 minute - tests showed ~3ms
	defer cancel()

	common.GetLogger().Debug("Starting directory listing: ", dirPath)

	queryStart := time.Now()
	entries, err := simpleClient.ListDirectory(ctx, dirPath, authToken)
	queryTimeMs := time.Since(queryStart).Milliseconds()
	if err != nil {
		common.GetLogger().Errorw("Failed to list directory", "error", err, "path", dirPath)

		// Check if this is an authorization error
		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "You are not authorized to access this directory. Please check your credentials.")
			return
		}

		response.FailWithErr(c, *response.SystemErr(err))
		return
	}
	common.GetLogger().Debugw("Successfully retrieved directory entries", "count", len(entries), "path", dirPath)

	// Handle empty directory case explicitly
	if len(entries) == 0 {
		common.GetLogger().Infow("Directory is empty, returning empty response", "path", dirPath)
		emptyResponse := gin.H{
			"code":               200,
			"items":              []any{}, // Empty array
			"totalItems":         0,
			"pageSize":           req.PageSize,
			"totalPages":         0,
			"totalFileCount":     0,
			"totalFolderCount":   0,
			"cumulativeFileSize": 0,
			"queryTimeMs":        queryTimeMs,
		}
		c.JSON(http.StatusOK, emptyResponse)
		return
	}

	// Convert to internal format for pagination
	common.GetLogger().Debugw("Converting directory entries to internal format", "count", len(entries))
	files := make([]xrdDirEntry, 0, len(entries))
	for i, entry := range entries {
		// Add detailed logging for problematic entries
		if i < 5 || i >= len(entries)-5 { // Log first and last 5 entries
			common.GetLogger().Debugw("Processing entry",
				"index", i,
				"name", entry.Name(),
				"size", entry.Size(),
				"isDir", entry.IsDir(),
				"modTime", entry.ModTime())
		}

		// Check for potential data issues
		entryName := entry.Name()

		// CRITICAL: Check for file names that can break XRootD protocol parsing
		if strings.Contains(entryName, "\n") {
			common.GetLogger().Errorw("Found file with newline in name - this breaks XRootD protocol parsing",
				"index", i,
				"filename", entryName,
				"path", dirPath,
				"suggestion", "File names with newlines are not supported by XRootD protocol")
			// Skip this file to prevent protocol parsing errors
			continue
		}

		if strings.Contains(entryName, "\r") {
			common.GetLogger().Warnw("Found file with carriage return in name - potential parsing issue",
				"index", i,
				"filename", entryName,
				"path", dirPath)
		}

		if !utf8.ValidString(entryName) {
			common.GetLogger().Warnw("Invalid UTF-8 sequence in entry name", "index", i, "name", entryName)
			entryName = strings.ToValidUTF8(entryName, "")
		}

		if len(entryName) == 0 {
			common.GetLogger().Warnw("Found entry with empty name", "index", i)
			continue // Skip entries with empty names
		}

		// Validate size value
		entrySize := entry.Size()
		if entrySize < 0 {
			common.GetLogger().Warnw("Found entry with negative size", "name", entryName, "size", entrySize)
			entrySize = 0 // Normalize negative sizes
		}

		// Validate modification time
		modTime := entry.ModTime()
		if modTime.IsZero() {
			common.GetLogger().Warnw("Found entry with zero modification time", "name", entryName)
			modTime = time.Now() // Use current time as fallback
		}

		files = append(files, xrdDirEntry{
			name:  entryName,
			dt:    modTime,
			size:  uint64(entrySize),
			isDir: entry.IsDir(),
		})
	}
	common.GetLogger().Debugw("Completed conversion to internal format", "finalCount", len(files))

	common.GetLogger().Debugw("Fetched items from directory", "count", len(files), "path", dirPath)

	// Enforce minimum page size to prevent performance issues
	pageSize := max(req.PageSize, minPageSize)

	if len(files) > math.MaxUint32 {
		response.FailWithErr(c, *response.SystemErr(fmt.Errorf("directory contains too many items")))
		return
	}
	totalItems := uint32(len(files))                     //#nosec G115 -- overflow guarded by the check above
	totalPages := (totalItems + pageSize - 1) / pageSize // Ceiling division ensures partial pages are counted

	common.GetLogger().Debugw("Pagination info", "page", req.Page, "pageSize", pageSize, "totalItems", totalItems, "totalPages", totalPages)

	if req.Page > uint32(totalPages) {
		response.FailWithErr(c, *response.SystemErr(fmt.Errorf("page number out of range")))
		return
	}

	// Calculate slice boundaries based on pagination settings
	startIndex := (req.Page - 1) * pageSize
	endIndex := min(startIndex+pageSize, totalItems)

	var items []response.DirectoryItemResponse
	var totalFileCount, totalFolderCount, cumulativeFileSize uint64

	// Calculate totals for ALL items first (efficient single pass)
	common.GetLogger().Debugw("Calculating statistics for all items", "totalItems", len(files))
	for _, d := range files {
		if d.isDir {
			totalFolderCount++
		} else {
			totalFileCount++
			cumulativeFileSize += d.size
		}
	}
	common.GetLogger().Debugw("Statistics calculated",
		"totalFileCount", totalFileCount,
		"totalFolderCount", totalFolderCount,
		"cumulativeFileSize", cumulativeFileSize)

	// Process only visible items for the current page
	common.GetLogger().Debugw("Processing visible items for page",
		"startIndex", startIndex,
		"endIndex", endIndex,
		"itemsToProcess", endIndex-startIndex)
	for i, d := range files[startIndex:endIndex] {
		// Sanitize file names consistently using our comprehensive sanitization function
		sanitizedName := sanitizeFilename(d.name)

		// Format time safely
		var timeStr string
		if d.dt.IsZero() {
			timeStr = time.Now().Format("2006-01-02 15:04:05")
		} else {
			timeStr = d.dt.Format("2006-01-02 15:04:05")
		}

		item := response.DirectoryItemResponse{
			Name:     sanitizedName,
			DateTime: timeStr,
			Size:     d.size,
		}
		if d.isDir {
			item.Type = "dir"
		} else {
			item.Type = "file"
		}
		items = append(items, item)

		// Log first few items for debugging
		if i < 3 {
			common.GetLogger().Debugw("Processed page item",
				"index", i,
				"name", item.Name,
				"type", item.Type,
				"size", item.Size)
		}
	}
	common.GetLogger().Debugw("Completed processing visible items", "processedCount", len(items))

	// Return paginated response
	common.GetLogger().Debugw("Preparing JSON response",
		"totalItems", totalItems,
		"pageSize", pageSize,
		"totalPages", totalPages,
		"itemsInResponse", len(items))

	response := gin.H{
		"code":               200,
		"items":              items,
		"totalItems":         totalItems,
		"pageSize":           pageSize,
		"totalPages":         totalPages,
		"totalFileCount":     totalFileCount,
		"totalFolderCount":   totalFolderCount,
		"cumulativeFileSize": cumulativeFileSize,
		"queryTimeMs":        queryTimeMs,
	}

	common.GetLogger().Debugw("Sending JSON response", "responseKeys", len(response))
	c.JSON(http.StatusOK, response)
}

// GetInitialDirectory returns configurable initial directory with possible user customization
// Allows for user-specific starting points based on authentication claims
// GetInitialDirectory provides user-specific starting directories
// Allows for personalized file browsing experience based on authentication claims
func GetInitialDirectory(c *gin.Context) {
	claims, _ := middleware.GetUserClaims(c)

	// Root directory as default avoids assumptions about user permissions
	initialDir := "/"

	if claims != nil {
		// User-specific directories could enhance security and user experience
		if sub, ok := claims["sub"].(string); ok {
			common.GetLogger().Infow("User accessing initial directory", "subject", sub)
			// Future enhancement: custom per-user directories
			// initialDir = "/users/" + username
		}
	}

	response.JSON(c, http.StatusOK, gin.H{
		"directory": initialDir,
	})
}

// GetHostName returns the XRootD server hostname for client configuration
func GetHostName(c *gin.Context) {
	cfg := config.GetConfig()
	response.JSON(c, http.StatusOK, gin.H{
		"hostname": cfg.XRD.Host,
	})
}

// Utility types and functions

// xrdDirEntry represents a directory entry
type xrdDirEntry struct {
	name  string
	dt    time.Time
	size  uint64
	isDir bool
}

// FetchVirtualFSStat returns virtual filesystem statistics for the current path
func FetchVirtualFSStat(c *gin.Context) {
	path := c.Query("path")
	if path == "" {
		path = "/"
	}

	simpleClient := common.GetXRDClient()

	var authToken string
	if token, exists := middleware.GetUserToken(c); exists {
		authToken = token
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	stat, err := simpleClient.VirtualStat(ctx, path, authToken)
	if err != nil {
		common.GetLogger().Errorw("Failed to get virtual filesystem stats", "error", err, "path", path)

		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "You are not authorized to access filesystem statistics.")
			return
		}

		response.Error(c, http.StatusInternalServerError, "Failed to retrieve filesystem statistics")
		return
	}

	response.Success(c, gin.H{
		"nodesRW":            stat.NumberRW,
		"freeSpaceMB":        stat.FreeRW,
		"utilizationPercent": stat.UtilizationRW,
		"nodesStaging":       stat.NumberStaging,
		"freeSpaceStagingMB": stat.FreeStaging,
		"utilizationStaging": stat.UtilizationStaging,
	})
}

// PingXRD measures the round-trip latency to the XRootD server
// by performing a lightweight stat operation on the configured initial directory
func PingXRD(c *gin.Context) {
	simpleClient := common.GetXRDClient()
	cfg := config.GetConfig()

	var authToken string
	if token, exists := middleware.GetUserToken(c); exists {
		authToken = token
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Use the configured initial directory as the probe path — it is guaranteed
	// to be accessible since all other XRD operations use the same base path.
	// Probing "/" may fail on servers where root is not user-accessible.
	probePath := cfg.XRD.InitialDir
	if probePath == "" {
		probePath = "/"
	}

	connStart := time.Now()
	fs, cleanup, err := simpleClient.GetFileSystem(ctx, authToken)
	if err != nil {
		common.GetLogger().Errorw("Ping failed: could not connect to XRD", "error", err)
		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "Not authorized to access storage")
			return
		}
		response.Error(c, http.StatusServiceUnavailable, "XRD server unavailable")
		return
	}
	defer cleanup()
	connectMs := float64(time.Since(connStart).Microseconds()) / 1000.0

	statStart := time.Now()
	_, err = fs.Stat(ctx, probePath)
	latencyMs := float64(time.Since(statStart).Microseconds()) / 1000.0

	if err != nil {
		common.GetLogger().Warnw("Ping stat failed", "error", err, "latencyMs", latencyMs, "path", probePath)
		response.Error(c, http.StatusServiceUnavailable, "XRD server not responding")
		return
	}

	response.Success(c, response.PingResponse{
		LatencyMs: latencyMs,
		ConnectMs: connectMs,
		Status:    "ok",
		Server:    cfg.XRD.Host,
	})
}

// validateFilePath prevents path traversal attacks and ensures safe file access
// Strict validation is critical since paths are passed directly to XRootD
func validateFilePath(filePath string) error {
	// Directory traversal protection prevents access outside intended directories
	if strings.Contains(filePath, "..") {
		return fmt.Errorf("path contains directory traversal")
	}

	// Absolute paths prevent ambiguity in file resolution
	if !strings.HasPrefix(filePath, "/") {
		return fmt.Errorf("path must be absolute")
	}

	// Null bytes and control characters can cause protocol-level issues
	if strings.ContainsAny(filePath, "\x00\r\n") {
		return fmt.Errorf("path contains invalid characters")
	}

	return nil
}

// getUserKey creates stable identifier using user's JWT subject claim
// This ensures consistent user identification across token refreshes
func getUserKey(c *gin.Context) string {
	// Get user claims from JWT token
	claims, ok := middleware.GetUserClaims(c)
	if ok && claims != nil {
		// Use the "sub" (subject) claim as stable user identifier
		if sub, ok := claims["sub"].(string); ok && sub != "" {
			return fmt.Sprintf("user_%s", sub)
		}
	}

	// Fallback when no sub claim is available: a keyed fingerprint of the
	// token. The key is logged, so it must not be an unkeyed hash of the
	// bearer token. Fingerprint is stable only within this process, which is
	// enough: download slots and upload sessions are in-memory only.
	if userToken, ok := middleware.GetUserToken(c); ok && userToken != "" {
		return "user_" + common.Fingerprint(userToken)
	}

	return "anonymous"
}

// sanitizeFilename removes or replaces dangerous characters in filenames
// Also ensures valid UTF-8 encoding to prevent protocol parsing issues
func sanitizeFilename(filename string) string {
	// First ensure UTF-8 validity
	if !utf8.ValidString(filename) {
		var buf strings.Builder
		for _, r := range filename {
			if r == utf8.RuneError {
				buf.WriteRune('_') // Replace invalid characters with underscore
			} else {
				buf.WriteRune(r)
			}
		}
		filename = buf.String()
	}

	// Remove path separators and other dangerous characters
	sanitized := strings.ReplaceAll(filename, "/", "_")
	sanitized = strings.ReplaceAll(sanitized, "\\", "_")
	sanitized = strings.ReplaceAll(sanitized, "..", "_")
	sanitized = strings.ReplaceAll(sanitized, "\x00", "")

	// Also sanitize other potentially problematic characters
	sanitized = strings.ReplaceAll(sanitized, "\n", "_")
	sanitized = strings.ReplaceAll(sanitized, "\r", "_")

	// Limit length
	if len(sanitized) > 255 {
		sanitized = sanitized[:255]
	}

	return sanitized
}

// validateBatchFileName validates a single filename for batch download.
// Rejects names containing path separators, traversal sequences, or control characters.
func validateBatchFileName(name string) error {
	if name == "" {
		return fmt.Errorf("empty filename")
	}
	if strings.Contains(name, "/") || strings.Contains(name, "\\") {
		return fmt.Errorf("filename contains path separator")
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("filename contains directory traversal")
	}
	if strings.ContainsAny(name, "\x00\r\n") {
		return fmt.Errorf("filename contains invalid characters")
	}
	if !utf8.ValidString(name) {
		return fmt.Errorf("filename contains invalid UTF-8")
	}
	return nil
}

// bindBatchDownloadRequest accepts the batch download parameters either as the
// canonical JSON body or as a classic HTML form post (`basePath` plus repeated
// `files` fields). The form variant exists for browsers where the download has
// to be driven by native form navigation instead of fetch streaming (Safari
// blocks the service-worker machinery StreamSaver relies on).
func bindBatchDownloadRequest(c *gin.Context, req *request.BatchDownloadRequest) error {
	switch c.ContentType() {
	case "application/x-www-form-urlencoded", "multipart/form-data":
		req.BasePath = c.PostForm("basePath")
		req.Files = c.PostFormArray("files")
		if req.BasePath == "" || len(req.Files) == 0 {
			return fmt.Errorf("basePath and files form fields are required")
		}
		return nil
	default:
		return c.ShouldBindJSON(req)
	}
}

// DownloadMultipleFiles streams multiple files as a tar (optionally gzipped) archive.
// Each file is read from XRootD and written to the tar stream on-the-fly — no server-side caching.
func DownloadMultipleFiles(c *gin.Context) {
	var req request.BatchDownloadRequest
	if err := bindBatchDownloadRequest(c, &req); err != nil {
		response.Error(c, http.StatusBadRequest, "Invalid request body")
		return
	}

	cfg := config.GetConfig()

	// Validate file count
	if len(req.Files) == 0 {
		response.Error(c, http.StatusBadRequest, "No files specified for download")
		return
	}
	maxFiles := cfg.XRD.Download.MaxBatchFiles
	if maxFiles <= 0 {
		maxFiles = 100
	}
	if len(req.Files) > maxFiles {
		response.Error(c, http.StatusBadRequest, fmt.Sprintf("Too many files: %d exceeds maximum of %d", len(req.Files), maxFiles))
		return
	}

	// Validate base path
	if err := validateFilePath(req.BasePath); err != nil {
		response.Error(c, http.StatusBadRequest, "Invalid base path")
		return
	}

	// Validate each filename and construct full paths
	fullPaths := make([]string, len(req.Files))
	for i, name := range req.Files {
		if err := validateBatchFileName(name); err != nil {
			response.Error(c, http.StatusBadRequest, fmt.Sprintf("Invalid filename %q: %s", name, err.Error()))
			return
		}
		fullPath := req.BasePath + "/" + name
		if err := validateFilePath(fullPath); err != nil {
			response.Error(c, http.StatusBadRequest, fmt.Sprintf("Invalid file path for %q", name))
			return
		}
		fullPaths[i] = fullPath
	}

	// Get user token
	var userToken string
	if token, exists := middleware.GetUserToken(c); exists {
		userToken = token
	}

	// Enforce the per-user concurrency limit (shared with single-file downloads).
	slotRelease, slotErr := getDownloadSlots().Acquire(getUserKey(c))
	if slotErr != nil {
		response.Error(c, http.StatusTooManyRequests,
			"Too many concurrent downloads. Please wait for a current download to complete.")
		return
	}
	defer slotRelease()

	// Get single XRD filesystem connection for all files
	ctx := context.Background()
	fs, cleanup, err := downloadFileSystem(ctx, userToken)
	if err != nil {
		common.GetLogger().Errorw("Batch download: failed to get filesystem", "error", err)
		if common.IsAuthError(err) {
			response.Error(c, http.StatusForbidden, "You are not authorized to access the storage system. Please check your credentials.")
			return
		}
		response.Error(c, http.StatusInternalServerError, "Failed to connect to storage")
		return
	}
	defer cleanup()
	defer slotRelease() // runs before cleanup, see DownloadFile

	// Stat all files upfront — fail fast if any file is missing or is a directory
	type fileInfo struct {
		path    string
		name    string
		size    int64
		modTime time.Time
	}
	files := make([]fileInfo, 0, len(fullPaths))
	var totalRawSize int64

	for i, fp := range fullPaths {
		info, statErr := fs.Stat(ctx, fp)
		if statErr != nil {
			common.GetLogger().Errorw("Batch download: failed to stat file", "path", fp, "error", statErr)
			response.Error(c, http.StatusNotFound, fmt.Sprintf("File not found or inaccessible: %s", req.Files[i]))
			return
		}
		if info.IsDir() {
			response.Error(c, http.StatusBadRequest, fmt.Sprintf("Cannot download directory: %s", req.Files[i]))
			return
		}
		files = append(files, fileInfo{
			path:    fp,
			name:    req.Files[i],
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		totalRawSize += info.Size()
	}

	// Enforce total size limit
	maxSizeMB := cfg.XRD.Download.MaxBatchSizeMB
	if maxSizeMB <= 0 {
		maxSizeMB = 10240
	}
	maxSizeBytes := int64(maxSizeMB) * 1024 * 1024
	if totalRawSize > maxSizeBytes {
		response.Error(c, http.StatusBadRequest, fmt.Sprintf("Total download size (%d MB) exceeds maximum allowed (%d MB)",
			totalRawSize/(1024*1024), maxSizeMB))
		return
	}

	// Generate download ID and archive filename
	downloadID := fmt.Sprintf("batch_%d", time.Now().UnixNano())
	dirName := sanitizeFilename(filepath.Base(req.BasePath))
	timestamp := time.Now().Format("20060102-150405")

	useCompression := cfg.XRD.Download.BatchCompression
	var archiveFilename string
	var contentType string
	if useCompression {
		archiveFilename = fmt.Sprintf("dataharbor-%s-%s.tar.gz", dirName, timestamp)
		contentType = "application/gzip"
	} else {
		archiveFilename = fmt.Sprintf("dataharbor-%s-%s.tar", dirName, timestamp)
		contentType = "application/x-tar"
	}

	common.GetLogger().Infow("Starting batch download",
		"downloadID", downloadID,
		"fileCount", len(files),
		"totalRawSize", totalRawSize,
		"compression", useCompression,
		"user", getUserKey(c))

	// Set response headers
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", archiveFilename))
	c.Header("Content-Type", contentType)
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("X-Download-Expected-Bytes", fmt.Sprintf("%d", totalRawSize))
	c.Header("X-Download-File-Count", fmt.Sprintf("%d", len(files)))
	c.Status(http.StatusOK)

	// Flush headers immediately
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}

	// Build writer chain
	var tarWriter *tar.Writer
	var gzWriter *gzip.Writer

	if useCompression {
		gzWriter = gzip.NewWriter(c.Writer)
		tarWriter = tar.NewWriter(gzWriter)
	} else {
		tarWriter = tar.NewWriter(c.Writer)
	}

	// Stream each file into the tar archive
	bufferSize := cfg.XRD.Download.BufferSize
	if bufferSize <= 0 {
		bufferSize = 2 * 1024 * 1024
	}
	flushInterval := int64(cfg.XRD.Download.FlushInterval)
	if flushInterval <= 0 {
		flushInterval = 4 * 1024 * 1024
	}

	startTime := time.Now()
	var totalWritten int64
	var failedFiles []string

	for _, fi := range files {
		// Check for client disconnect between files
		select {
		case <-c.Request.Context().Done():
			common.GetLogger().Warnw("Batch download: client disconnected",
				"downloadID", downloadID,
				"filesCompleted", len(files)-len(failedFiles),
				"totalWritten", totalWritten)
			return
		default:
		}

		written, streamErr := streamFileToTar(c, fs, tarWriter, fi.path, fi.name, fi.size, fi.modTime, bufferSize, flushInterval, downloadID)
		totalWritten += written
		if streamErr != nil {
			common.GetLogger().Errorw("Batch download: failed to stream file",
				"downloadID", downloadID,
				"file", fi.name,
				"error", streamErr)
			failedFiles = append(failedFiles, fi.name)
		}
	}

	// If any files failed, add an error manifest to the archive
	if len(failedFiles) > 0 {
		var errContent strings.Builder
		errContent.WriteString("The following files could not be fully downloaded:\n")
		for _, name := range failedFiles {
			errContent.WriteString("  - " + name + "\n")
		}
		errHeader := &tar.Header{
			Name:    "_DOWNLOAD_ERRORS.txt",
			Size:    int64(len(errContent.String())),
			Mode:    0o644,
			ModTime: time.Now(),
		}
		if writeErr := tarWriter.WriteHeader(errHeader); writeErr == nil {
			_, _ = tarWriter.Write([]byte(errContent.String()))
		}
	}

	// Close tar writer (writes end-of-archive marker) before gzip
	if err := tarWriter.Close(); err != nil {
		common.GetLogger().Warnw("Batch download: failed to close tar writer",
			"downloadID", downloadID,
			"error", err)
	}
	if gzWriter != nil {
		if err := gzWriter.Close(); err != nil {
			common.GetLogger().Warnw("Batch download: failed to close gzip writer",
				"downloadID", downloadID,
				"error", err)
		}
	}

	// Final flush
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}

	// Log completion
	duration := time.Since(startTime)
	speedMBps := float64(totalWritten) / duration.Seconds() / (1024 * 1024)

	common.GetLogger().Infow("Batch download finished",
		"downloadID", downloadID,
		"fileCount", len(files),
		"failedFiles", len(failedFiles),
		"totalBytes", totalWritten,
		"duration", duration.String(),
		"speedMBps", fmt.Sprintf("%.2f", speedMBps),
		"compression", useCompression,
		"user", getUserKey(c))
}

// streamFileToTarTimeout returns a file-size-based context timeout for streaming a single
// file into a tar archive. Small files keep a 30-minute minimum; larger files get additional
// time based on a conservative 1 MiB/s minimum transfer rate.
func streamFileToTarTimeout(fileSize int64) time.Duration {
	const (
		minTimeout        = 30 * time.Minute
		transferOverhead  = 5 * time.Minute
		minBytesPerSecond = int64(1 << 20) // 1 MiB/s
	)

	if fileSize <= 0 {
		return minTimeout
	}

	sizeBasedTimeout := time.Duration(fileSize/minBytesPerSecond) * time.Second
	if fileSize%minBytesPerSecond != 0 {
		sizeBasedTimeout += time.Second
	}

	timeout := sizeBasedTimeout + transferOverhead
	if timeout < minTimeout {
		return minTimeout
	}

	return timeout
}

// streamFileToTar writes a single file from XRD into the tar archive.
// Returns the number of bytes read from the file and any error encountered.
func streamFileToTar(c *gin.Context, fs xrdfs.FileSystem, tw *tar.Writer, filePath string, fileName string, fileSize int64, modTime time.Time, bufferSize int, flushInterval int64, downloadID string) (int64, error) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), streamFileToTarTimeout(fileSize))
	defer cancel()

	// Write tar header
	header := &tar.Header{
		Name:    fileName,
		Size:    fileSize,
		Mode:    0o644,
		ModTime: modTime,
	}
	if err := tw.WriteHeader(header); err != nil {
		return 0, fmt.Errorf("failed to write tar header for %s: %w", fileName, err)
	}

	// Open file from XRD
	file, err := fs.Open(ctx, filePath, xrdfs.OpenModeOtherRead, xrdfs.OpenOptionsNone)
	if err != nil {
		// Try fallback mode
		retryCtx, retryCancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer retryCancel()
		file, err = fs.Open(retryCtx, filePath, xrdfs.OpenModeOwnerRead, xrdfs.OpenOptionsNone)
		if err != nil {
			return 0, fmt.Errorf("failed to open file %s: %w", fileName, err)
		}
	}
	defer func() {
		if closeErr := common.CloseFile(ctx, file, downloadFileCloseTimeout); closeErr != nil {
			common.GetLogger().Warnw("Batch download: failed to close file",
				"downloadID", downloadID, "error", closeErr, "path", filePath)
		}
	}()

	// Stream file content in chunks
	buffer := make([]byte, bufferSize)
	offset := int64(0)
	totalRead := int64(0)
	lastFlushTime := time.Now()
	bytesSinceFlush := int64(0)

	var loopErr error

	for totalRead < fileSize {
		n, readErr := file.ReadAt(buffer, offset)
		if n > 0 {
			if _, writeErr := tw.Write(buffer[:n]); writeErr != nil {
				loopErr = fmt.Errorf("failed to write to tar for %s: %w", fileName, writeErr)
				break
			}
			offset += int64(n)
			totalRead += int64(n)
			bytesSinceFlush += int64(n)

			// Adaptive flushing
			shouldFlush := bytesSinceFlush >= flushInterval || time.Since(lastFlushTime) >= 500*time.Millisecond
			if shouldFlush {
				if flusher, ok := c.Writer.(http.Flusher); ok {
					flusher.Flush()
					lastFlushTime = time.Now()
					bytesSinceFlush = 0
				}
			}
		}

		if readErr != nil {
			if readErr != io.EOF {
				loopErr = fmt.Errorf("failed to read file %s: %w", fileName, readErr)
			}
			break
		}

		// XRootD may return n=0 without error at EOF
		if n == 0 {
			break
		}
	}

	// Pad the tar entry to match the declared header size. This is required on all exit
	// paths (including errors) to keep the tar stream aligned for subsequent entries.
	if totalRead != fileSize {
		remaining := fileSize - totalRead
		padChunkSize := bufferSize
		if padChunkSize <= 0 {
			padChunkSize = 32 * 1024
		}
		padding := make([]byte, padChunkSize)
		for remaining > 0 {
			chunkSize := len(padding)
			if int64(chunkSize) > remaining {
				chunkSize = int(remaining)
			}
			if _, padErr := tw.Write(padding[:chunkSize]); padErr != nil {
				return totalRead, fmt.Errorf("file %s ended after %d of %d bytes and failed to pad tar entry: %w", fileName, totalRead, fileSize, padErr)
			}
			remaining -= int64(chunkSize)
		}
		if loopErr != nil {
			return totalRead, loopErr
		}
		return totalRead, fmt.Errorf("short read for file %s: read %d of %d bytes", fileName, totalRead, fileSize)
	}

	return totalRead, loopErr
}
