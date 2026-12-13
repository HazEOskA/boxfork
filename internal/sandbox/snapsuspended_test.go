package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"boxfork/internal/engine"
)

// suspendedOn makes a sandbox on a daemon, lets it be suspended, and then
// starts the daemon again with change: the sandbox's files are saved, and
// it has no container.
func suspendedOn(t *testing.T, e *env, req CreateRequest) Sandbox {
	t.Helper()
	req.SuspendAfter, req.Timeout = dur(time.Minute), dur(time.Hour)
	sb := mustCreate(t, e.m, req)
	e.clock.Advance(time.Minute)
	if got := e.m.Reclaim(context.Background()); len(got) != 1 || got[0] != sb.ID {
		t.Fatalf("suspended %v", got)
	}
	return sb
}

// A snapshot of a suspended sandbox is made from the files the suspension
// saved: it wakes nothing, makes no container and saves nothing again. So
// it works also where the sandbox cannot wake: a trusted one where the
// daemon does not permit trusted sandboxes now, and one of another mode.
// The snapshot keeps the sandbox's level; what may start from it is what
// startsFrom says.
func TestASnapshotOfASuspendedSandboxIsMadeFromItsSavedFiles(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		what  string
		host  func(t *testing.T) *env
		req   CreateRequest
		after func(t *testing.T, e *env)
		// start is a level that may start a sandbox from the snapshot on
		// the daemon as it is after the change.
		start string
	}{
		{what: "a suspended sandbox", host: func(t *testing.T) *env { return gvisorHost(t, false) }, start: ""},
		{what: "a sandbox of another mode", host: func(t *testing.T) *env { return modeHost(t, IsolationGVisor) },
			after: func(t *testing.T, e *env) { e.restartAs(t, IsolationContainer) }, start: ""},
		{what: "a trusted sandbox without the flag", host: func(t *testing.T) *env { return gvisorHost(t, true) },
			req: CreateRequest{Isolation: IsolationTrusted}, after: func(t *testing.T, e *env) { e.restart(t, false, nil) }, start: IsolationGVisor},
	} {
		t.Run(c.what, func(t *testing.T) {
			e := c.host(t)
			sb := suspendedOn(t, e, c.req)
			if c.after != nil {
				c.after(t, e)
			}
			e.m.mu.Lock()
			disk := e.m.boxes[sb.ID].Disk
			e.m.mu.Unlock()
			made := 0
			e.eng.OnCreate = func(engine.CreateSpec) { made++ }
			commits := e.eng.Commits()

			snap, err := e.m.Snapshot(ctx, sb.ID, map[string]string{"k": "v"})
			if err != nil {
				t.Fatalf("the snapshot: %v", err)
			}
			if made != 0 || e.eng.Commits() != commits {
				t.Fatalf("the snapshot made %d containers and saved files %d times", made, e.eng.Commits()-commits)
			}
			if got := state(t, e.m, sb.ID); got.State != StateSuspended {
				t.Fatalf("the sandbox after the snapshot: %+v", got)
			}
			if snap.Isolation != sb.Isolation || snap.SandboxID != sb.ID || snap.Metadata["k"] != "v" || snap.Image != sb.Image {
				t.Fatalf("the snapshot: %+v", snap)
			}
			saved, _ := e.eng.LocalImage(ctx, snapshotRef(disk))
			got, err := e.eng.LocalImage(ctx, snapshotRef(snap.ID))
			if err != nil || got.ID != saved.ID {
				t.Fatalf("the snapshot's files %+v (%v), the suspension's %+v", got, err, saved)
			}
			// Its files start a sandbox on this daemon, of the level that
			// may start from them, also when the sandbox is gone.
			if err := e.m.Kill(ctx, sb.ID); err != nil {
				t.Fatal(err)
			}
			from := mustCreate(t, e.m, CreateRequest{Snapshot: snap.ID, Isolation: c.start})
			if spec := specOf(t, e, from.ID); spec.Image != snapshotRef(snap.ID) {
				t.Fatalf("the sandbox from the snapshot runs %q", spec.Image)
			}
			levelsHold(t, e)
		})
	}
}

// An engine that cannot give the saved files a second name (the one of
// Kubernetes) gets the sandbox woken and saved, as before; one whose call
// fails for another reason gets the error, and nothing is woken.
func TestASnapshotOfASuspendedSandboxWithoutSecondNames(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, false)
	sb := suspendedOn(t, e, CreateRequest{})
	e.eng.SetFail("Tag", fmt.Errorf("%w: no second name here", engine.ErrUnsupported))
	if _, err := e.m.Snapshot(ctx, sb.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := state(t, e.m, sb.ID); got.State != StateRunning {
		t.Fatalf("the sandbox after the snapshot: %+v", got)
	}
	if err := e.m.Kill(ctx, sb.ID); err != nil {
		t.Fatal(err)
	}

	other := suspendedOn(t, e, CreateRequest{})
	e.eng.SetFail("Tag", errors.New("the engine is down"))
	made := 0
	e.eng.OnCreate = func(engine.CreateSpec) { made++ }
	if _, err := e.m.Snapshot(ctx, other.ID, nil); err == nil || !strings.Contains(err.Error(), "the engine is down") {
		t.Fatalf("the snapshot: %v", err)
	}
	if got := state(t, e.m, other.ID); got.State != StateSuspended || made != 0 {
		t.Fatalf("after the failed snapshot: %+v, %d containers made", got, made)
	}
}
