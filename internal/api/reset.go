package api

import (
	"net"
	"syscall"
)

// ResetSeen reports whether the system reset the TCP connection under conn.
//
// The system gives the reset of a connection to the first call on it after
// the reset, a read or a write, and the reads after that get the end of
// the stream. So a client that sends while its bridge is cut can take the
// reset in a write, and then read an ordinary end of a stream that was cut
// short. The state of the connection still says it: a connection that the
// other side reset is closed, and one that the other side ended in the
// ordinary way waits for this side to close it.
//
// The answer holds only while this side did not end its own write half: a
// connection whose two halves ended in the ordinary way is closed as well.
// A caller that ended its input sends nothing more, so no write of its own
// can take a reset, and its read gets the reset itself.
//
// It is false where the system does not give the state of a connection.
func ResetSeen(conn net.Conn) bool {
	sc, ok := Under(conn).(syscall.Conn)
	if !ok {
		return false
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return false
	}
	seen := false
	raw.Control(func(fd uintptr) { seen = closedState(fd) })
	return seen
}
