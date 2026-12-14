package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"boxfork/internal/engine"
	"boxfork/internal/engine/enginetest"
	"boxfork/internal/gpu"
)

// forgetSandboxes leaves the state file with no record of a sandbox, as when
// the daemon stops after it made a container and before it wrote the record.
// The rest of the file stays, the mark of the daemon with it.
func forgetSandboxes(path string) error {
	st, err := loadState(path)
	if err != nil {
		return err
	}
	st.Sandboxes = nil
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// containersOf are the containers that carry the label of the sandbox, which
// is how a person finds them with docker ps --filter label=boxfork.id=<id>.
func containersOf(e *env, id string) []enginetest.Container {
	var out []enginetest.Container
	for _, c := range e.eng.Containers() {
		if c.Spec.Labels[LabelID] == id {
			out = append(out, c)
		}
	}
	return out
}

func containerIDs(e *env) []string {
	var out []string
	for _, c := range e.eng.Containers() {
		out = append(out, c.ID)
	}
	return out
}

// The engine's name server gives the name of a container to each container on
// its network that asks. So no way to make a container puts the id of its
// sandbox in the name: the label has it.
func TestContainerNamesHoldNoSandboxID(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 0, nil)
	a := mustCreate(t, e.m, CreateRequest{})
	snap, err := e.m.Snapshot(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := mustCreate(t, e.m, CreateRequest{Snapshot: snap.ID})
	fork, err := e.m.Fork(ctx, a.ID, ForkRequest{Count: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Reset(ctx, b.ID, ResetRequest{Snapshot: snap.ID}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.m.SetPool(ctx, PoolRequest{Image: "python:3.12", Size: 1}); err != nil {
		t.Fatal(err)
	}
	e.m.FillPools(ctx)
	pooled := mustCreate(t, e.m, CreateRequest{Image: "python:3.12"})

	ids := []string{a.ID, b.ID, pooled.ID, fork.Sandboxes[0].ID, fork.Sandboxes[1].ID}
	names := map[string]bool{}
	for _, id := range ids {
		cs := containersOf(e, id)
		if len(cs) != 1 {
			t.Fatalf("sandbox %s has %d containers with its label, want 1", id, len(cs))
		}
		name := cs[0].Spec.Name
		if !strings.HasPrefix(name, "boxfork-") || strings.Contains(name, "sbx_") {
			t.Errorf("the container of %s has the name %q", id, name)
		}
		if names[name] {
			t.Errorf("two containers have the name %q", name)
		}
		names[name] = true
	}
}

// A name that another container has is not the sandbox's: boxfork tries a
// new one, and never removes the container that has it.
func TestATakenContainerNameIsLeftToItsContainer(t *testing.T) {
	ctx := context.Background()
	// takeNames has someone take the name of each of the next n containers
	// of a sandbox between the pick of the name and the create.
	takeNames := func(e *env, n int) *[]string {
		var theirs []string
		e.eng.OnCreate = func(spec engine.CreateSpec) {
			if spec.Labels[LabelID] == "" || len(theirs) == n {
				return
			}
			id, err := e.eng.Create(ctx, engine.CreateSpec{Name: spec.Name, Labels: map[string]string{"app": "db"}})
			if err != nil {
				t.Errorf("taking the name %s: %v", spec.Name, err)
				return
			}
			theirs = append(theirs, id)
		}
		return &theirs
	}

	t.Run("the next name", func(t *testing.T) {
		e := setup(t, 0, nil)
		theirs := takeNames(e, 1)
		sb := mustCreate(t, e.m, CreateRequest{})
		if out := say(t, e.m, sb.ID, "echo up"); out != "up" {
			t.Fatalf("the sandbox said %q", out)
		}
		e.m.Reconcile(ctx)
		left := containerIDs(e)
		if len(*theirs) != 1 || !slices.Contains(left, (*theirs)[0]) {
			t.Fatalf("the container with the taken name: %v, left %v", *theirs, left)
		}
		if cs := containersOf(e, sb.ID); len(cs) != 1 || !strings.HasPrefix(cs[0].Spec.Name, "boxfork-") {
			t.Fatalf("the sandbox's containers: %+v", cs)
		}
	})

	t.Run("each name", func(t *testing.T) {
		e := setup(t, 0, nil)
		theirs := takeNames(e, nameTries)
		if sb, err := e.m.Create(ctx, CreateRequest{}); err == nil {
			t.Fatalf("a sandbox was made, %s, with each name taken", sb.ID)
		}
		e.m.Reconcile(ctx)
		left := containerIDs(e)
		slices.Sort(left)
		want := slices.Clone(*theirs)
		slices.Sort(want)
		if len(want) != nameTries || !slices.Equal(left, want) {
			t.Fatalf("left %v, want the %d containers with the names: %v", left, nameTries, want)
		}
		if l := e.m.List(); len(l) != 0 {
			t.Fatalf("listed: %+v", l)
		}
	})
}

// At its start a daemon removes a container it has no record of only when the
// container has its label, a name of boxfork and the daemon's own mark.
func TestAStartRemovesOnlyLeftoversWithItsMark(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 0, nil)
	mine := mustCreate(t, e.m, CreateRequest{})
	mark := containersOf(e, mine.ID)[0].Spec.Labels[LabelDaemon]
	if mark == "" {
		t.Fatal("the container of a sandbox has no mark of its daemon")
	}
	start := func(name string, labels map[string]string) string {
		id, err := e.eng.Create(ctx, engine.CreateSpec{Name: name, Labels: labels})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.eng.Start(ctx, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	keep := map[string]string{
		// A person's own container, with a name that starts as boxfork's.
		start("boxfork-db", nil): "a container with only a name of boxfork",
		// A sandbox of another daemon on the same engine.
		start("boxfork-theirs", map[string]string{LabelManaged: "true", LabelID: "sbx_theirs", LabelGPUs: "", LabelDaemon: "another"}): "a container of another daemon",
		// A container of an earlier build, which put no mark.
		start("boxfork-sbx_old", map[string]string{LabelManaged: "true", LabelID: "sbx_old", LabelGPUs: ""}): "a container of an earlier build",
	}
	// Made by this daemon, which then stopped before it wrote the record.
	lost := start("boxfork-lost", map[string]string{LabelManaged: "true", LabelID: "sbx_lost", LabelGPUs: "", LabelDaemon: mark})

	// The daemon checks each label itself, whatever the engine's filter.
	e.eng.IgnoreFilter = true
	m2, err := New(ctx, e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	m2.Reconcile(ctx)
	m2.Sweep(ctx)
	left := containerIDs(e)
	for id, what := range keep {
		if !slices.Contains(left, id) {
			t.Errorf("%s was removed", what)
		}
	}
	if slices.Contains(left, lost) {
		t.Error("a leftover of this daemon was not removed")
	}
	if out := say(t, m2, mine.ID, "echo mine"); out != "mine" {
		t.Errorf("the sandbox of this daemon said %q", out)
	}
}

// A container that a start leaves alone keeps its GPUs out of reach while it
// runs. Here it is the daemon's own, whose state file is gone, and with it
// the mark.
func TestTheGPUsOfAContainerLeftAloneStayHeldWhileItRuns(t *testing.T) {
	ctx := context.Background()
	wantGPU := CreateRequest{GPU: &gpu.Request{Count: 1}}
	e := setup(t, 1, nil)
	sb := mustCreate(t, e.m, wantGPU)
	cid := containersOf(e, sb.ID)[0].ID
	if err := os.Remove(e.cfg.StatePath); err != nil {
		t.Fatal(err)
	}
	alloc, err := gpu.NewAllocator(ctx, prober{{Index: 0, UUID: "GPU-a", Name: "NVIDIA A100", MemoryMB: 40960}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := e.cfg
	cfg.GPUs = alloc
	m2, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if left := containerIDs(e); !slices.Equal(left, []string{cid}) {
		t.Fatalf("containers after the start: %v, want %s", left, cid)
	}
	if _, err := m2.Get(sb.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a sandbox without a record is listed: %v", err)
	}
	var unavailable *gpu.ErrUnavailable
	m2.Reconcile(ctx)
	if _, err := m2.Create(ctx, wantGPU); !errors.As(err, &unavailable) {
		t.Fatalf("the GPU of a container that runs was handed out: %v", err)
	}
	// A person removes it: the next look frees its GPU.
	if err := e.eng.Remove(ctx, cid); err != nil {
		t.Fatal(err)
	}
	m2.Reconcile(ctx)
	mustCreate(t, m2, wantGPU)
}

// A daemon of this build starts where an earlier build left its sandboxes:
// each container named after its sandbox, with no mark, and a state file
// without one. It finds each sandbox, and each call works on it.
func TestAnUpgradeKeepsTheContainersOfAnEarlierBuild(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 1, nil)
	if _, err := e.m.CreateVolume(ctx, "data"); err != nil {
		t.Fatal(err)
	}
	withVolume := mustCreate(t, e.m, CreateRequest{Volumes: []Mount{{Name: "data", Path: "/data"}}, Timeout: dur(time.Hour)})
	onGPU := mustCreate(t, e.m, CreateRequest{GPU: &gpu.Request{Count: 1}, Timeout: dur(time.Hour)})
	idle := mustCreate(t, e.m, CreateRequest{SuspendAfter: dur(time.Minute), Timeout: dur(time.Hour)})
	if _, _, err := e.m.SetPool(ctx, PoolRequest{Image: "python:3.12", Size: 1}); err != nil {
		t.Fatal(err)
	}
	e.m.FillPools(ctx)
	e.clock.Advance(time.Minute)
	if got := e.m.Reclaim(ctx); !slices.Equal(got, []string{idle.ID}) {
		t.Fatalf("suspended %v", got)
	}

	// What 0.4.1 leaves: the name boxfork-<sandbox id>, and no mark.
	for _, c := range e.eng.Containers() {
		labels := maps.Clone(c.Spec.Labels)
		delete(labels, LabelDaemon)
		e.eng.Restyle(c.ID, "boxfork-"+labels[LabelID], labels)
	}
	b, err := os.ReadFile(e.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	delete(st, "daemon")
	if b, err = json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfg.StatePath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	before := containerIDs(e)

	m2, err := New(ctx, e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if after := containerIDs(e); !slices.Equal(after, before) {
		t.Fatalf("containers after the start: %v, before: %v", after, before)
	}
	// The same containers, under names that the name server can give away.
	for _, c := range e.eng.Containers() {
		if !strings.HasPrefix(c.Spec.Name, "boxfork-") || strings.Contains(c.Spec.Name, "sbx_") {
			t.Errorf("after the start, the container of %s has the name %q", c.Spec.Labels[LabelID], c.Spec.Name)
		}
	}
	for _, id := range []string{withVolume.ID, onGPU.ID, idle.ID} {
		if _, err := m2.Get(id); err != nil {
			t.Fatalf("sandbox %s after the upgrade: %v", id, err)
		}
	}
	if out := say(t, m2, withVolume.ID, "echo volume"); out != "volume" {
		t.Errorf("the sandbox with a volume said %q", out)
	}
	if out := say(t, m2, onGPU.ID, "echo gpu"); out != "gpu" {
		t.Errorf("the sandbox on a GPU said %q", out)
	}
	pooled := mustCreate(t, m2, CreateRequest{Image: "python:3.12"})
	if cs := containersOf(e, pooled.ID); len(cs) != 1 || !slices.Contains(before, cs[0].ID) {
		t.Errorf("the sandbox from the pool is not in the container that waited: %+v", cs)
	}
	if out := say(t, m2, idle.ID, "echo back"); out != "back" {
		t.Errorf("the suspended sandbox said %q", out)
	}
	snap, err := m2.Snapshot(ctx, withVolume.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	fork, err := m2.Fork(ctx, withVolume.ID, ForkRequest{Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out := say(t, m2, fork.Sandboxes[0].ID, "echo copy"); out != "copy" {
		t.Errorf("the fork said %q", out)
	}
	if _, err := m2.Reset(ctx, withVolume.ID, ResetRequest{Snapshot: snap.ID}); err != nil {
		t.Fatal(err)
	}
	if out := say(t, m2, withVolume.ID, "echo reset"); out != "reset" {
		t.Errorf("the reset sandbox said %q", out)
	}
	if err := m2.Kill(ctx, onGPU.ID); err != nil {
		t.Fatal(err)
	}
	if len(containersOf(e, onGPU.ID)) != 0 {
		t.Error("the killed sandbox still has a container")
	}
	mustCreate(t, m2, CreateRequest{GPU: &gpu.Request{Count: 1}})
	// The containers of the earlier build that a call replaced are gone, and
	// each new one has a name that holds no id.
	for _, c := range e.eng.Containers() {
		if id := c.Spec.Labels[LabelID]; id == withVolume.ID || id == idle.ID {
			if strings.Contains(c.Spec.Name, "sbx_") {
				t.Errorf("sandbox %s is still in the container %s", id, c.Spec.Name)
			}
		}
	}
}

// A container of an earlier build that the engine does not rename keeps its
// name, and its sandbox works on.
func TestAContainerThatIsNotRenamedWorksOn(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 0, nil)
	sb := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	c := containersOf(e, sb.ID)[0]
	e.eng.Restyle(c.ID, "boxfork-"+sb.ID, c.Spec.Labels)
	e.eng.SetFail("Rename", errors.New("the engine refuses"))
	m2, err := New(ctx, e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if out := say(t, m2, sb.ID, "echo on"); out != "on" {
		t.Fatalf("the sandbox said %q", out)
	}
	if cs := containersOf(e, sb.ID); len(cs) != 1 || cs[0].ID != c.ID || cs[0].Spec.Name != "boxfork-"+sb.ID {
		t.Fatalf("the containers of the sandbox: %+v", cs)
	}
}
