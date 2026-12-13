// Package tcpstate reads whether the system reset a TCP connection, and
// sets how long the system waits for the answer of a peer that is gone.
//
// The system gives the reset of a connection to the first call on it after
// the reset, a read or a write, and the reads after that get the end of the
// stream. So a program that writes and reads in two goroutines can take the
// reset in the write, and then read an ordinary end of a stream that was
// cut short. The state of the connection still says it: a connection that
// the other side reset is closed, and one that the other side ended in the
// ordinary way waits for this side to close it.
//
// The answer holds only while this side did not end its own write half: a
// connection whose two halves ended in the ordinary way is closed as well.
package tcpstate

import "syscall"

// Reset reports whether the TCP connection under c is in the state of a
// connection that the system reset. It is false where the system does not
// give the state of a connection.
func Reset(c syscall.Conn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	seen := false
	raw.Control(func(fd uintptr) { seen = closedState(fd) })
	return seen
}
