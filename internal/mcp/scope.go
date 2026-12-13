package mcp

// Which sandboxes and snapshots are a session's. The daemon has one API key
// and knows nothing of sessions, so the session keeps the agent to its own:
// it marks what it makes with its name, in metadata the daemon keeps, and
// answers for anything else as for what does not exist. This is a rule for
// the agent, not a wall: a program with the key reaches every sandbox.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"boxfork/internal/gpu"
	"boxfork/internal/sandbox"
	"boxfork/internal/tools"
)

// The metadata a session puts on what it makes. The daemon keeps it and
// knows nothing of its meaning, so a session needs nothing of the daemon to
// keep to its own, and a later session finds what an earlier one left.
const (
	// MarkKey holds the name of the session a sandbox or snapshot is of.
	MarkKey = "boxfork.session"
	// OwnKey is on the session's own sandbox, the one used when a call
	// names none.
	OwnKey = "boxfork.session_sandbox"
)

var nameRule = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// CheckName refuses a session name that is not 1 to 64 letters, digits,
// dots, underscores and hyphens.
func CheckName(name string) error {
	if !nameRule.MatchString(name) {
		return fmt.Errorf("the session name %q must be 1 to 64 letters, digits, '.', '_' or '-'", name)
	}
	return nil
}

// name is the name the session marks what it makes with.
func (s *Session) name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mark == "" {
		s.mark = s.Name
		if s.mark == "" {
			var b [8]byte
			rand.Read(b[:])
			s.mark = hex.EncodeToString(b[:])
		}
	}
	return s.mark
}

// text is an argument that is a string; "" for one that is not.
func text(raw json.RawMessage) string {
	var s string
	json.Unmarshal(raw, &s)
	return s
}

// takes reports whether a tool has an argument of that name.
func takes(tool, arg string) bool {
	t, _ := tools.Find(tool)
	props, _ := t.InputSchema["properties"].(map[string]any)
	_, ok := props[arg]
	return ok
}

// adopt takes a sandbox that carries the session's name as the session's.
func (s *Session) adopt(sb sandbox.Sandbox, gpus int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.started[sb.ID]; known {
		return
	}
	if s.started == nil {
		s.started = map[string]held{}
	}
	// A sandbox without an expiry is one somebody chose to keep; one with
	// an expiry is looked after as if this session had started it.
	s.started[sb.ID] = held{looked: sb.ExpiresAt != nil, gpus: gpus}
}

// owns reports whether a sandbox is the session's. One it has not met is
// asked about: it is the session's if it carries the session's name, which
// is how a session finds what an earlier one of the same name left.
func (s *Session) owns(ctx context.Context, id string) (bool, *tools.Result) {
	s.mu.Lock()
	_, known := s.started[id]
	s.mu.Unlock()
	if known {
		return true, nil
	}
	sb, err := s.Backend.Get(ctx, id)
	if notFound(err) {
		return false, nil
	}
	if err != nil {
		r := refused(err)
		return false, &r
	}
	if sb.Metadata[MarkKey] != s.name() {
		return false, nil
	}
	s.adopt(sb, len(sb.GPUs))
	return true, nil
}

// ownsSnapshot is owns for a snapshot.
func (s *Session) ownsSnapshot(ctx context.Context, id string) (bool, *tools.Result) {
	s.mu.Lock()
	known := s.snaps[id]
	s.mu.Unlock()
	if known {
		return true, nil
	}
	snap, err := s.Backend.GetSnapshot(ctx, id)
	if notFound(err) {
		return false, nil
	}
	if err != nil {
		r := refused(err)
		return false, &r
	}
	if snap.Metadata[MarkKey] != s.name() {
		return false, nil
	}
	s.noteSnapshot(id)
	return true, nil
}

func (s *Session) noteSnapshot(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snaps == nil {
		s.snaps = map[string]bool{}
	}
	s.snaps[id] = true
}

// guard holds the agent to the session's own sandboxes and snapshots. A call
// that names any other gets the answer the daemon gives for one that does
// not exist, so that a session learns nothing of what other sessions have.
func (s *Session) guard(ctx context.Context, tool string, f map[string]json.RawMessage) *tools.Result {
	if s.AllSandboxes {
		return nil
	}
	// An id that is not a string is refused by the daemon for what it is.
	if id := text(f["sandbox_id"]); id != "" && takes(tool, "sandbox_id") {
		mine, failure := s.owns(ctx, id)
		if failure != nil {
			return failure
		}
		if !mine {
			r := tools.Explain(sandbox.ErrNotFound)
			return &r
		}
	}
	for _, arg := range []string{"snapshot", "snapshot_id"} {
		if id := text(f[arg]); id != "" && takes(tool, arg) {
			mine, failure := s.ownsSnapshot(ctx, id)
			if failure != nil {
				return failure
			}
			if !mine {
				r := tools.Explain(sandbox.ErrSnapshotNotFound)
				return &r
			}
		}
	}
	return nil
}

