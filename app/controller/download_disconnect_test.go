package controller

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go-hep.org/x/hep/xrootd"
	"go-hep.org/x/hep/xrootd/xrdfs"

	"github.com/AnarManafov/dataharbor/app/common"
	"github.com/AnarManafov/dataharbor/app/config"
)

// countingListener counts the accepted connections that are still open.
type countingListener struct {
	net.Listener
	open atomic.Int64
}

func (l *countingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.open.Add(1)
	return &countingConn{Conn: c, owner: l}, nil
}

type countingConn struct {
	net.Conn
	owner *countingListener
	once  sync.Once
}

func (c *countingConn) Close() error {
	c.once.Do(func() { c.owner.open.Add(-1) })
	return c.Conn.Close()
}

// downloadBench is the real download handlers behind a real HTTP server, reading
// through the real XRootD client from an in-process XRootD server.
type downloadBench struct {
	addr     string            // HTTP server
	xrd      *countingListener // XRootD server
	returned chan struct{}     // one value per handler that returned
}

const benchFile = "big.bin"

// newDownloadBench serves a file too large for any socket buffer and sets the
// per-user download limit.
func newDownloadBench(t *testing.T, perUser int) *downloadBench {
	t.Helper()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, benchFile))
	require.NoError(t, err)
	require.NoError(t, f.Truncate(256<<20)) // sparse
	require.NoError(t, f.Close())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	b := &downloadBench{xrd: &countingListener{Listener: ln}, returned: make(chan struct{}, 16)}
	xrdServer := xrootd.NewServer(xrootd.NewFSHandler(dir), nil)
	go func() { _ = xrdServer.Serve(b.xrd) }()
	t.Cleanup(func() { _ = xrdServer.Shutdown(context.Background()) })

	prevConfig, prevFileSystem := config.GetConfig(), downloadFileSystem
	cfg := *prevConfig
	cfg.XRD.Host = "127.0.0.1"
	cfg.XRD.Port = uint(ln.Addr().(*net.TCPAddr).Port)
	cfg.XRD.Download = config.DownloadConfig{
		BufferSize: 1 << 20, FlushInterval: 4 << 20, MaxBatchFiles: 10, MaxBatchSizeMB: 1024,
		MaxConcurrentPerUser: perUser,
	}
	config.SetConfig(&cfg)
	downloadFileSystem = common.NewXRDClient().GetFileSystem
	downloadSlotsOnce, downloadSlots = sync.Once{}, nil

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		defer func() { b.returned <- struct{}{} }()
		c.Next()
	})
	r.GET("/download", DownloadFile)
	r.POST("/download/batch", DownloadMultipleFiles)
	srv := httptest.NewServer(r)
	b.addr = srv.Listener.Addr().String()
	t.Cleanup(func() {
		// Not srv.Close: it would wait for ever for a handler that hangs.
		srv.CloseClientConnections()
		_ = srv.Listener.Close()
		downloadFileSystem = prevFileSystem
		downloadSlotsOnce, downloadSlots = sync.Once{}, nil
		config.SetConfig(prevConfig)
	})
	return b
}

// start sends a download request and returns once the body has begun to arrive.
// The rest is not read, so the handler is in the middle of the file.
func (b *downloadBench) start(t *testing.T, request string) (*net.TCPConn, int) {
	t.Helper()
	conn, err := net.Dial("tcp", b.addr)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
	_, err = conn.Write([]byte(request))
	require.NoError(t, err)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	if resp.StatusCode == http.StatusOK {
		_, err = resp.Body.Read(make([]byte, 4096))
		require.NoError(t, err)
	}
	return conn.(*net.TCPConn), resp.StatusCode
}

// abort drops the connection the way a cancelled browser download does.
func abort(t *testing.T, conn *net.TCPConn) {
	t.Helper()
	require.NoError(t, conn.SetLinger(0))
	require.NoError(t, conn.Close())
}

func (b *downloadBench) waitReturned(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-b.returned:
	case <-time.After(within):
		t.Fatal("the download handler did not return after the client went away")
	}
}

func slotsFree() bool { return getDownloadSlots().InUse("anonymous") == 0 }

var downloadRequests = map[string]string{
	"single file": "GET /download?path=" + url.QueryEscape("/"+benchFile) + " HTTP/1.1\r\nHost: test\r\n\r\n",
	"batch": func() string {
		body := `{"basePath":"/","files":["` + benchFile + `"]}`
		return fmt.Sprintf("POST /download/batch HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	}(),
}

// Regression test for GH-134: a download whose client went away never released
// its slot, so the user got 429 for every download until the backend restarted.
func TestDownload_ClientDisconnectReleasesSlot(t *testing.T) {
	for name, request := range downloadRequests {
		t.Run(name, func(t *testing.T) {
			b := newDownloadBench(t, 1)

			for i := range 3 {
				conn, status := b.start(t, request)
				require.Equal(t, http.StatusOK, status, "download %d must get the slot of the aborted one before it", i+1)
				require.False(t, slotsFree(), "a running download must hold a slot")

				abort(t, conn)
				b.waitReturned(t, 10*time.Second)
				assert.True(t, slotsFree(), "the slot must be free once the handler has returned")
			}

			// The storage connections must be gone too, not merely abandoned.
			assert.Eventually(t, func() bool { return b.xrd.open.Load() == 0 }, 10*time.Second, 10*time.Millisecond,
				"every XRootD connection must be closed")
		})
	}
}

// The limit itself must still hold while a download is running.
func TestDownload_LimitHoldsWhileStreaming(t *testing.T) {
	b := newDownloadBench(t, 1)
	conn, status := b.start(t, downloadRequests["single file"])
	require.Equal(t, http.StatusOK, status)
	_, status = b.start(t, downloadRequests["batch"])
	assert.Equal(t, http.StatusTooManyRequests, status)
	b.waitReturned(t, 10*time.Second) // the rejected one
	abort(t, conn)
	b.waitReturned(t, 10*time.Second)
}

// Closing the storage connection can take until its timeout when the connection
// is stuck. The slot must not wait for it: the user can start the next download
// while the cleanup of the aborted one is still blocked.
func TestDownload_BlockedCleanupDoesNotHoldSlot(t *testing.T) {
	for name, request := range downloadRequests {
		t.Run(name, func(t *testing.T) {
			b := newDownloadBench(t, 1)
			entered := make(chan struct{}, 2)
			release := make(chan struct{})
			releaseAll := sync.OnceFunc(func() { close(release) })
			t.Cleanup(releaseAll)
			open := downloadFileSystem // restored by the bench
			downloadFileSystem = func(ctx context.Context, token string) (xrdfs.FileSystem, func(), error) {
				fs, cleanup, err := open(ctx, token)
				if err != nil {
					return nil, nil, err
				}
				return fs, func() {
					entered <- struct{}{}
					<-release
					cleanup()
				}, nil
			}

			conn, status := b.start(t, request)
			require.Equal(t, http.StatusOK, status)
			abort(t, conn)
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatal("the cleanup of the aborted download never started")
			}
			assert.True(t, slotsFree(), "the slot must be released before the cleanup")

			next, status := b.start(t, request)
			assert.Equal(t, http.StatusOK, status, "the next download must be admitted during the cleanup")
			assert.Empty(t, b.returned, "the first handler must still be in its cleanup")

			abort(t, next)
			releaseAll()
			b.waitReturned(t, 10*time.Second)
			b.waitReturned(t, 10*time.Second)
		})
	}
}
