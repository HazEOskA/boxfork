package sandbox

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"boxfork/internal/engine"
	"boxfork/internal/engine/enginetest"
	"boxfork/internal/guest"
)

// gvisorHost is a daemon on a machine that has gVisor, as Detect leaves
// it; allow is whether its administrator permits trusted sandboxes.
func gvisorHost(t *testing.T, allow bool) *env {
	t.Helper()
	return setup(t, 0, func(c *Config) {
		c.Isolation, c.Runtime, c.AllowTrusted = IsolationGVisor, RuntimeGVisor, allow
	})
}

// restart is the daemon started again on the same engine and state file,
// with or without --allow-trusted. log gets what it says.
func (e *env) restart(t *testing.T, allow bool, log *bytes.Buffer) {
	t.Helper()
	cfg := e.cfg
	cfg.AllowTrusted = allow
	if log != nil {
		cfg.Log = slog.New(slog.NewTextHandler(log, nil))
	}
	m, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.m, e.cfg = m, cfg
}

// plain returns the containers the engine has that do not run under
// gVisor, each as a sandbox id and a container id.
func plain(e *env) []string {
	var out []string
	for _, c := range e.eng.Containers() {
		if c.Spec.Runtime != RuntimeGVisor {
			out = append(out, c.Spec.Labels[LabelID]+"="+c.ID)
		}
	}
	return out
}

// specOf is how the engine was asked to make the container that a sandbox
// has now.
func specOf(t *testing.T, e *env, id string) engine.CreateSpec {
	t.Helper()
	cid := cidOf(e, id)
	for _, c := range e.eng.Containers() {
		if c.ID == cid && cid != "" {
			return c.Spec
		}
	}
	t.Fatalf("sandbox %s has no container", id)
	return engine.CreateSpec{}
}

// cidOf is the container that the record of a sandbox names now. A reset
// can give a sandbox a container of a pool, which carries the label of the
// sandbox it was made for.
func cidOf(e *env, id string) string {
	e.m.mu.Lock()
	defer e.m.mu.Unlock()
	if rec, ok := e.m.boxes[id]; ok {
		return rec.ContainerID
	}
	return ""
}

func notPermitted(t *testing.T, what string, err error) {
	t.Helper()
	var no *NotPermittedError
	if !errors.As(err, &no) || !strings.Contains(no.Msg, "--allow-trusted") {
		t.Fatalf("%s: err = %v (%T), want a refusal that names --allow-trusted", what, err, err)
	}
}

func snapshotImageCount(e *env) int {
	n := 0
	for _, ref := range e.eng.Images() {
		if isSnapshotImage(ref) {
			n++
		}
	}
	return n
}

func TestATrustedSandboxIsAPlainContainerWithNoCapabilities(t *testing.T) {
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, CPUs: 1, MemoryMB: 512})
	gv := mustCreate(t, e.m, CreateRequest{CPUs: 1, MemoryMB: 512})

	if tr.Isolation != IsolationTrusted || gv.Isolation != IsolationGVisor {
		t.Fatalf("isolation reported: trusted %q, default %q", tr.Isolation, gv.Isolation)
	}
	ts, gs := specOf(t, e, tr.ID), specOf(t, e, gv.ID)
	if ts.Runtime != "runc" || !ts.NoCapabilities {
		t.Fatalf("the trusted sandbox's container: runtime %q, no capabilities %v", ts.Runtime, ts.NoCapabilities)
	}
	if gs.Runtime != RuntimeGVisor || gs.NoCapabilities {
		t.Fatalf("the default sandbox's container: runtime %q, no capabilities %v", gs.Runtime, gs.NoCapabilities)
	}
	// Everything else is what any sandbox gets.
	if ts.CPUs != gs.CPUs || ts.MemoryMB != gs.MemoryMB || ts.PidsLimit != gs.PidsLimit || ts.Network != gs.Network || ts.Network != NetworkName {
		t.Fatalf("the limits or the network differ: trusted %+v, default %+v", ts, gs)
	}
	// Every way a client reads a sandbox says what it is.
	if got := state(t, e.m, tr.ID); got.Isolation != IsolationTrusted {
		t.Fatalf("get: %q", got.Isolation)
	}
	levels := map[string]string{}
	for _, sb := range e.m.List() {
		levels[sb.ID] = sb.Isolation
	}
	if levels[tr.ID] != IsolationTrusted || levels[gv.ID] != IsolationGVisor {
		t.Fatalf("list: %v", levels)
	}
	// A trusted sandbox gets the name servers of every other sandbox of
	// the daemon, and not the engine's own resolver, which answers with the
	// addresses of the other sandboxes on the network.
	given := map[string][]string{}
	for _, c := range e.eng.DNSCalls() {
		given[c.ID] = c.Servers
	}
	tDNS, ok := given[containerOf(t, e, tr.ID)]
	if gDNS, gok := given[containerOf(t, e, gv.ID)]; !ok || !gok || !slices.Equal(tDNS, gDNS) {
		t.Fatalf("name servers: the trusted sandbox %v (%v), the one under gVisor %v (%v)", tDNS, ok, gDNS, gok)
	}
}

