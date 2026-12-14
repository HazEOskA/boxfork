package client_test

import (
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"boxfork/internal/client"
)

// timedOutConn is a connection that the system ended because the other end
// gave no answer in its time: each read fails with ETIMEDOUT, as a read of
// a TCP connection does after TCP sent its bytes again until it gave up.
type timedOutConn struct{}

func (timedOutConn) Read([]byte) (int, error) {
	return 0, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}
}
func (timedOutConn) Write(p []byte) (int, error) { return len(p), nil }
func (timedOutConn) Close() error                { return nil }

var _ io.ReadWriteCloser = timedOutConn{}

// A session and a bridge whose connection timed out say that it timed out,
// and do not blame the sandbox: the sandbox, and the program in it, may
// still run. The CLI prints these errors. Before, the session said that
// the sandbox may have been killed, reset or past its timeout.
func TestAConnectionThatTimedOutIsSaidAsATimeout(t *testing.T) {
	_, _, err := client.ShellOn(timedOutConn{}).Next()
	if !errors.Is(err, client.ErrShellCutShort) {
		t.Fatalf("a session whose connection timed out: %v, want ErrShellCutShort", err)
	}
	for _, e := range []error{err, func() error { _, err := client.BridgeOn(timedOutConn{}).Read(make([]byte, 8)); return err }()} {
		if !strings.Contains(e.Error(), "timed out") {
			t.Fatalf("the error does not say that the connection timed out: %v", e)
		}
		if strings.Contains(e.Error(), "killed") || strings.Contains(e.Error(), "was reset") {
			t.Fatalf("the error blames the sandbox for a timeout of the connection: %v", e)
		}
	}
	if _, err := client.BridgeOn(timedOutConn{}).Read(make([]byte, 8)); !errors.Is(err, client.ErrBridgeCut) || !errors.Is(err, syscall.ETIMEDOUT) {
		t.Fatalf("a bridge whose connection timed out: %v, want ErrBridgeCut over ETIMEDOUT", err)
	}
}
