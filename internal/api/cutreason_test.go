package api

import (
	"errors"
	"fmt"
	"strings"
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