func TestWithoutTheFlagNoCreateOrPoolGetsATrustedSandbox(t *testing.T) {
	e := gvisorHost(t, false)
	ctx := context.Background()
	_, err := e.m.Create(ctx, CreateRequest{Isolation: IsolationTrusted})
	notPermitted(t, "create", err)
	_, _, err = e.m.SetPool(ctx, PoolRequest{Isolation: IsolationTrusted, Size: 1})
	notPermitted(t, "pool", err)
	e.m.FillPools(ctx)
	if n := len(e.eng.Containers()); n != 0 || len(e.m.List()) != 0 || len(e.m.ListPools()) != 0 {
		t.Fatalf("after the refusals: %d containers, %d sandboxes, %d pools", n, len(e.m.List()), len(e.m.ListPools()))
	}
	// The daemon's own level is still there for the asking, by its name too.
	for _, level := range []string{"", IsolationGVisor} {
		sb := mustCreate(t, e.m, CreateRequest{Isolation: level})
		if sb.Isolation != IsolationGVisor || specOf(t, e, sb.ID).Runtime != RuntimeGVisor {
			t.Fatalf("isolation %q gave %q", level, sb.Isolation)
		}
	}
	if p := plain(e); len(p) != 0 {
		t.Fatalf("containers without gVisor: %v", p)
	}
}

func TestARequestNamesOnlyALevelThatTheDaemonHas(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	for _, level := range []string{"container", "runc", "process", "TRUSTED", "none"} {
		var inv *InvalidError
		if _, err := e.m.Create(ctx, CreateRequest{Isolation: level}); !errors.As(err, &inv) {
			t.Fatalf("isolation %q: err = %v, want an invalid request", level, err)
		}
	}
	// A daemon without gVisor does not hand out less than was asked for.
	plainHost := setup(t, 0, nil)
	var unsup *UnsupportedError
	if _, err := plainHost.m.Create(ctx, CreateRequest{Isolation: IsolationGVisor}); !errors.As(err, &unsup) {
		t.Fatalf("gvisor from a daemon without it: err = %v", err)
	}
	// Where the level does not exist at all, the refusal says why, and it
	// is not one that a flag would lift.
	none := setup(t, 0, func(c *Config) {
		c.Engine.(*enginetest.Fake).NoTrustedWhy = "Kubernetes has no trusted level in this version"
		c.AllowTrusted = true
	})
	if _, err := none.m.Create(ctx, CreateRequest{Isolation: IsolationTrusted}); !errors.As(err, &unsup) || !strings.Contains(unsup.Msg, "Kubernetes") {
		t.Fatalf("trusted where there is none: err = %v", err)
	}
	if n := len(plainHost.eng.Containers()) + len(none.eng.Containers()); n != 0 {
		t.Fatalf("%d containers after the refusals", n)
	}
}

// The daemon's check of the runtime holds a trusted sandbox too: one that
// the engine ran with another runtime than it asked for is removed.
func TestATrustedSandboxThatTheEngineRunsWithAnotherRuntimeIsRemoved(t *testing.T) {
	e := setup(t, 0, func(c *Config) { c.AllowTrusted = true })
	e.eng.IgnoreRuntime = true
	_, err := e.m.Create(context.Background(), CreateRequest{Isolation: IsolationTrusted})
	if err == nil || !strings.Contains(err.Error(), `"runc" runtime but the container engine used "oci"`) {
		t.Fatalf("err = %v", err)
	}
	if n := len(e.eng.Containers()); n != 0 || len(e.m.List()) != 0 {
		t.Fatalf("%d containers and %d sandboxes are left", n, len(e.m.List()))
	}
}