// canMark reports whether the daemon keeps the metadata of a tool call, as
// its list of tools says. It asks once. A daemon of 0.4.1 and earlier says
// nothing of it, and refuses it.
func (s *Session) canMark(ctx context.Context) (bool, *tools.Result) {
	s.mu.Lock()
	known := s.marks
	s.mu.Unlock()
	if known != marksUnknown {
		return known == marksKept, nil
	}
	defs, err := s.Backend.Tools(ctx)
	if err != nil {
		r := refused(err)
		return false, &r
	}
	learned := marksRefused
	for _, t := range defs {
		if t.Name == "sandbox_create" && t.TakesMetadata {
			learned = marksKept
		}
	}
	s.mu.Lock()
	first := s.marks == marksUnknown
	s.marks = learned
	s.mu.Unlock()
	if first && learned == marksRefused && s.Name != "" && s.Log != nil {
		s.Log.Warn("the daemon does not keep the name of a session on what the session makes, so a later session of this name cannot take back its sandboxes; that needs a daemon of "+markSince+" or later",
			"session", s.Name, "removed_at_the_end", !s.keeps())
	}
	return learned == marksKept, nil
}

// keeps reports whether the session leaves its sandboxes when it ends.
func (s *Session) keeps() bool {
	if s.Keep != nil {
		return *s.Keep
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Name != "" && s.marks != marksRefused
}

// marked puts the session's name in the metadata of a call that makes a
// sandbox or a snapshot, over the caller's own keys.
func (s *Session) marked(args json.RawMessage, own bool) json.RawMessage {
	meta := map[string]string{}
	if raw, given := fields(args)["metadata"]; given && json.Unmarshal(raw, &meta) != nil {
		return args // not names and texts: the daemon says so
	}
	if meta == nil {
		meta = map[string]string{}
	}
	delete(meta, OwnKey)
	meta[MarkKey] = s.name()
	if own {
		meta[OwnKey] = "true"
	}
	return with(args, "metadata", meta)
}

// earlier finds the session's own sandbox that an earlier session of the
// same name left: the newest, if there are several.
func (s *Session) earlier(ctx context.Context) (sandbox.Sandbox, bool, *tools.Result) {
	all, err := s.Backend.List(ctx)
	if err != nil {
		r := refused(err)
		return sandbox.Sandbox{}, false, &r
	}
	var found sandbox.Sandbox
	for _, sb := range all {
		if sb.Metadata[MarkKey] == s.name() && sb.Metadata[OwnKey] == "true" && sb.CreatedAt.After(found.CreatedAt) {
			found = sb
		}
	}
	return found, found.ID != "", nil
}

// onlyOwn cuts the result of sandbox_list down to the session's sandboxes.
// One that carries the session's name is the session's from now on.
func (s *Session) onlyOwn(res tools.Result) tools.Result {
	var d struct {
		Sandboxes []sandbox.Sandbox `json:"sandboxes"`
	}
	if res.IsError || decodeData(res.Data, &d) != nil {
		return res
	}
	mine := []sandbox.Sandbox{}
	ids := map[string]bool{}
	for _, sb := range d.Sandboxes {
		s.mu.Lock()
		_, known := s.started[sb.ID]
		s.mu.Unlock()
		if known || sb.Metadata[MarkKey] == s.name() {
			s.adopt(sb, len(sb.GPUs))
			mine = append(mine, sb)
			ids[sb.ID] = true
		}
	}
	// Each line describes one sandbox and starts with its id.
	var lines []string
	for _, line := range strings.Split(res.Text, "\n") {
		if id, _, _ := strings.Cut(line, "  "); ids[id] {
			lines = append(lines, line)
		}
	}
	out := tools.Result{Text: strings.Join(lines, "\n"), Data: map[string]any{"sandboxes": mine}}
	if len(lines) == 0 {
		out.Text = "This session has no sandboxes."
	}
	return out
}

// hideOthers takes the ids of the sandboxes of other sessions out of the
// result of gpu_list. That a GPU is taken is still said.
func (s *Session) hideOthers(ctx context.Context, res tools.Result) tools.Result {
	var d struct {
		GPUs []gpu.Status `json:"gpus"`
	}
	if res.IsError || decodeData(res.Data, &d) != nil {
		return res
	}
	for _, g := range d.GPUs {
		if g.SandboxID == "" {
			continue
		}
		if mine, failure := s.owns(ctx, g.SandboxID); failure != nil || !mine {
			res.Text = strings.ReplaceAll(res.Text, g.SandboxID, "a sandbox of another session")
		}
	}
	return res
}
