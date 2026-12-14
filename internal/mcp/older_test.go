package mcp_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"boxfork/internal/apitest"
	"boxfork/internal/mcp"
)

// lockedBuffer is a log that a server goroutine writes and a test reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// The daemon of release 0.4.1 refuses the metadata in which a session puts
// its name. A session of this build still works there: it keeps to its own
// sandboxes and to its limit of GPUs from what it remembers. It says one
// time that a later session cannot find its sandboxes, and so it does not
// leave them behind for one.
func TestASessionOnADaemonOf041(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	old := apitest.Like041(d.Server.Handler())
	var log lockedBuffer
	a := joinVia(t, old, d, dir, func(s *mcp.Session) {
		s.Name, s.MaxGPUs = "agent-1", 1
		s.Log = slog.New(slog.NewTextHandler(&log, nil))
	})
	b := joinVia(t, old, d, dir, nil)

	a.ok("sandbox_exec", obj{"command": "true"})
	theirs := made(t, a.ok("sandbox_create", obj{"gpu": 1}))
	snap := made(t, a.ok("sandbox_snapshot", obj{"sandbox_id": theirs}))
	a.ok("sandbox_fork", obj{"sandbox_id": theirs, "gpu": 0})
	a.ok("sandbox_create", obj{"snapshot": snap})
	if text, isErr := a.tool("sandbox_create", obj{"gpu": 1}); !isErr || !strings.Contains(text, "at most 1 GPU at once") {
		t.Fatalf("a second GPU on a daemon of 0.4.1: (%v) %q", isErr, text)
	}
	if list := a.ok("sandbox_list", obj{}); strings.Count(list, "\n")+1 != 4 || !strings.Contains(list, theirs) {
		t.Fatalf("a lists:\n%s", list)
	}
	for _, sb := range d.Manager.List() {
		if len(sb.Metadata) != 0 {
			t.Fatalf("a sandbox has metadata on a daemon that takes none: %v", sb.Metadata)
		}
	}

	// A second session sees and uses none of it.
	if text := b.ok("sandbox_list", obj{}); text != "This session has no sandboxes." {
		t.Fatalf("b lists %q", text)
	}
	if text, isErr := b.tool("sandbox_kill", obj{"sandbox_id": theirs}); !isErr || !strings.Contains(text, "No sandbox has that id") {
		t.Fatalf("b's kill: (%v) %q", isErr, text)
	}
	if text, isErr := b.tool("sandbox_create", obj{"snapshot": snap}); !isErr || !strings.Contains(text, "No snapshot has that id") {
		t.Fatalf("b's create from a's snapshot: (%v) %q", isErr, text)
	}
	a.ok("sandbox_kill", obj{"sandbox_id": theirs})
	a.ok("sandbox_create", obj{"gpu": 1})

	logged := log.String()
	if n := strings.Count(logged, "level=WARN"); n != 1 || !strings.Contains(logged, "0.5.0 or later") || !strings.Contains(logged, "agent-1") {
		t.Fatalf("%d warnings:\n%s", n, logged)
	}
	// Nobody can take the sandboxes back later, so they go with the session.
	a.in.Close()
	<-a.done
	if errs := a.sess.Close(context.Background()); len(errs) != 0 {
		t.Fatal(errs)
	}
	if n := len(d.Manager.List()); n != 0 {
		t.Fatalf("%d sandboxes left after a session with a name ended on a daemon of 0.4.1", n)
	}
}

// Against a daemon of this build the session marks what it makes, says
// nothing, and a session with a name leaves its sandboxes at its end.
func TestADaemonOfThisBuildGetsTheMark(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.New(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	var log lockedBuffer
	a := join(t, d, dir, func(s *mcp.Session) {
		s.Name = "agent-1"
		s.Log = slog.New(slog.NewTextHandler(&log, nil))
	})
	a.ok("sandbox_exec", obj{"command": "true"})
	own := a.sess.Sandboxes()[0]
	made(t, a.ok("sandbox_create", obj{}))
	if sb, _ := d.Manager.Get(own); sb.Metadata[mcp.MarkKey] != "agent-1" || sb.Metadata[mcp.OwnKey] != "true" {
		t.Fatalf("the session's own sandbox has %v", sb.Metadata)
	}
	for _, sb := range d.Manager.List() {
		if sb.Metadata[mcp.MarkKey] != "agent-1" {
			t.Fatalf("sandbox %s has %v", sb.ID, sb.Metadata)
		}
	}
	if logged := log.String(); logged != "" {
		t.Fatalf("the session logged:\n%s", logged)
	}
	a.in.Close()
	<-a.done
	a.sess.Close(context.Background())
	if n := len(d.Manager.List()); n != 2 {
		t.Fatalf("%d sandboxes after a session with a name ended", n)
	}
}
