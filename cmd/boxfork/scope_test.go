package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"boxfork/internal/apitest"
)

// stdioAgent is an MCP client of one boxfork mcp process.
type stdioAgent struct {
	t    *testing.T
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	next int
}

func (c *cli) agent(env []string, args ...string) *stdioAgent {
	c.t.Helper()
	with := *c
	with.env = append(slices.Clone(c.env), env...)
	cmd, in, out := with.mcp(args...)
	return &stdioAgent{t: c.t, cmd: cmd, in: in, out: bufio.NewReader(out)}
}

// tool makes a tool call and returns the text of its result and whether it
// is an error.
func (a *stdioAgent) tool(name string, args map[string]any) (string, bool) {
	a.t.Helper()
	a.next++
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": a.next, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	if _, err := a.in.Write(append(msg, '\n')); err != nil {
		a.t.Fatal(err)
	}
	for {
		line, err := a.out.ReadString('\n')
		if err != nil {
			a.t.Fatalf("%s: no answer: %v", name, err)
		}
		var reply struct {
			ID     int `json:"id"`
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &reply) != nil || reply.ID != a.next {
			continue
		}
		if len(reply.Result.Content) != 1 {
			a.t.Fatalf("%s was answered %s", name, line)
		}
		return reply.Result.Content[0].Text, reply.Result.IsError
	}
}

// leave hangs up as an agent does and waits for the process to end.
func (a *stdioAgent) leave() {
	a.t.Helper()
	a.in.Close()
	if st := exited(a.t, a.cmd); !st.Success() {
		a.t.Fatalf("boxfork mcp ended with %v", st)
	}
}

var createdID = regexp.MustCompile(`(?:Created sandbox|as snapshot) (\S+?)(?:\.? |\.$|$)`)

// Two agents, each with its own boxfork mcp over stdio, on one daemon: the
// second cannot see or touch what the first made, unless the person gave it
// every sandbox on purpose.
func TestMCPProcessesKeepToTheirOwnSandboxes(t *testing.T) {
	c := newCLI(t)
	a := c.agent(nil)
	text, _ := a.tool("sandbox_create", map[string]any{})
	theirs := createdID.FindStringSubmatch(text)[1]
	text, _ = a.tool("sandbox_snapshot", map[string]any{"sandbox_id": theirs})
	snap := createdID.FindStringSubmatch(text)[1]

	b := c.agent(nil)
	if text, isErr := b.tool("sandbox_list", map[string]any{}); isErr || text != "This session has no sandboxes." {
		t.Fatalf("the second agent lists (%v) %q", isErr, text)
	}
	for name, args := range map[string]map[string]any{
		"sandbox_kill":      {"sandbox_id": theirs},
		"sandbox_read_file": {"sandbox_id": theirs, "path": "/etc/hosts"},
		"sandbox_create":    {"snapshot": snap},
	} {
		if text, isErr := b.tool(name, args); !isErr || !strings.Contains(text, "has that id") {
			t.Errorf("the second agent's %s gave (%v) %q", name, isErr, text)
		}
	}
	if _, err := c.d.Manager.Get(theirs); err != nil {
		t.Fatalf("the first agent's sandbox: %v", err)
	}

	all := c.agent(nil, "--all-sandboxes")
	if text, _ := all.tool("sandbox_list", map[string]any{}); !strings.Contains(text, theirs) {
		t.Fatalf("with --all-sandboxes: %q", text)
	}
	if text, isErr := all.tool("sandbox_kill", map[string]any{"sandbox_id": theirs}); isErr {
		t.Fatalf("with --all-sandboxes, the kill: %q", text)
	}
	a.leave()
	b.leave()
	all.leave()
	c.gone("after the three agents left")
}

