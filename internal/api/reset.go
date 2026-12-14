package api

import (
	"errors"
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

// TimedOut reports whether the system ended a connection because the other
// end gave no answer in its time (ETIMEDOUT): bytes that TCP sent again
// until it gave up, about 15 minutes, or the probes of keep-alive. The
// other end can still be there, and so can the sandbox: a log and a reason
// that say this say a timeout, and not that a peer left or that a sandbox
// was killed.
func TimedOut(err error) bool { return errors.Is(err, syscall.ETIMEDOUT) }

// clientBroke writes down the connection of the client of a session that
// broke: what is "a port bridge" or "a terminal session".
func (s *Server) clientBroke(what, id string, err error) {
	if TimedOut(err) {
		s.Log.Info("the connection of the client of "+what+" timed out: the system got no answer from the client in its time", "id", id, "error", err)
		return
	}
	s.Log.Info("the connection of the client of "+what+" ended", "id", id, "error", err)
}
