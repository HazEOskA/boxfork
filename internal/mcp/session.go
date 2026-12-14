// Package mcp serves the sandbox tools to agents over the Model Context
// Protocol, and holds the session rules those agents work under.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"boxfork/internal/sandbox"
	"boxfork/internal/tools"
)

// Backend is what a session needs from a daemon.
type Backend interface {
	CallTool(ctx context.Context, name string, args json.RawMessage) (tools.Result, error)
	Get(ctx context.Context, id string) (sandbox.Sandbox, error)
	List(ctx context.Context) ([]sandbox.Sandbox, error)
	GetSnapshot(ctx context.Context, id string) (sandbox.Snapshot, error)
	Kill(ctx context.Context, id string) error
	SetTimeout(ctx context.Context, id string, d time.Duration) (sandbox.Sandbox, error)
	Tools(ctx context.Context) ([]tools.Tool, error)
}

// Session is one agent's use of the tools, from when it connects until it
// leaves. It gives the agent a sandbox of its own without being asked, keeps
// the sandboxes the agent starts alive while they are in use, holds the
// agent to them, caps how many it may have and how many GPUs they hold, and
// removes them all at the end.
type Session struct {
	Backend Backend
	// Image and GPU describe the session's own sandbox.
	Image string
	GPU   int
	// Idle is how long a sandbox the session started lives without being
	// used. Zero means 30 minutes.
	Idle time.Duration
	// MaxSandboxes caps how many sandboxes the session has at once; zero
	// means no cap.
	MaxSandboxes int
	// MaxGPUs caps how many GPUs the session's sandboxes hold at once; zero
	// means no cap. A suspended sandbox keeps its share: it takes its GPUs
	// back on its next use, inside a call the session cannot tell from any
	// other, so its share cannot be given out in the meantime.
	MaxGPUs int
	// Keep leaves the session's sandboxes running when it ends, or not.
	// Nil leaves them only for a session with a name, on a daemon that keeps
	// the name on them: only there can a later session find them.
	Keep *bool
	// Name is put on each sandbox and snapshot the session makes. A session
	// of the same name later takes back what this one left, its own sandbox
	// included. Empty, the session makes up a name that nothing else has.
	Name string
	// AllSandboxes lets the agent see and use every sandbox and snapshot of
	// the daemon. Without it the agent sees and uses only the session's.
	AllSandboxes bool
	// Log gets what the person must know, such as a daemon too old for
	// the name of the session.
	Log *slog.Logger

	ownMu sync.Mutex // held while the session's own sandbox is being found or started
	mu    sync.Mutex
	own   string
	mark  string // the name in use: Name, or the one made up
	// started holds the sandboxes of the session that it has not removed.
	started map[string]held
	// snaps holds the snapshots of the session.
	snaps map[string]bool
	// claimed is the room the calls under way have set aside. What they
	// start counts towards the caps from the moment a call is let through.
	claimed claim
	// long counts, by sandbox, the calls under way that can take long.
	long map[string]int
	// marks is what the session knows of the daemon and the metadata.
	marks marks
}

// marks is whether the tools of the daemon keep the metadata that puts the
// session's name on what it makes.
type marks int8

const (
	marksUnknown marks = iota
	marksKept
	// marksRefused is a daemon of 0.4.1 or earlier, whose tools refuse
	// metadata. The session then knows its own only from what it started.
	marksRefused
)

// markSince is the first release of the daemon that keeps the marks.
const markSince = "0.4.2"

// held is what the session knows of one of its sandboxes.
type held struct {
	// looked is whether the session looks after its lifetime: true unless
	// the agent chose a timeout itself.
	looked bool
	// gpus is how many GPUs it holds, or takes back when it wakes.
	gpus int
}

// claim is room for sandboxes and GPUs, set aside for a call.
type claim struct{ sandboxes, gpus int }

func (s *Session) idle() time.Duration {
	if s.Idle > 0 {
		return s.Idle
	}
	return 30 * time.Minute
}

