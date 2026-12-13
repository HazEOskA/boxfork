package sandbox

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// A sandbox that this daemon gives no new container says so, with the
// reason, in what a client reads of it: Get and List. It is worked out when
// it is read, from how the daemon runs now, and never written down: the
// daemon started again as before reports nothing.
func TestASandboxSaysWhyThisDaemonCannotBringItBack(t *testing.T) {
	stuckOf := func(t *testing.T, e *env, id string) string {
		t.Helper()
		got, err := e.m.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, sb := range e.m.List() {
			if sb.ID == id && sb.Stuck != got.Stuck {
				t.Fatalf("List says %q, Get %q", sb.Stuck, got.Stuck)
			}
		}
		return got.Stuck
	}
	notStored := func(t *testing.T, e *env, id string) {
		t.Helper()
		// A change that the daemon writes down, after the reason was read.
		if _, err := e.m.SetTimeout(id, 2*time.Hour); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(e.cfg.StatePath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `"stuck"`) {
			t.Fatalf("the state file holds the reason: %s", b)
		}
	}

	t.Run("a trusted sandbox without the flag", func(t *testing.T) {
		e := gvisorHost(t, true)
		tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, Timeout: dur(time.Hour)})
		gv := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
		if tr.Stuck != "" || stuckOf(t, e, tr.ID) != "" {
			t.Fatalf("a trusted sandbox where they are permitted says %q", stuckOf(t, e, tr.ID))
		}
		e.restart(t, false, nil)
		if got := stuckOf(t, e, tr.ID); !strings.Contains(got, tr.ID) || !strings.Contains(got, "--allow-trusted") {
			t.Fatalf("the trusted sandbox says %q", got)
		}
		if got := stuckOf(t, e, gv.ID); got != "" {
			t.Fatalf("the sandbox under gVisor says %q", got)
		}
		notStored(t, e, tr.ID)
		e.restart(t, true, nil)
		if got := stuckOf(t, e, tr.ID); got != "" {
			t.Fatalf("with the flag again, the trusted sandbox says %q", got)
		}
	})
	t.Run("a sandbox of another mode", func(t *testing.T) {
		e := modeHost(t, IsolationGVisor)
		sb := suspendedOn(t, e, CreateRequest{})
		e.restartAs(t, IsolationContainer)
		if got := stuckOf(t, e, sb.ID); !strings.Contains(got, "--isolation gvisor") {
			t.Fatalf("the sandbox of the other mode says %q", got)
		}
		// What it says is what a wake answers.
		_, err := e.m.Resume(context.Background(), sb.ID)
		if err == nil || !strings.Contains(err.Error(), stuckOf(t, e, sb.ID)) {
			t.Fatalf("a wake answers %v", err)
		}
		notStored(t, e, sb.ID)
		e.restartAs(t, IsolationGVisor)
		if got := stuckOf(t, e, sb.ID); got != "" {
			t.Fatalf("back in its mode, the sandbox says %q", got)
		}
	})
}