func TestAForkKeepsTheLevelOfItsOriginalUnlessItNamesOne(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted})
	gv := mustCreate(t, e.m, CreateRequest{})

	f, err := e.m.Fork(ctx, tr.ID, ForkRequest{Count: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Sandboxes {
		if c.Isolation != IsolationTrusted || specOf(t, e, c.ID).Runtime != "runc" {
			t.Fatalf("a copy of a trusted sandbox: %+v", c)
		}
	}
	f, err = e.m.Fork(ctx, tr.ID, ForkRequest{Isolation: IsolationGVisor})
	if err != nil {
		t.Fatal(err)
	}
	if c := f.Sandboxes[0]; c.Isolation != IsolationGVisor || specOf(t, e, c.ID).Runtime != RuntimeGVisor {
		t.Fatalf("a copy under gVisor of a trusted sandbox: %+v", c)
	}
	f, err = e.m.Fork(ctx, gv.ID, ForkRequest{})
	if err != nil || f.Sandboxes[0].Isolation != IsolationGVisor {
		t.Fatalf("a copy of a gVisor sandbox: %+v, %v", f, err)
	}

	// What ran under gVisor does not leave it by a fork: refused before a
	// file is saved.
	commits, boxes := e.eng.Commits(), len(e.m.List())
	var inv *InvalidError
	if _, err := e.m.Fork(ctx, gv.ID, ForkRequest{Isolation: IsolationTrusted}); !errors.As(err, &inv) || !strings.Contains(inv.Msg, gv.ID) {
		t.Fatalf("a trusted copy of a gVisor sandbox: err = %v", err)
	}
	if e.eng.Commits() != commits || len(e.m.List()) != boxes {
		t.Fatalf("the refused fork began %d saves of files, and made %d sandboxes", e.eng.Commits()-commits, len(e.m.List())-boxes)
	}
}

func TestWithoutTheFlagAForkOfATrustedSandboxIsRefusedUnlessItAsksForGVisor(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, Timeout: dur(time.Hour)})
	e.restart(t, false, nil)
	before, commits := plain(e), e.eng.Commits()

	_, err := e.m.Fork(ctx, tr.ID, ForkRequest{})
	notPermitted(t, "a fork with no level of its own", err)
	_, err = e.m.Fork(ctx, tr.ID, ForkRequest{Isolation: IsolationTrusted})
	notPermitted(t, "a fork that asks for trusted", err)
	if n := e.eng.Commits() - commits; n != 0 {
		t.Fatalf("the refused forks began %d saves of the sandbox's files", n)
	}
	// Its files can still go to gVisor, which is safe for them.
	f, err := e.m.Fork(ctx, tr.ID, ForkRequest{Isolation: IsolationGVisor})
	if err != nil {
		t.Fatal(err)
	}
	if specOf(t, e, f.Sandboxes[0].ID).Runtime != RuntimeGVisor {
		t.Fatal("the copy under gVisor does not run under gVisor")
	}
	if after := plain(e); !slices.Equal(after, before) {
		t.Fatalf("containers without gVisor: before %v, after %v", before, after)
	}
}

