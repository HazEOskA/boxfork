package api

import (
	"net"
	"syscall"

	"boxfork/internal/tcpstate"
)

// ResetSeen reports whether the system reset the TCP connection under conn.
//
// The system gives the reset of a connection to the first call on it after
// the reset, a read or a write, and the reads after that get the end of
// the stream. So a client that sends while its bridge is cut can take the
// reset in a write, and then read an ordinary end of a stream that was cut
// short. The state of the connection still says it (tcpstate.Reset).
//
// The answer holds only while this side did not end its own write half: a
// connection whose two halves ended in the ordinary way is closed as well.
// A caller that ended its input sends nothing more, so no write of its own
// can take a reset, and its read gets the reset itself.
//
// It is false where the system does not give the state of a connection.
func ResetSeen(conn net.Conn) bool {
	sc, ok := Under(conn).(syscall.Conn)
	return ok && tcpstate.Reset(sc)
}

// userTimeout puts the user timeout of TCP (tcpstate.UserTimeout) on the
// connection under conn, the connection of a session: a client, a tunnel of
// a control service or the path to them that is gone while bytes wait for
// it then ends the session in a minute, and not after the 15 minutes of the
// system.
func userTimeout(conn net.Conn) {
	if sc, ok := Under(conn).(syscall.Conn); ok {
		tcpstate.SetUserTimeout(sc)
	}
}