// fields reads a call's arguments as an object; nil if they are not one.
func fields(args json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil {
		return nil
	}
	if m == nil {
		m = map[string]json.RawMessage{}
	}
	return m
}

func with(args json.RawMessage, key string, value any) json.RawMessage {
	m := fields(args)
	if m == nil {
		return args // not an object: the daemon says so
	}
	m[key], _ = json.Marshal(value)
	out, _ := json.Marshal(m)
	return out
}

// decodeData reads the data of a result, which came as JSON, into v.
func decodeData(data any, v any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// refused is the result for a call the daemon would not or could not take.
func refused(err error) tools.Result {
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) && coded.ErrorCode() != "" {
		if coded.ErrorCode() == "http_error" {
			// An answer without an error of the daemon, such as the 504 of
			// a proxy: its message says what gave it.
			return tools.Result{Text: err.Error(), IsError: true, Code: coded.ErrorCode()}
		}
		return tools.Result{Text: "The boxfork daemon refused the call: " + err.Error(), IsError: true, Code: coded.ErrorCode()}
	}
	return tools.Result{Text: err.Error(), IsError: true, Code: "unreachable"}
}

// heldGPUs is how many GPUs the session's sandboxes hold. The caller holds
// s.mu.
func (s *Session) heldGPUs() int {
	n := 0
	for _, h := range s.started {
		n += h.gpus
	}
	return n
}

// reserve sets room aside for a call, or says which cap the call would go
// over. The caller gives the room back with track.
func (s *Session) reserve(want claim) (full *tools.Result, overGPUs bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	have := len(s.started) + s.claimed.sandboxes
	if s.MaxSandboxes > 0 && have+want.sandboxes > s.MaxSandboxes {
		starting := ""
		if s.claimed.sandboxes > 0 {
			starting = fmt.Sprintf(", counting %d being started now", s.claimed.sandboxes)
		}
		return &tools.Result{
			IsError: true, Code: "limit_reached",
			Text: fmt.Sprintf("This session may have at most %d sandboxes at once and has %d%s. Remove one with sandbox_kill first; sandbox_list shows them.", s.MaxSandboxes, have, starting),
		}, false
	}
	gpus := s.heldGPUs() + s.claimed.gpus
	if s.MaxGPUs > 0 && want.gpus > 0 && gpus+want.gpus > s.MaxGPUs {
		var b strings.Builder
		fmt.Fprintf(&b, "This session may hold at most %s at once, and its sandboxes hold %d", plural(s.MaxGPUs, "GPU"), gpus)
		if s.claimed.gpus > 0 {
			fmt.Fprintf(&b, ", counting %d for sandboxes being started now", s.claimed.gpus)
		}
		fmt.Fprintf(&b, "; this call needs %d more. ", want.gpus)
		var holders []string
		for id, h := range s.started {
			if h.gpus > 0 {
				holders = append(holders, fmt.Sprintf("%s (%s)", id, plural(h.gpus, "GPU")))
			}
		}
		sort.Strings(holders)
		if len(holders) > 0 {
			fmt.Fprintf(&b, "They are held by %s. A suspended sandbox keeps its share, as it takes its GPUs back on its next use. ", strings.Join(holders, ", "))
		}
		b.WriteString("Remove a sandbox that holds GPUs with sandbox_kill first, or ask for fewer GPUs.")
		return &tools.Result{IsError: true, Code: "limit_reached", Text: b.String()}, true
	}
	s.claimed.sandboxes += want.sandboxes
	s.claimed.gpus += want.gpus
	return nil, false
}

