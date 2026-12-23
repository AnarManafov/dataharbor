//go:build linux

package main

import (
	"net"

	"golang.org/x/sys/unix"
)

// tcpClose is TCP_CLOSE of the kernel's enum in net/tcp_states.h.
const tcpClose = 7

// sendQueueBytes returns the number of bytes written to conn that the peer has
// not acknowledged yet (SIOCOUTQ). ok is false if there is nothing to wait for:
// the socket cannot be queried, or the connection is dead (reset by the peer, or
// timed out) and its queue will never be delivered.
//
// The state has to be asked for separately. The kernel computes SIOCOUTQ from
// sequence numbers that a reset leaves untouched, so on a dead connection the
// ioctl succeeds and reports the same non-zero value for ever.
func sendQueueBytes(conn *net.TCPConn) (queued int, ok bool) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, false
	}
	var ioctlErr error
	dead := false
	if err := raw.Control(func(fd uintptr) {
		queued, ioctlErr = unix.IoctlGetInt(int(fd), unix.SIOCOUTQ)
		if ioctlErr != nil || queued == 0 {
			return
		}
		// If the state is not available, fall back to waiting for the queue.
		info, infoErr := unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
		dead = infoErr == nil && info.State == tcpClose
	}); err != nil || ioctlErr != nil || dead {
		return 0, false
	}
	return queued, true
}
