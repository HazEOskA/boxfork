package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"boxfork/internal/guest"
)

// modeHost is a daemon in one of the two modes of a machine with a
// container engine: sandboxes under gVisor, or plain containers.
func modeHost(t *testing.T, mode string) *env {
	t.Helper()
	return setup(t, 0, func(c *Config) { setMode(c, mode) })
}

func setMode(c *Config, mode string) {
	c.Isolation, c.Runtime = mode, ""
	if mode == IsolationGVisor {
		c.Runtime = RuntimeGVisor
	}
}

// restartAs is the daemon started again in another mode, on the same
// engine and state file.
func (e *env) restartAs(t *testing.T, mode string) {
	t.Helper()
	cfg := e.cfg
	setMode(&cfg, mode)
	m, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.m, e.cfg = m, cfg
}

// levelsHold fails a test where a sandbox's container runs under another
// runtime than the isolation the sandbox reports stands for.
func levelsHold(t *testing.T, e *env) {
	t.Helper()
	want := map[string]string{IsolationGVisor: RuntimeGVisor, IsolationContainer: "", IsolationTrusted: e.m.cfg.TrustedRuntime}
	for _, sb := range e.m.List() {
		if sb.State == StateSuspended {
			continue
		}
		if got := specOf(t, e, sb.ID).Runtime; got != want[sb.Isolation] {
			t.Fatalf("sandbox %s reports %s and its container runs under %q", sb.ID, sb.Isolation, got)
		}
	}
}

// A sandbox keeps its isolation, and every container it gets has it: a
// daemon restarted in another mode resets or wakes it in no container of
// another isolation, neither one it makes nor one that waits in a pool.
// The sandbox stays as it was, and the error says what to do.
func TestASandboxGetsNoContainerOfAnotherIsolationAfterTheDaemonChangesItsMode(t *testing.T) {
	for _, c := range []struct{ from, to string }{
		{IsolationGVisor, IsolationContainer},
		{IsolationContainer, IsolationGVisor},
	} {
		t.Run(c.from+" to "+c.to, func(t *testing.T) {
			ctx := context.Background()
			e := modeHost(t, c.from)
			run := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
			idle := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour), SuspendAfter: dur(time.Minute)})
			snap, err := e.m.Snapshot(ctx, run.ID, nil)
			if err != nil {
				t.Fatal(err)
			}
			e.clock.Advance(time.Minute)
			if got := e.m.Reclaim(ctx); len(got) != 1 || got[0] != idle.ID {
				t.Fatalf("suspended %v", got)
			}
			// One more that would be suspended later.
			later := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour), SuspendAfter: dur(time.Minute)})

			e.restartAs(t, c.to)
			was := cidOf(e, run.ID)
			stuck := func(what string, err error) {
				t.Helper()
				var st *StuckError
				if !errors.As(err, &st) || !strings.Contains(st.Msg, "--isolation "+c.from) {
					t.Fatalf("%s: err = %v (%T), want a refusal that names --isolation %s", what, err, err, c.from)
				}
			}
			_, err = e.m.Reset(ctx, run.ID, ResetRequest{Snapshot: snap.ID})
			stuck("a reset", err)
			// A pool of the snapshot fills under the new mode, and its
			// container is not one for this sandbox either.
			pool := mustPool(t, e, PoolRequest{Snapshot: snap.ID, Size: 1})
			if pool.Isolation != c.to || pool.Ready != 1 {
				t.Fatalf("the pool: %+v", pool)
			}
			_, err = e.m.Reset(ctx, run.ID, ResetRequest{Snapshot: snap.ID})
			stuck("a reset with a pool", err)
			if got, _ := e.m.GetPool(pool.ID); got.Ready != 1 {
				t.Fatalf("the reset took the pool's container: %+v", got)
			}
			if cidOf(e, run.ID) != was {
				t.Fatal("the refused reset changed the sandbox's container")
			}
			_, err = e.m.Run(ctx, idle.ID, guest.RunSpec{Cmd: "true"}, nil, 10)
			stuck("a wake", err)
			if got := state(t, e.m, idle.ID); got.State != StateSuspended || got.Isolation != c.from {
				t.Fatalf("after the refused wake: %+v", got)
			}
			e.clock.Advance(2 * time.Minute)
			if got := e.m.Reclaim(ctx); len(got) != 0 {
				t.Fatalf("suspended %v, which could not come back", got)
			}
			for _, id := range []string{run.ID, later.ID} {
				if got := state(t, e.m, id); got.Isolation != c.from || got.State != StateRunning {
					t.Fatalf("sandbox %s after the restart: %+v", id, got)
				}
			}
			levelsHold(t, e)

			// In its own mode again, each comes back as what it is.
			e.restartAs(t, c.from)
			if _, err := e.m.Reset(ctx, run.ID, ResetRequest{Snapshot: snap.ID}); err != nil {
				t.Fatal(err)
			}
			say(t, e.m, idle.ID, "true")
			levelsHold(t, e)
		})
	}
}
