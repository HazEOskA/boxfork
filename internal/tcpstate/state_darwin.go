package tcpstate

// tcpInfo is TCP_CONNECTION_INFO of macOS, whose first byte is the state of
// the connection, and tcpClosed is TCPS_CLOSED, the state of a connection
// that the system reset.
const (
	tcpInfo   = 0x106
	tcpClosed = 0
)
