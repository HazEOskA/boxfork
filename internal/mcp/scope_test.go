package mcp_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"boxfork/internal/apitest"
	"boxfork/internal/mcp"
	"boxfork/internal/sandbox"
)

// made is the id that a result of sandbox_create or sandbox_snapshot names.
func made(t *testing.T, text string) string {
	t.Helper()
	m := regexp.MustCompile(`(?:Created sandbox|as snapshot) (\S+?)(?:\.? |\.$|$)`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no id in %q", text)
	}
	return m[1]
}

// copies are the ids that a result of sandbox_fork names.
func copies(text string) []string {
	var ids []string
	for _, m := range regexp.MustCompile(`(?m)^(\S+)  image `).FindAllStringSubmatch(text, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// Two agents on one daemon: neither can see, use or destroy the sandboxes
// and snapshots of the other. Each call that names one of them gets the
// answer that an id that does not exist gets, word for word.
func TestASessionKeepsToItsOwnSandboxes(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	a := join(t, d, dir, nil)
	b := join(t, d, dir, nil)

	file := filepath.Join(dir, "a.txt")
	a.ok("sandbox_exec", obj{"command": "true"})
	theirs := made(t, a.ok("sandbox_create", obj{"gpu": 1}))
	a.ok("sandbox_write_file", obj{"sandbox_id": theirs, "path": file, "content": "a's work"})
	snap := made(t, a.ok("sandbox_snapshot", obj{"sandbox_id": theirs}))
	a.ok("sandbox_fork", obj{"sandbox_id": theirs, "gpu": 0})
	before := len(d.Manager.List())

	// What the daemon itself says of a sandbox and a snapshot that do not
	// exist: a session set to all sandboxes hands the ids on as they are.
	daemon := join(t, d, dir, func(s *mcp.Session) { s.AllSandboxes = true })
	missing, _ := daemon.tool("sandbox_exec", obj{"sandbox_id": "sbx_aaaaaaaaaaaaaaaa", "command": "true"})
	noSnap, _ := daemon.tool("sandbox_create", obj{"snapshot": "snap_aaaaaaaaaaaaaaaa"})
	if !strings.Contains(missing, "No sandbox has that id") || !strings.Contains(noSnap, "No snapshot has that id") {
		t.Fatalf("for ids that do not exist: %q, %q", missing, noSnap)
	}

	if text := b.ok("sandbox_list", obj{}); text != "This session has no sandboxes." {
		t.Fatalf("b lists %q", text)
	}
	for _, call := range []struct {
		name string
		args obj
	}{
		{"sandbox_exec", obj{"sandbox_id": theirs, "command": "echo b was here > " + file}},
		{"sandbox_read_file", obj{"sandbox_id": theirs, "path": file}},
		{"sandbox_write_file", obj{"sandbox_id": theirs, "path": file, "content": "b's"}},
		{"sandbox_snapshot", obj{"sandbox_id": theirs}},
		{"sandbox_fork", obj{"sandbox_id": theirs}},
		{"sandbox_reset", obj{"sandbox_id": theirs, "snapshot_id": snap}},
		{"sandbox_kill", obj{"sandbox_id": theirs}},
	} {
		if text, isErr := b.tool(call.name, call.args); !isErr || text != missing {
			t.Errorf("%s on a's sandbox gave (%v) %q", call.name, isErr, text)
		}
	}
	// Nor can b start from a's snapshot or reset its own sandbox to it.
	if text, isErr := b.tool("sandbox_create", obj{"snapshot": snap}); !isErr || text != noSnap {
		t.Errorf("a create from a's snapshot gave (%v) %q", isErr, text)
	}
	if text, isErr := b.tool("sandbox_reset", obj{"snapshot_id": snap}); !isErr || text != noSnap {
		t.Errorf("a reset to a's snapshot gave (%v) %q", isErr, text)
	}
	// b sees that a GPU is taken, not by what.
	if text := b.ok("gpu_list", obj{}); strings.Contains(text, theirs) || !strings.Contains(text, "in use by a sandbox of another session") {
		t.Errorf("b's gpu_list:\n%s", text)
	}

	// None of it reached a's work, and b started nothing for it.
	if got, _ := os.ReadFile(file); string(got) != "a's work" {
		t.Fatalf("a's file holds %q", got)
	}
	if n := len(d.Manager.List()); n != before {
		t.Fatalf("%d sandboxes, %d before b's calls", n, before)
	}
	if _, err := d.Manager.GetSnapshot(snap); err != nil {
		t.Fatalf("a's snapshot: %v", err)
	}
	// a still has all of it, and lists only its own: b has none yet.
	list := a.ok("sandbox_list", obj{})
	if n := strings.Count(list, "\n") + 1; n != 3 || !strings.Contains(list, theirs) {
		t.Fatalf("a lists:\n%s", list)
	}
	if text := a.ok("gpu_list", obj{}); !strings.Contains(text, "in use by "+theirs) {
		t.Fatalf("a's gpu_list:\n%s", text)
	}
	a.ok("sandbox_create", obj{"snapshot": snap})
	a.ok("sandbox_reset", obj{"sandbox_id": theirs, "snapshot_id": snap})
	a.ok("sandbox_kill", obj{"sandbox_id": theirs})
}

// For an agent that is given every sandbox of the daemon on purpose.
func TestASessionSetToAllSandboxesUsesThemAll(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.New(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	a := join(t, d, dir, nil)
	b := join(t, d, dir, func(s *mcp.Session) { s.AllSandboxes = true })
	theirs := made(t, a.ok("sandbox_create", obj{"gpu": 1}))
	snap := made(t, a.ok("sandbox_snapshot", obj{"sandbox_id": theirs}))
	outside, err := d.Manager.Create(context.Background(), sandbox.CreateRequest{})
	if err != nil {
		t.Fatal(err)
	}

	if list := b.ok("sandbox_list", obj{}); !strings.Contains(list, theirs) || !strings.Contains(list, outside.ID) {
		t.Fatalf("b lists:\n%s", list)
	}
	if text := b.ok("gpu_list", obj{}); !strings.Contains(text, "in use by "+theirs) {
		t.Fatalf("b's gpu_list:\n%s", text)
	}
	if text := b.ok("sandbox_exec", obj{"sandbox_id": theirs, "command": "echo b ran"}); !strings.Contains(text, "b ran") {
		t.Fatalf("b's command: %q", text)
	}
	b.ok("sandbox_create", obj{"snapshot": snap})
	b.ok("sandbox_kill", obj{"sandbox_id": theirs})
	b.ok("sandbox_kill", obj{"sandbox_id": outside.ID})
	if _, err := d.Manager.Get(theirs); err == nil {
		t.Fatal("a's sandbox is still there")
	}
}

// A session with a name finds again what an earlier session of that name
// left: its own sandbox, the others, and the snapshots. A coding agent that
// restarts starts its MCP server again, and that is this.
func TestARestartedSessionFindsItsOwnAgain(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.New(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	named := func(s *mcp.Session) { s.Name = "agent-1" } // which keeps its sandboxes at its end
	first := join(t, d, dir, named)
	file := filepath.Join(dir, "kept.txt")
	first.ok("sandbox_write_file", obj{"path": file, "content": "from before"})
	own := first.sess.Sandboxes()[0]
	other := made(t, first.ok("sandbox_create", obj{}))
	snap := made(t, first.ok("sandbox_snapshot", obj{"sandbox_id": other}))
	first.in.Close()
	<-first.done
	first.sess.Close(context.Background())

	again := join(t, d, dir, named)
	text := again.ok("sandbox_exec", obj{"command": "cat " + file})
	if !strings.Contains(text, "from before") || !strings.Contains(text, own) || !strings.Contains(text, "earlier session named agent-1") {
		t.Fatalf("the first call of the restarted session: %q", text)
	}
	if n := len(d.Manager.List()); n != 2 {
		t.Fatalf("%d sandboxes: a new one was started", n)
	}
	// The agent can name what it had, without a look at the list first.
	again.ok("sandbox_exec", obj{"sandbox_id": other, "command": "true"})
	again.ok("sandbox_create", obj{"snapshot": snap})
	if list := again.ok("sandbox_list", obj{}); !strings.Contains(list, own) || !strings.Contains(list, other) {
		t.Fatalf("the restarted session lists:\n%s", list)
	}

	// A session of another name finds none of it.
	stranger := join(t, d, dir, func(s *mcp.Session) { s.Name = "agent-2" })
	if text := stranger.ok("sandbox_list", obj{}); text != "This session has no sandboxes." {
		t.Fatalf("agent-2 lists %q", text)
	}
	if _, isErr := stranger.tool("sandbox_exec", obj{"sandbox_id": other, "command": "true"}); !isErr {
		t.Fatal("agent-2 used a sandbox of agent-1")
	}
	text = stranger.ok("sandbox_exec", obj{"command": "true"})
	if strings.Contains(text, own) || !strings.Contains(text, "was started for this session") {
		t.Fatalf("agent-2's first call: %q", text)
	}
}

// What a session holds of GPUs is counted on create, on fork and through a
// wake, and a kill gives it back.
func TestTheSessionsLimitOfGPUs(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.NewSuspending(dir, 4, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	a := join(t, d, dir, func(s *mcp.Session) { s.MaxGPUs = 2 })
	refused := func(name string, args obj, says ...string) {
		t.Helper()
		text, isErr := a.tool(name, args)
		if !isErr {
			t.Fatalf("%s %v was carried out over the limit: %q", name, args, text)
		}
		for _, say := range append(says, "at most 2 GPUs") {
			if !strings.Contains(text, say) {
				t.Fatalf("%s %v was refused with %q, which does not say %q", name, args, text, say)
			}
		}
	}

	first := made(t, a.ok("sandbox_create", obj{"gpu": 1}))
	refused("sandbox_create", obj{"gpu": 2}, "hold 1", "needs 2 more", first+" (1 GPU)", "sandbox_kill")
	// Copies have the GPUs of their original unless told otherwise.
	refused("sandbox_fork", obj{"sandbox_id": first, "count": 2}, "needs 2 more")
	a.ok("sandbox_fork", obj{"sandbox_id": first, "count": 2, "gpu": 0})
	copied := copies(a.ok("sandbox_fork", obj{"sandbox_id": first}))
	refused("sandbox_create", obj{"gpu": 1}, "hold 2")

	// A kill gives the share back.
	a.ok("sandbox_kill", obj{"sandbox_id": copied[0]})
	second := made(t, a.ok("sandbox_create", obj{"gpu": 1}))
	refused("sandbox_create", obj{"gpu": 1}, "hold 2")

	// A suspended sandbox has freed its GPU, but it takes one back on its
	// next use: its share stays counted, and the wake keeps to the limit.
	a.ok("sandbox_kill", obj{"sandbox_id": first})
	d.Advance(time.Minute)
	if got := d.Manager.Reclaim(context.Background()); !slices.Contains(got, second) {
		t.Fatalf("suspended %v", got)
	}
	free := 0
	for _, g := range d.GPUs.Status(t.Context()) {
		if g.SandboxID == "" {
			free++
		}
	}
	if free != 4 {
		t.Fatalf("%d GPUs free with the only GPU sandbox suspended", free)
	}
	a.ok("sandbox_create", obj{"gpu": 1})
	refused("sandbox_create", obj{"gpu": 1}, "hold 2", second+" (1 GPU)", "suspended")
	if text := a.ok("sandbox_exec", obj{"sandbox_id": second, "command": "echo back"}); !strings.Contains(text, "back") {
		t.Fatalf("the wake: %q", text)
	}
	if sb, _ := d.Manager.Get(second); len(sb.GPUs) != 1 {
		t.Fatalf("after the wake it holds %d GPUs", len(sb.GPUs))
	}
	refused("sandbox_create", obj{"gpu": 1}, "hold 2")

	// One that somebody else removed is found out before a refusal.
	if err := d.Manager.Kill(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	a.ok("sandbox_create", obj{"gpu": 1})
}

// The session's own sandbox counts too, and a call that is refused takes
// nothing.
func TestTheLimitOfGPUsCountsTheSessionsOwnSandbox(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.New(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	a := join(t, d, dir, func(s *mcp.Session) { s.MaxGPUs, s.GPU = 1, 1 })
	a.ok("sandbox_exec", obj{"command": "true"})
	if text, isErr := a.tool("sandbox_create", obj{"gpu": 1}); !isErr || !strings.Contains(text, "hold 1") {
		t.Fatalf("a create with the own sandbox on the only share: (%v) %q", isErr, text)
	}
	if text, isErr := a.tool("sandbox_fork", obj{}); !isErr || !strings.Contains(text, "needs 1 more") {
		t.Fatalf("a copy of the own sandbox: (%v) %q", isErr, text)
	}
	a.ok("sandbox_fork", obj{"gpu": 0})
	a.ok("sandbox_create", obj{})
	if n := len(d.Manager.List()); n != 3 {
		t.Fatalf("%d sandboxes", n)
	}
}
