//go:build linux || darwin

package tcpstate

import "testing"

// A reset of the other side puts the connection in the state of a reset,
// and no call on the connection is needed to see it.
func TestAResetIsSeenInTheStateOfTheConnection(t *testing.T) {
	client, server := pair(t)
	if Reset(client) {
		t.Fatal("an open connection is in the state of a reset")
	}
	server.SetLinger(0)
	server.Close()
	if !within(client, true) {
		t.Fatal("a connection that the other side reset is not in the state of a reset")
	}
}
