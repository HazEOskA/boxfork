package mcp_test

import (
	"strings"
	"testing"

	"boxfork/internal/apitest"
	"boxfork/internal/mcp"
	"boxfork/internal/sandbox"
)

// A trusted sandbox is a sandbox of its session as any other: it gets the
// session's mark, and another session can neither see it nor use it nor
// kill it. A copy of it is trusted, and the session's too.
func TestASessionKeepsToItsOwnTrustedSandboxes(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.NewWith(dir, apitest.Options{AllowTrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	a := join(t, d, dir, func(s *mcp.Session) { s.Name = "agent-1" })
	b := join(t, d, dir, nil)

	text := a.ok("sandbox_create", obj{"isolation": "trusted"})
	theirs := made(t, text)
	if !strings.Contains(text, "trusted (no gVisor)") {
		t.Fatalf("the create says %q", text)
	}
	sb, err := d.Manager.Get(theirs)
	if err != nil || sb.Isolation != sandbox.IsolationTrusted || sb.Metadata[mcp.MarkKey] != "agent-1" {
		t.Fatalf("the trusted sandbox: %+v, %v", sb, err)
	}
	copied := copies(a.ok("sandbox_fork", obj{"sandbox_id": theirs}))
	if len(copied) != 1 {
		t.Fatalf("the fork made %v", copied)
	}
	if c, _ := d.Manager.Get(copied[0]); c.Isolation != sandbox.IsolationTrusted || c.Metadata[mcp.MarkKey] != "agent-1" {
		t.Fatalf("the copy: %+v", c)
	}

	missing, _ := join(t, d, dir, func(s *mcp.Session) { s.AllSandboxes = true }).tool("sandbox_exec", obj{"sandbox_id": "sbx_aaaaaaaaaaaaaaaa", "command": "true"})
	if text := b.ok("sandbox_list", obj{}); text != "This session has no sandboxes." {
		t.Fatalf("b lists %q", text)
	}
	for _, call := range []struct {
		name string
		args obj
	}{
		{"sandbox_exec", obj{"sandbox_id": theirs, "command": "true"}},
		{"sandbox_fork", obj{"sandbox_id": theirs}},
		{"sandbox_snapshot", obj{"sandbox_id": theirs}},
		{"sandbox_kill", obj{"sandbox_id": theirs}},
	} {
		if text, isErr := b.tool(call.name, call.args); !isErr || text != missing {
			t.Errorf("%s on a's trusted sandbox gave (%v) %q", call.name, isErr, text)
		}
	}
	if _, err := d.Manager.Get(theirs); err != nil {
		t.Fatalf("a's trusted sandbox after b's calls: %v", err)
	}
	if list := a.ok("sandbox_list", obj{}); !strings.Contains(list, theirs) || !strings.Contains(list, copied[0]) {
		t.Fatalf("a lists:\n%s", list)
	}
}

// A session of this build on a daemon of 0.4.1, which has no trusted
// level, asks for one as the model said: the daemon refuses it, in its own
// words, and nothing of another level is made in its place. Behind the
// stand-in the daemon would permit it, so the refusal is that of 0.4.1.
func TestATrustedSandboxOnADaemonOf041IsRefused(t *testing.T) {
	dir := t.TempDir()
	d, err := apitest.NewWith(dir, apitest.Options{AllowTrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	a := joinVia(t, apitest.Like041(d.Server.Handler()), d, dir, func(s *mcp.Session) { s.Name = "agent-1" })
	text, isErr := a.tool("sandbox_create", obj{"isolation": "trusted"})
	if !isErr || !strings.Contains(text, `unknown field "isolation"`) {
		t.Fatalf("a trusted sandbox on a daemon of 0.4.1: (%v) %q", isErr, text)
	}
	if list := d.Manager.List(); len(list) != 0 {
		t.Fatalf("sandboxes after the refusal: %+v", list)
	}
	// What 0.4.1 has still works.
	if sb, _ := d.Manager.Get(made(t, a.ok("sandbox_create", obj{}))); sb.Isolation == sandbox.IsolationTrusted {
		t.Fatalf("a plain create gave %+v", sb)
	}
}