// An agent that restarts, with the same session name, has its sandbox back
// with its files. The name comes from --session or BOXFORK_SESSION.
func TestMCPSessionWithANameOutlivesItsProcess(t *testing.T) {
	c := newCLI(t)
	file := filepath.Join(c.dir, "kept.txt")
	first := c.agent(nil, "--session", "agent-7")
	if text, isErr := first.tool("sandbox_write_file", map[string]any{"path": file, "content": "from the first run"}); isErr {
		t.Fatal(text)
	}
	first.leave()
	if n := len(c.d.Manager.List()); n != 1 {
		t.Fatalf("%d sandboxes after a session with a name ended", n)
	}

	again := c.agent([]string{"BOXFORK_SESSION=agent-7"})
	text, isErr := again.tool("sandbox_exec", map[string]any{"command": "cat " + file})
	if isErr || !strings.Contains(text, "from the first run") || !strings.Contains(text, "earlier session named agent-7") {
		t.Fatalf("after the restart: (%v) %q", isErr, text)
	}
	again.leave()

	// --keep=false asks for the removal at the end all the same.
	last := c.agent(nil, "--session", "agent-7", "--keep=false")
	if text, isErr := last.tool("sandbox_exec", map[string]any{"command": "cat " + file}); isErr || !strings.Contains(text, "from the first run") {
		t.Fatalf("the third run: (%v) %q", isErr, text)
	}
	last.leave()
	c.gone("after a session with --keep=false ended")
}

func TestMCPMaxGPUs(t *testing.T) {
	// The daemon has one GPU. Without the limit it refuses the second as
	// well, but in its own words: that no GPU is free.
	c := newCLI(t)
	a := c.agent(nil, "--max-gpus", "1")
	if text, isErr := a.tool("sandbox_create", map[string]any{"gpu": 1}); isErr {
		t.Fatal(text)
	}
	text, isErr := a.tool("sandbox_create", map[string]any{"gpu": 1})
	if !isErr || !strings.Contains(text, "at most 1 GPU at once") || !strings.Contains(text, "sandbox_kill") {
		t.Fatalf("a second GPU: (%v) %q", isErr, text)
	}
	a.leave()

	for _, tc := range []struct {
		args []string
		say  string
	}{
		{[]string{"--max-gpus", "-1"}, "--max-gpus cannot be negative"},
		{[]string{"--gpu", "2", "--max-gpus", "1"}, "--gpu 2 is more than --max-gpus 1"},
		{[]string{"--session", "two words"}, `the session name "two words" must be`},
	} {
		if o := c.runWith("", append([]string{"mcp"}, tc.args...)...); o.status == 0 || !strings.Contains(o.stderr, tc.say) || o.stdout != "" {
			t.Errorf("mcp %v gave %+v", tc.args, o)
		}
	}
}

// syncBuffer is the standard error of a process, read by the test.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// boxfork mcp of this build against a daemon of 0.4.1, whose tools refuse
// metadata: the agent works, keeps to its own sandboxes, and the person is
// told one time what a session name cannot do there.
func TestMCPWithADaemonOf041(t *testing.T) {
	c := newCLI(t)
	old := httptest.NewServer(apitest.Like041(c.d.Server.Handler()))
	t.Cleanup(old.Close)
	for i, kv := range c.env {
		if strings.HasPrefix(kv, "BOXFORK_URL=") {
			c.env[i] = "BOXFORK_URL=" + old.URL
		}
	}
	var log syncBuffer
	c.mcpLog = &log
	a := c.agent(nil, "--session", "agent-7")
	if text, isErr := a.tool("sandbox_exec", map[string]any{"command": "echo works"}); isErr || !strings.Contains(text, "works") {
		t.Fatalf("a command: (%v) %q", isErr, text)
	}
	text, isErr := a.tool("sandbox_create", map[string]any{})
	if isErr {
		t.Fatal(text)
	}
	theirs := createdID.FindStringSubmatch(text)[1]
	c.mcpLog = nil
	b := c.agent(nil)
	if text, isErr := b.tool("sandbox_kill", map[string]any{"sandbox_id": theirs}); !isErr || !strings.Contains(text, "No sandbox has that id") {
		t.Fatalf("the second agent's kill: (%v) %q", isErr, text)
	}
	a.leave()
	b.leave()
	if n := strings.Count(log.String(), "level=WARN"); n != 1 || !strings.Contains(log.String(), "0.5.0 or later") {
		t.Fatalf("%d warnings in:\n%s", n, log.String())
	}
	// A later session could not find them, so they went with the session.
	c.gone("after a session with a name ended on a daemon of 0.4.1")
}
