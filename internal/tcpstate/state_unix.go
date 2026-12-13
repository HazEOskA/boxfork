//go:build linux || darwin

package tcpstate

import (
	"encoding/binary"
	"syscall"
)

// closedState reports whether the TCP connection of the socket fd is in the
// state of a connection that the system reset.
func closedState(fd uintptr) bool {
	v, err := syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpInfo)
	if err != nil {
		return false
	}
	// The state is the first byte of the structure that the system gives,
	// and the first 4 bytes of it came as one int.
	var b [4]byte
	binary.NativeEndian.PutUint32(b[:], uint32(v))
	return b[0] == tcpClosed
}
