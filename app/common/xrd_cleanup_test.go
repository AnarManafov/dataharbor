package common

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go-hep.org/x/hep/xrootd"
	"go-hep.org/x/hep/xrootd/xrdfs"
	"go-hep.org/x/hep/xrootd/xrdproto"
	"go-hep.org/x/hep/xrootd/xrdproto/stat"
)

// closerFunc adapts a function to io.Closer.
type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// ctxFile is a file whose Close reports what it was called with.
type ctxFile struct {
	xrdfs.File
	close func(context.Context) error
}

func (f ctxFile) Close(ctx context.Context) error { return f.close(ctx) }

func shortClientClose(t *testing.T) {
	t.Helper()
	prev := clientCloseTimeout
	clientCloseTimeout = 100 * time.Millisecond
	t.Cleanup(func() { clientCloseTimeout = prev })
}

func cancelledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestCleanupContext_OutlivesCancellationButIsBounded(t *testing.T) {
	ctx, cancel := CleanupContext(cancelledContext(), 50*time.Millisecond)
	defer cancel()
	require.NoError(t, ctx.Err())
	select {
	case <-ctx.Done():
		assert.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
	case <-time.After(5 * time.Second):
		t.Fatal("the cleanup context never ended")
	}
}

func TestCloseFile_UsesLiveContext(t *testing.T) {
	want := errors.New("server said no")
	err := CloseFile(cancelledContext(), ctxFile{close: func(ctx context.Context) error {
		assert.NoError(t, ctx.Err(), "the file must not be closed with a cancelled context")
		return want
	}}, 5*time.Second)
	assert.ErrorIs(t, err, want)
}

func TestCloseFile_AbandonsCloseThatIgnoresItsContext(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	start := time.Now()
	err := CloseFile(context.Background(), ctxFile{close: func(context.Context) error {
		<-release
		return nil
	}}, 50*time.Millisecond)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestCloseClient_AbandonsWedgedClose(t *testing.T) {
	shortClientClose(t)
	xc := &XRDClient{logger: GetLogger()}
	release := make(chan struct{})
	defer close(release)

	returned := make(chan struct{})
	go func() {
		defer close(returned)
		xc.closeClient(closerFunc(func() error { <-release; return nil }))
	}()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("closeClient waits for a close that never returns")
	}
}

// silentStatHandler never answers a stat request.
type silentStatHandler struct {
	xrootd.Handler
	release chan struct{}
}

func (h silentStatHandler) Stat(sessionID [16]byte, req *stat.Request) (xrdproto.Marshaler, xrdproto.ResponseStatus) {
	<-h.release
	return h.Handler.Stat(sessionID, req)
}

// requireEnds fails if op does not return an error soon after its context ended.
func requireEnds(t *testing.T, op func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- op(ctx) }()
	select {
	case err := <-result:
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(5 * time.Second):
		t.Fatal("the operation did not return after its context ended")
	}
}

// The real library against a server that stops answering: the request ends at
// its deadline, and closing the client afterwards must not hold up the caller.
// (Up to fork version 5e20150073f5 that Close blocked for ever.)
func TestOperations_ReturnWhenServerStopsAnswering(t *testing.T) {
	shortClientClose(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	release := make(chan struct{})
	srv := xrootd.NewServer(silentStatHandler{Handler: xrootd.NewFSHandler(t.TempDir()), release: release}, nil)
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		close(release)
		_ = srv.Shutdown(context.Background())
	})
	xc := &XRDClient{address: ln.Addr().String(), username: "test", logger: GetLogger()}

	t.Run("StatPath", func(t *testing.T) {
		requireEnds(t, func(ctx context.Context) error {
			_, _, err := xc.StatPath(ctx, "", "/x")
			return err
		})
	})
	t.Run("VirtualStat", func(t *testing.T) {
		requireEnds(t, func(ctx context.Context) error {
			_, err := xc.VirtualStat(ctx, "/x", "")
			return err
		})
	})
	t.Run("GetFileSystem", func(t *testing.T) {
		requireEnds(t, func(ctx context.Context) error {
			fs, cleanup, err := xc.GetFileSystem(ctx, "")
			if err != nil {
				return err
			}
			defer cleanup()
			_, err = fs.Stat(ctx, "/x")
			return err
		})
	})
}

// A server that accepts the connection but never speaks: the caller must get
// its error at the deadline, whatever NewClient does to clean up after itself.
func TestCreateClient_ReturnsWhenServerNeverSpeaks(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // the kernel completes the handshake
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	xc := &XRDClient{address: ln.Addr().String(), username: "test", logger: GetLogger()}
	requireEnds(t, func(ctx context.Context) error {
		_, err := xc.ListDirectory(ctx, "/", "")
		return err
	})
}
