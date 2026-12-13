package tcpstate

import (
	"syscall"
	"time"
)

// UserTimeout is how long bytes that a connection of a session sent may go
// without an answer of the other side before the system ends the
// connection. Without it the system sends them again for about 15 minutes
// first, and a session on a path that drops every packet holds its place
// for that time before its client learns of the cut.
const UserTimeout = 60 * time.Second

// SetUserTimeout puts UserTimeout on the TCP connection under c, beside
// its keep-alive, where the system has the setting (TCP_USER_TIMEOUT of
// Linux). The keep-alive finds a peer that is gone while nothing is sent;
// this finds one while bytes wait for its answer. Elsewhere it does nothing.
func SetUserTimeout(c syscall.Conn) {
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	raw.Control(func(fd uintptr) { setUserTimeout(fd, UserTimeout) })
}