// room sets room aside for a call, or refuses a call that would take the
// session over a cap. A sandbox that expired, or that somebody else
// removed, is only found out when it is next used; before a call is refused
// for GPUs that such a sandbox seems to hold, the daemon is asked.
func (s *Session) room(ctx context.Context, want claim) *tools.Result {
	full, overGPUs := s.reserve(want)
	if !overGPUs {
		return full
	}
	s.mu.Lock()
	var holders []string
	for id, h := range s.started {
		if h.gpus > 0 {
			holders = append(holders, id)
		}
	}
	s.mu.Unlock()
	for _, id := range holders {
		if _, err := s.Backend.Get(ctx, id); notFound(err) {
			s.track(tools.Result{Removed: []string{id}}, false, claim{})
		}
	}
	full, _ = s.reserve(want)
	return full
}

// gpusOf reads how many GPUs each sandbox that a result of sandbox_create or
// sandbox_fork describes was given.
func gpusOf(res tools.Result) map[string]int {
	type box struct {
		ID   string            `json:"id"`
		GPUs []json.RawMessage `json:"gpus"`
	}
	var d struct {
		box
		Sandboxes []box `json:"sandboxes"`
	}
	out := map[string]int{}
	if decodeData(res.Data, &d) != nil {
		return out
	}
	for _, b := range append(d.Sandboxes, d.box) {
		if b.ID != "" {
			out[b.ID] = len(b.GPUs)
		}
	}
	return out
}