func TestASnapshotKeepsTheLevelOfItsSandbox(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, Timeout: dur(time.Hour)})
	gv := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	ts, err := e.m.Snapshot(ctx, tr.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	gs, err := e.m.Snapshot(ctx, gv.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ts.Isolation != IsolationTrusted || gs.Isolation != IsolationGVisor {
		t.Fatalf("snapshot levels: %q and %q", ts.Isolation, gs.Isolation)
	}
	if got, _ := e.m.GetSnapshot(ts.ID); got.Isolation != IsolationTrusted {
		t.Fatalf("get snapshot: %q", got.Isolation)
	}

	// A trusted sandbox starts from a trusted snapshot; a sandbox under
	// gVisor starts from either.
	if sb := mustCreate(t, e.m, CreateRequest{Snapshot: ts.ID, Isolation: IsolationTrusted}); specOf(t, e, sb.ID).Runtime != "runc" {
		t.Fatal("trusted from a trusted snapshot is not a plain container")
	}
	if sb := mustCreate(t, e.m, CreateRequest{Snapshot: ts.ID}); sb.Isolation != IsolationGVisor || specOf(t, e, sb.ID).Runtime != RuntimeGVisor {
		t.Fatalf("the default from a trusted snapshot: %+v", sb)
	}
	var inv *InvalidError
	if _, err := e.m.Create(ctx, CreateRequest{Snapshot: gs.ID, Isolation: IsolationTrusted}); !errors.As(err, &inv) {
		t.Fatalf("trusted from a gVisor snapshot: err = %v", err)
	}
	// A snapshot from before levels were kept says nothing of where it ran.
	e.m.mu.Lock()
	e.m.snaps[gs.ID].Isolation = ""
	e.m.mu.Unlock()
	if _, err := e.m.Create(ctx, CreateRequest{Snapshot: gs.ID, Isolation: IsolationTrusted}); !errors.As(err, &inv) {
		t.Fatalf("trusted from a snapshot without a level: err = %v", err)
	}

	// The level survives a restart, and without the flag a trusted
	// snapshot still starts a sandbox under gVisor and nothing else.
	e.restart(t, false, nil)
	if got, _ := e.m.GetSnapshot(ts.ID); got.Isolation != IsolationTrusted {
		t.Fatalf("after a restart: %q", got.Isolation)
	}
	before := plain(e)
	_, err = e.m.Create(ctx, CreateRequest{Snapshot: ts.ID, Isolation: IsolationTrusted})
	notPermitted(t, "trusted from a trusted snapshot", err)
	if sb := mustCreate(t, e.m, CreateRequest{Snapshot: ts.ID}); specOf(t, e, sb.ID).Runtime != RuntimeGVisor {
		t.Fatal("the default from a trusted snapshot does not run under gVisor")
	}
	if after := plain(e); !slices.Equal(after, before) {
		t.Fatalf("containers without gVisor: before %v, after %v", before, after)
	}
}

func TestAResetKeepsTheLevelAndNeedsFilesThatTheLevelMayHave(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, Timeout: dur(time.Hour)})
	gv := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	ts, _ := e.m.Snapshot(ctx, tr.ID, nil)
	gs, _ := e.m.Snapshot(ctx, gv.ID, nil)

	was := containerOf(t, e, tr.ID)
	var inv *InvalidError
	if _, err := e.m.Reset(ctx, tr.ID, ResetRequest{Snapshot: gs.ID}); !errors.As(err, &inv) {
		t.Fatalf("a trusted sandbox reset to a gVisor snapshot: err = %v", err)
	}
	if containerOf(t, e, tr.ID) != was {
		t.Fatal("the refused reset changed the sandbox's container")
	}
	sb, err := e.m.Reset(ctx, gv.ID, ResetRequest{Snapshot: ts.ID})
	if err != nil {
		t.Fatal(err)
	}
	if sb.Isolation != IsolationGVisor || specOf(t, e, gv.ID).Runtime != RuntimeGVisor {
		t.Fatalf("a gVisor sandbox reset to a trusted snapshot: %+v", sb)
	}
	sb, err = e.m.Reset(ctx, tr.ID, ResetRequest{Snapshot: ts.ID})
	if err != nil || sb.Isolation != IsolationTrusted || specOf(t, e, tr.ID).Runtime != "runc" {
		t.Fatalf("a trusted sandbox reset to its own snapshot: %+v, %v", sb, err)
	}
}

func TestWithoutTheFlagAResetOfATrustedSandboxIsRefused(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, Timeout: dur(time.Hour)})
	ts, err := e.m.Snapshot(ctx, tr.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A pool of the same files and level waits: a reset takes its
	// container where it can.
	mustPool(t, e, PoolRequest{Snapshot: ts.ID, Isolation: IsolationTrusted, Size: 1})
	e.restart(t, false, nil)
	was, before := containerOf(t, e, tr.ID), plain(e)

	_, err = e.m.Reset(ctx, tr.ID, ResetRequest{Snapshot: ts.ID})
	notPermitted(t, "reset", err)
	if containerOf(t, e, tr.ID) != was || state(t, e.m, tr.ID).State != StateRunning {
		t.Fatal("the refused reset changed the sandbox")
	}
	if after := plain(e); !slices.Equal(after, before) {
		t.Fatalf("containers without gVisor: before %v, after %v", before, after)
	}
}

