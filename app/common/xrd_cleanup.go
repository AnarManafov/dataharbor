package common

import (
	"context"
	"fmt"
	"io"
	"time"

	"go-hep.org/x/hep/xrootd"
	"go-hep.org/x/hep/xrootd/xrdfs"
)

// clientCloseTimeout bounds how long a caller waits for an XRootD client to
// close. Variable so tests can shorten it.
var clientCloseTimeout = 5 * time.Second

// CleanupContext returns a context for storage requests that must be sent even
// though the work they belong to is over: closing a file, removing a temp file,
// undoing a rename. It ignores the cancellation of ctx, which by then has often
// happened (the HTTP client is gone), and ends after timeout instead.
//
// Never pass a cancelled context to an XRootD request. The client library sends
// the request, returns at once without waiting for the reply and leaves the
// stream claimed with nobody receiving on it. The next Close of that client then
// blocks for ever.
func CleanupContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

// CloseFile closes an XRootD file on behalf of a request that may already be
// cancelled. It returns after timeout at the latest, even if the library ignores
// its context.
func CloseFile(ctx context.Context, file xrdfs.File, timeout time.Duration) error {
	closeCtx, cancel := CleanupContext(ctx, timeout)
	defer cancel()
	return waitClose(closeCtx, func() error { return file.Close(closeCtx) })
}

// waitClose runs closeFn and waits for it until ctx ends. The library's close
// functions can block for ever on a dead connection, so a closeFn that does not
// return in time is abandoned: it costs a goroutine and a connection, but not
// the caller.
func waitClose(ctx context.Context, closeFn func() error) error {
	done := make(chan error, 1)
	go func() { done <- closeFn() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("close abandoned (connection wedged): %w", ctx.Err())
	}
}

// closeClient closes an XRootD client on behalf of a request and logs a failure.
// It never blocks for longer than clientCloseTimeout.
func (xc *XRDClient) closeClient(client io.Closer) {
	ctx, cancel := context.WithTimeout(context.Background(), clientCloseTimeout)
	defer cancel()
	if err := waitClose(ctx, client.Close); err != nil {
		xc.logger.Warnw("Error closing client", "error", err)
	}
}

// dialClient is xrootd.NewClient with the guarantee that it returns when ctx
// ends. NewClient notices the end of ctx too, but then closes its half-open
// session without a bound and can block there for ever.
func (xc *XRDClient) dialClient(ctx context.Context, opts ...xrootd.Option) (*xrootd.Client, error) {
	type result struct {
		client *xrootd.Client
		err    error
	}
	done := make(chan result, 1)
	go func() {
		client, err := xrootd.NewClient(ctx, xc.address, xc.username, opts...)
		done <- result{client, err}
	}()
	select {
	case r := <-done:
		return r.client, r.err
	case <-ctx.Done():
		go func() {
			// The connection may still have been established in the meantime.
			if r := <-done; r.err == nil {
				xc.closeClient(r.client)
			}
		}()
		return nil, ctx.Err()
	}
}