// track records what a call started and removed, and gives back the room
// that was set aside for it.
func (s *Session) track(res tools.Result, looked bool, reserved claim) {
	var gpus map[string]int
	if len(res.Created) > 0 {
		gpus = gpusOf(res)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimed.sandboxes -= reserved.sandboxes
	s.claimed.gpus -= reserved.gpus
	if s.started == nil {
		s.started = map[string]held{}
	}
	for _, id := range res.Created {
		s.started[id] = held{looked: looked, gpus: gpus[id]}
	}
	for _, id := range res.Removed {
		delete(s.started, id)
		if s.own == id {
			s.own = ""
		}
	}
}

// share is how many GPUs a sandbox holds, as the session counts them.
func (s *Session) share(ctx context.Context, id string) int {
	s.mu.Lock()
	h, known := s.started[id]
	s.mu.Unlock()
	if known {
		return h.gpus
	}
	sb, _ := s.Backend.Get(ctx, id) // one that is gone fails the call anyway
	return len(sb.GPUs)
}

// wanted is the room a call to create or fork sets aside: its sandboxes,
// and their GPUs, read as the daemon reads them. A count of GPUs the daemon
// will refuse asks for none.
func (s *Session) wanted(ctx context.Context, tool string, args json.RawMessage) claim {
	f := fields(args)
	if tool == "sandbox_create" {
		var n int
		json.Unmarshal(f["gpu"], &n)
		return claim{1, max(n, 0)}
	}
	// Any other spelling of count, or a count that is not a whole number,
	// is refused by the daemon.
	copies := 1
	if json.Unmarshal(f["count"], &copies) != nil || copies < 1 {
		copies = 1
	}
	each, given := (*int)(nil), f["gpu"] != nil
	if given && json.Unmarshal(f["gpu"], &each) != nil {
		return claim{copies, 0}
	}
	if each == nil {
		// Left out or null: a copy has as many as its original.
		n := s.share(ctx, used(args))
		each = &n
	}
	return claim{copies, copies * max(*each, 0)}
}

// ownSandbox returns the session's own sandbox, finding or starting it if
// there is none, with a note for the agent when it is not the one it had.
// On failure it returns the result to hand to the agent.
func (s *Session) ownSandbox(ctx context.Context) (id, note string, failure *tools.Result) {
	s.ownMu.Lock()
	defer s.ownMu.Unlock()
	s.mu.Lock()
	id = s.own
	s.mu.Unlock()
	if id != "" {
		return id, "", nil
	}
	if s.Name != "" {
		sb, found, failure := s.earlier(ctx)
		if failure != nil {
			return "", "", failure
		}
		if found {
			// Suspended, it shows no GPUs: it was given the session's.
			s.adopt(sb, max(len(sb.GPUs), s.GPU))
			s.mu.Lock()
			s.own = sb.ID
			s.mu.Unlock()
			return sb.ID, fmt.Sprintf("Sandbox %s, which an earlier session named %s started, is this session's sandbox again and is used whenever sandbox_id is left out. Its files are as that session left them.", sb.ID, s.Name), nil
		}
	}
	mark, failure := s.canMark(ctx)
	if failure != nil {
		return "", "", failure
	}
	want := claim{1, max(s.GPU, 0)}
	if full := s.room(ctx, want); full != nil {
		return "", "", full
	}
	args := map[string]any{"timeout_seconds": s.idle().Seconds()}
	if s.Image != "" {
		args["image"] = s.Image
	}
	if s.GPU != 0 {
		// A negative count is refused by the daemon, as the tool kit's is.
		args["gpu"] = s.GPU
	}
	raw, _ := json.Marshal(args)
	if mark {
		raw = s.marked(raw, true)
	}
	res, err := s.Backend.CallTool(ctx, "sandbox_create", raw)
	if err != nil {
		s.track(tools.Result{}, false, want)
		r := refused(err)
		return "", "", &r
	}
	if res.IsError || len(res.Created) != 1 {
		s.track(res, true, want)
		res.IsError = true
		res.Text = "A sandbox for this session could not be started. " + res.Text
		return "", "", &res
	}
	s.track(res, true, want)
	s.mu.Lock()
	s.own = res.Created[0]
	s.mu.Unlock()
	return res.Created[0], fmt.Sprintf("Sandbox %s was started for this session and is used whenever sandbox_id is left out.", res.Created[0]), nil
}

// Call carries out one tool call under the session's rules.
func (s *Session) Call(ctx context.Context, name string, args json.RawMessage) (tools.Result, error) {
	if _, ok := tools.Find(name); !ok {
		return tools.Result{}, fmt.Errorf("%w: %s", tools.ErrUnknownTool, name)
	}
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	f := fields(args)
	if f == nil {
		// Said before anything is started on the strength of the call.
		return tools.Result{IsError: true, Code: tools.CodeInvalid, Text: "Invalid arguments: they must be a JSON object."}, nil
	}
	if refusal := s.guard(ctx, name, f); refusal != nil {
		return *refusal, nil
	}
	note := ""
	own := tools.NeedsSandbox(name, args)
	if own {
		id, said, failure := s.ownSandbox(ctx)
		if failure != nil {
			return *failure, nil
		}
		args, note = with(args, "sandbox_id", id), said
	}

	// A sandbox the agent starts without choosing a timeout is looked after
	// by the session: it lives while it is used.
	looked, want := false, claim{}
	if t, _ := tools.Find(name); t.TakesMetadata {
		// On a daemon too old to keep the mark, the session knows what it
		// makes only from the ids that the call gives back.
		mark, failure := s.canMark(ctx)
		if failure != nil {
			return *failure, nil
		}
		if name != "sandbox_snapshot" {
			want = s.wanted(ctx, name, args)
			if full := s.room(ctx, want); full != nil {
				return *full, nil
			}
			if _, chosen := f["timeout_seconds"]; !chosen {
				args, looked = with(args, "timeout_seconds", s.idle().Seconds()), true
			}
		}
		// A copy of the session's own sandbox is not the session's own
		// sandbox: the copies get the session's marks and no others.
		if mark {
			args = s.marked(args, false)
		}
	}
	call := func() (tools.Result, error) {
		defer s.hold(ctx, name, args)()
		return s.Backend.CallTool(ctx, name, args)
	}

	res, err := call()
	if err != nil {
		s.track(tools.Result{}, false, want)
		return refused(err), nil
	}
	if own && res.Code == tools.CodeSandboxNotFound {
		// The session's sandbox expired or was removed behind its back. The
		// call did nothing, so it is safe to make again in a new one.
		gone := used(args)
		s.track(tools.Result{Removed: []string{gone}}, false, claim{})
		id, _, failure := s.ownSandbox(ctx)
		if failure != nil {
			s.track(tools.Result{}, false, want)
			return *failure, nil
		}
		args = with(args, "sandbox_id", id)
		if res, err = call(); err != nil {
			s.track(tools.Result{}, false, want)
			return refused(err), nil
		}
		note = fmt.Sprintf("The session's sandbox %s no longer existed (it expired or was removed), so a new, empty one, %s, was started. Files from before are gone.", gone, id)
	}
	s.track(res, looked, want)
	if name == "sandbox_snapshot" && !res.IsError {
		var d struct {
			ID string `json:"snapshot_id"`
		}
		decodeData(res.Data, &d)
		s.noteSnapshot(d.ID)
	}
	if !s.AllSandboxes {
		switch name {
		case "sandbox_list":
			res = s.onlyOwn(res)
		case "gpu_list":
			res = s.hideOthers(ctx, res)
		}
	}
	s.touch(ctx, used(args))
	if note != "" {
		res.Text = note + "\n\n" + res.Text
	}
	return res, nil
}

// used is the sandbox a call's arguments name.
func used(args json.RawMessage) string {
	var a struct {
		ID string `json:"sandbox_id"`
	}
	json.Unmarshal(args, &a)
	return a.ID
}

// longest is the longest any tool's call can take.
var longest = func() time.Duration {
	var most float64
	for _, t := range tools.List() {
		most = max(most, t.LongestSeconds)
	}
	return time.Duration(most * float64(time.Second))
}()

// hold keeps the sandbox a call is about to run in for as long as the call
// can take, until the returned function is called. A sandbox's expiry is
// otherwise only pushed back when a call returns, so a command longer than
// what was left would lose its sandbox half-way.
func (s *Session) hold(ctx context.Context, name string, args json.RawMessage) (done func()) {
	id := used(args)
	if t, ok := tools.Find(name); !ok || t.LongestSeconds <= 0 || id == "" {
		return func() {}
	}
	s.mu.Lock()
	if s.long == nil {
		s.long = map[string]int{}
	}
	s.long[id]++
	s.mu.Unlock()
	s.touch(ctx, id)
	return func() {
		s.mu.Lock()
		if s.long[id]--; s.long[id] <= 0 {
			delete(s.long, id)
		}
		s.mu.Unlock()
	}
}

// touch pushes back the expiry of a sandbox the session looks after: to the
// session's idle time from now, and for as long as a call that can take long
// is under way in it, by that much more.
func (s *Session) touch(ctx context.Context, id string) {
	s.mu.Lock()
	looked := s.started[id].looked
	d := s.idle()
	if s.long[id] > 0 {
		d += longest
	}
	s.mu.Unlock()
	if looked {
		// Best effort: a sandbox that is gone is found out on its next use.
		s.Backend.SetTimeout(ctx, id, d)
	}
}

// Sandboxes returns the sandboxes of the session that it has not removed.
func (s *Session) Sandboxes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.started))
	for id := range s.started {
		ids = append(ids, id)
	}
	return ids
}

// Close removes the sandboxes of the session, unless it was told to keep
// them. It returns what could not be removed; those expire on their own.
func (s *Session) Close(ctx context.Context) []error {
	if s.keeps() {
		return nil
	}
	ids := s.Sandboxes()
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Backend.Kill(ctx, id); err != nil && !notFound(err) {
				errs[i] = fmt.Errorf("removing %s: %w", id, err)
				return
			}
			s.track(tools.Result{Removed: []string{id}}, false, claim{})
		}()
	}
	wg.Wait()
	var out []error
	for _, err := range errs {
		if err != nil {
			out = append(out, err)
		}
	}
	return out
}

// notFound reports whether a call failed because the sandbox or snapshot was
// not there, which is the outcome that was wanted for a kill.
func notFound(err error) bool {
	var nf interface{ NotFound() bool }
	return errors.As(err, &nf) && nf.NotFound()
}