func TestAResetTakesNoContainerFromAPoolOfAnotherLevel(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, Timeout: dur(time.Hour)})
	ts, _ := e.m.Snapshot(ctx, tr.ID, nil)
	gv := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	trustedPool := mustPool(t, e, PoolRequest{Snapshot: ts.ID, Isolation: IsolationTrusted, Size: 1})
	gvisorPool := mustPool(t, e, PoolRequest{Snapshot: ts.ID, Size: 1})
	waitT, waitG := waitingIDs(e, trustedPool.ID), waitingIDs(e, gvisorPool.ID)
	if len(waitT) != 1 || len(waitG) != 1 {
		t.Fatalf("waiting: %v and %v", waitT, waitG)
	}
	trustedCID, gvisorCID := containerOf(t, e, waitT[0]), containerOf(t, e, waitG[0])

	// Each reset comes while both pools have a sandbox waiting.
	if _, err := e.m.Reset(ctx, tr.ID, ResetRequest{Snapshot: ts.ID}); err != nil {
		t.Fatal(err)
	}
	if got := cidOf(e, tr.ID); got == gvisorCID || specOf(t, e, tr.ID).Runtime != "runc" {
		t.Fatalf("the trusted sandbox got container %s (the gVisor pool's is %s)", got, gvisorCID)
	}
	e.m.FillPools(ctx)
	waitT = waitingIDs(e, trustedPool.ID)
	if len(waitT) != 1 || len(waitingIDs(e, gvisorPool.ID)) != 1 {
		t.Fatalf("the pools did not fill again: %v", waitT)
	}
	trustedCID = containerOf(t, e, waitT[0])
	if _, err := e.m.Reset(ctx, gv.ID, ResetRequest{Snapshot: ts.ID}); err != nil {
		t.Fatal(err)
	}
	if got := cidOf(e, gv.ID); got == trustedCID || specOf(t, e, gv.ID).Runtime != RuntimeGVisor {
		t.Fatalf("the gVisor sandbox got container %s (the trusted pool's is %s)", got, trustedCID)
	}
}

func TestAPoolKeepsSandboxesOfOneLevelAndHandsThemOnlyToThatLevel(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	pool := mustPool(t, e, PoolRequest{Isolation: IsolationTrusted, Size: 1})
	if pool.Isolation != IsolationTrusted || pool.Ready != 1 {
		t.Fatalf("pool: %+v", pool)
	}
	waiting := waitingIDs(e, pool.ID)
	if specOf(t, e, waiting[0]).Runtime != "runc" {
		t.Fatal("the pool's sandbox is not a plain container")
	}
	// A request for the daemon's level is not given the trusted one.
	sb := mustCreate(t, e.m, CreateRequest{})
	if sb.ID == waiting[0] || specOf(t, e, sb.ID).Runtime != RuntimeGVisor {
		t.Fatalf("a default request got %s, the trusted pool holds %s", sb.ID, waiting[0])
	}
	if got := waitingIDs(e, pool.ID); !slices.Equal(got, waiting) {
		t.Fatalf("the trusted pool lost its sandbox: %v", got)
	}
	// A request for trusted is.
	if sb := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted}); sb.ID != waiting[0] || sb.Isolation != IsolationTrusted {
		t.Fatalf("a trusted request got %+v, want %s", sb, waiting[0])
	}
	// And a request for trusted is not given one of the default pool.
	def := mustPool(t, e, PoolRequest{Size: 1})
	if def.ID == pool.ID || def.Isolation != IsolationGVisor {
		t.Fatalf("the default pool: %+v", def)
	}
	dw := waitingIDs(e, def.ID)
	if sb := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted}); sb.ID == dw[0] || specOf(t, e, sb.ID).Runtime != "runc" {
		t.Fatalf("a trusted request got %s from the gVisor pool", sb.ID)
	}
	// A pool of trusted sandboxes does not start from files of gVisor.
	gs, _ := e.m.Snapshot(ctx, sb.ID, nil)
	var inv *InvalidError
	if _, _, err := e.m.SetPool(ctx, PoolRequest{Snapshot: gs.ID, Isolation: IsolationTrusted, Size: 1}); !errors.As(err, &inv) {
		t.Fatalf("a trusted pool of a gVisor snapshot: err = %v", err)
	}
}

