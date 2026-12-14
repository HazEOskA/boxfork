package tcpstate

import (
	"net"
	"testing"
	"time"
)

// pair gives the two ends of a TCP connection on the loopback.
func pair(t *testing.T) (client, server *net.TCPConn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); s.Close() })
	return c.(*net.TCPConn), s.(*net.TCPConn)
}

// within waits up to 5 seconds for the state of conn to be want.
func within(conn *net.TCPConn, want bool) bool {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if Reset(conn) == want {
			return true
		}
	}
	return false
}

// An ordinary end of the other side is not a reset: the connection waits
// for this side to close it.
func TestAnOrdinaryEndIsNotAReset(t *testing.T) {
	client, server := pair(t)
	server.Close()
	buf := make([]byte, 1)
	client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, err := client.Read(buf); n != 0 || err == nil {
		t.Fatalf("the read after the end of the other side gave %d bytes and %v, want the end of the stream", n, err)
	}
	if Reset(client) {
		t.Fatal("a connection that the other side ended in the ordinary way is in the state of a reset")
	}
}
