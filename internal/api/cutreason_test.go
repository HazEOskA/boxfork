package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"boxfork/internal/engine"
)

// The client of a terminal session gets a reason for a cut that names no
// address: the error of a connection names those of the machines on the way,
// and it stays in the log of the daemon. A reason that an engine words
// itself, such as the stall of a session on Kubernetes, reaches the client.
func TestTheReasonOfACutNamesNoAddress(t *testing.T) {
	broken := fmt.Errorf("the exec stream: %w", errors.New("read tcp 10.244.0.7:43512->10.96.0.1:443: read: connection reset by peer"))
	got := cutReason(broken)
	for _, address := range []string{"10.244.0.7", "10.96.0.1", "tcp"} {
		if strings.Contains(got, address) {
			t.Fatalf("the reason %q names %q", got, address)
		}
	}
	said := engine.Said{Text: "the client of the session left its output waiting for 45s, the longest that the bytes of a session on Kubernetes may wait"}
	if got := cutReason(fmt.Errorf("cut: %w", said)); got != said.Text {
		t.Fatalf("the reason of a cut that the engine words is %q, want %q", got, said.Text)
	}
}

// The connection of a client that the system ended because the client gave
// no answer in its time is written down as a timeout, and not as a client
// that went away: the client, and its person, may still be there. Before,
// the daemon wrote nothing of a write to the client that broke.
func TestTheLogSaysThatTheConnectionOfAClientTimedOut(t *testing.T) {
	var log bytes.Buffer
	s := &Server{Log: slog.New(slog.NewJSONHandler(&log, nil))}
	// The words of the line, and not the error beside them, which says
	// "connection timed out" for any such line.
	words := func() string {
		var line struct{ Msg, ID string }
		json.Unmarshal(log.Bytes(), &line)
		log.Reset()
		return line.Msg + " " + line.ID
	}
	timedOut := &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.ETIMEDOUT)}
	s.clientBroke("a port bridge", "sbx_x", timedOut)
	if got := words(); !strings.Contains(got, "timed out") || !strings.Contains(got, "sbx_x") {
		t.Fatalf("the log of a connection that timed out: %s", got)
	}
	s.clientBroke("a terminal session", "sbx_y", errors.New("read: connection reset by peer"))
	if got := words(); strings.Contains(got, "timed out") {
		t.Fatalf("the log of a reset says a timeout: %s", got)
	}
}