func TestWithoutTheFlagATrustedPoolIsEmptiedAndNotFilled(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	pool := mustPool(t, e, PoolRequest{Isolation: IsolationTrusted, Size: 2})
	if pool.Ready != 2 {
		t.Fatalf("ready: %d", pool.Ready)
	}
	e.restart(t, false, nil)
	// A request for the daemon's own level, before the pool's first pass.
	if sb := mustCreate(t, e.m, CreateRequest{}); specOf(t, e, sb.ID).Runtime != RuntimeGVisor {
		t.Fatal("the default request got a container without gVisor")
	}
	e.m.FillPools(ctx)
	if p := plain(e); len(p) != 0 {
		t.Fatalf("containers without gVisor remain: %v", p)
	}
	got, err := e.m.GetPool(pool.ID)
	if err != nil || got.Ready != 0 || got.Isolation != IsolationTrusted || !strings.Contains(got.LastError, "--allow-trusted") {
		t.Fatalf("the pool after the restart: %+v, %v", got, err)
	}
}

func TestWithoutTheFlagASuspendedTrustedSandboxStaysSuspended(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, SuspendAfter: dur(time.Minute), Timeout: dur(time.Hour)})
	e.clock.Advance(time.Minute)
	if got := e.m.Reclaim(ctx); len(got) != 1 {
		t.Fatalf("suspended %v", got)
	}
	e.restart(t, false, nil)
	_, err := e.m.Run(ctx, tr.ID, guest.RunSpec{Cmd: "true"}, nil, 10)
	notPermitted(t, "a wake", err)
	if got := state(t, e.m, tr.ID); got.State != StateSuspended || got.Isolation != IsolationTrusted {
		t.Fatalf("after the refused wake: %+v", got)
	}
	if len(e.eng.Containers()) != 0 || snapshotImageCount(e) != 1 {
		t.Fatalf("containers %d, saved files %d", len(e.eng.Containers()), snapshotImageCount(e))
	}
	// With the flag back it comes back as what it is.
	e.restart(t, true, nil)
	say(t, e.m, tr.ID, "true")
	if specOf(t, e, tr.ID).Runtime != "runc" {
		t.Fatal("the woken sandbox is not a plain container")
	}
}

func TestWithoutTheFlagARunningTrustedSandboxIsNotSuspended(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, SuspendAfter: dur(time.Minute), Timeout: dur(time.Hour)})
	e.restart(t, false, nil)
	e.clock.Advance(2 * time.Minute)
	if got := e.m.Reclaim(ctx); len(got) != 0 {
		t.Fatalf("suspended %v: it could not come back", got)
	}
	if state(t, e.m, tr.ID).State != StateRunning {
		t.Fatal("the sandbox does not run")
	}
}

func TestARestartWithoutTheFlagKeepsTrustedSandboxesAndSaysSo(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	tr := mustCreate(t, e.m, CreateRequest{Isolation: IsolationTrusted, Timeout: dur(time.Hour)})
	was := containerOf(t, e, tr.ID)
	var log bytes.Buffer
	e.restart(t, false, &log)
	if !strings.Contains(log.String(), "trusted sandboxes from before remain") || !strings.Contains(log.String(), tr.ID) {
		t.Fatalf("the daemon did not say so: %s", log.String())
	}
	got := state(t, e.m, tr.ID)
	if got.Isolation != IsolationTrusted || got.State != StateRunning || containerOf(t, e, tr.ID) != was {
		t.Fatalf("after the restart: %+v", got)
	}
	// Its own container still runs its commands, and it can be killed.
	say(t, e.m, tr.ID, "true")
	if err := e.m.Kill(ctx, tr.ID); err != nil {
		t.Fatal(err)
	}
	if p := plain(e); len(p) != 0 {
		t.Fatalf("containers without gVisor remain: %v", p)
	}
}
