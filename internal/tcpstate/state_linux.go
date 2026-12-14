package tcpstate

import "syscall"

// tcpInfo is TCP_INFO, whose first byte is the state of the connection,
// and tcpClosed is TCP_CLOSE, the state of a connection that the system
// reset.
const (
	tcpInfo   = syscall.TCP_INFO
	tcpClosed = 7
)
