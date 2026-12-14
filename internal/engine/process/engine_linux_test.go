//go:build linux && (amd64 || arm64)

package process

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"boxfork/internal/engine"
	"boxfork/internal/gpu"
	"boxfork/internal/guest"
	"boxfork/internal/guestbin"
	"boxfork/internal/kerneltest"
)

// The process isolation mode makes no containers, so it has no trusted
// level, a plain container: the engine says so, with the reason, whatever
// the daemon was started with.
func TestTheProcessModeHasNoTrustedLevel(t *testing.T) {
	var e engine.Engine = &Engine{}
	no, ok := e.(engine.NoTrusted)
	if !ok {
		t.Fatal("the engine of the process isolation mode does not say that it has no trusted level")
	}
	if why := no.NoTrusted(); !strings.Contains(why, "process isolation mode") || !strings.Contains(why, "Leave isolation out") {
		t.Fatalf("the reason: %q", why)
	}
}

// A second name for a snapshot's files is a copy of its folder: the files
// are the same, and either can be deleted without the other.
func TestATagOfASnapshotIsACopyOfItsFiles(t *testing.T) {
	// The copy keeps the owner of each file, and only root may give a file
	// to a different user.
	if uid := os.Geteuid(); uid != 0 {
		kerneltest.Absent(t, "a copy of a snapshot's files keeps their owners, so this test needs to be root; it runs as user %d", uid)
	}
	e := &Engine{root: root(t.TempDir())}
	src := e.root.imagePath(SnapshotPrefix + "disk")
	if err := os.MkdirAll(filepath.Join(src, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "work", "mark"), []byte("saved"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := e.Tag(ctx, SnapshotPrefix+"disk", SnapshotPrefix+"copy"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(src, "work", "mark")); err != nil || string(got) != "saved" {
		t.Fatalf("the files under the first name hold %q, %v", got, err)
	}
	if err := e.RemoveImage(ctx, SnapshotPrefix+"disk"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(e.root.imagePath(SnapshotPrefix+"copy"), "work", "mark"))
	if err != nil || string(got) != "saved" {
		t.Fatalf("the copy holds %q, %v", got, err)
	}
	if err := e.Tag(ctx, SnapshotPrefix+"gone", SnapshotPrefix+"x"); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("a tag of files that are not there: %v", err)
	}
}

// These tests run the engine against the real machine: a real user a
// sandbox, a real folder, real processes. There is no other way to show
// what the mode is for, because what keeps two sandboxes apart is the
// kernel's doing and not this engine's.
//
// Each test says what is missing where it cannot run, so a run on a machine
// that is not root, has no Landlock or takes no seccomp filter says so
// instead of passing quietly. Each test takes away everything it made: no
// sandbox folder, no user in the machine's lists and no process of a
// sandbox outlives it.

// theImage stands for the container the daemon runs in, which is the one
// image a sandbox of this engine may name.
const theImage = "boxfork-test-image:1"

// answerWait is how long anything in these tests has to answer. Every wait
// is bounded: a sandbox that answers nothing fails a test instead of
// holding the run up.
const answerWait = 30 * time.Second

// TestASandboxIsMadeStartedUsedSavedAndTakenAwayAgain is the whole life of
// a sandbox through the engine interface the rest of the daemon uses.
func TestASandboxIsMadeStartedUsedSavedAndTakenAwayAgain(t *testing.T) {
	e := newEngine(t)
	// Everything below is asked of the engine through the interface the
	// rest of the daemon has of it, and nothing else.
	var _ engine.Engine = e
	ctx := context.Background()

	info, err := e.Info(ctx)
	if err != nil {
		t.Fatalf("asking the engine about itself: %v", err)
	}
	if info.Product != Product || info.DefaultRuntime != Runtime {
		t.Errorf("the engine calls itself %q running %q, want %q and %q", info.Product, info.DefaultRuntime, Product, Runtime)
	}

	id := createSandbox(t, e, "boxfork-sbx_life")
	b := boxOf(t, e, id)
	if st, err := os.Stat(b.Dir); err != nil || !st.IsDir() {
		t.Fatalf("the sandbox has no folder of its own at %s: %v", b.Dir, err)
	}
	if !inPasswd(t, b.User) {
		t.Errorf("the sandbox's user %s is not in the machine's list of users, so a program that asks who it is gets no answer", b.User)
	}

	startSandbox(t, e, id)
	// Said by the kernel, not by the engine: everything that keeps one
	// sandbox from another rests on this one step.
	if uid, err := guest.ConfinedAs(b.PID); err != nil || uid != b.UID {
		t.Fatalf("the sandbox's first process runs as user %d (%v), want the sandbox's own user %d", uid, err, b.UID)
	}

	c, err := e.Inspect(ctx, id)
	if err != nil {
		t.Fatalf("looking at the sandbox: %v", err)
	}
	if !c.Running || c.Paused {
		t.Errorf("the started sandbox is reported as running=%v paused=%v", c.Running, c.Paused)
	}
	if c.ID != id || c.Runtime != Runtime {
		t.Errorf("the sandbox came back as %s running %q, want %s running %q", c.ID, c.Runtime, id, Runtime)
	}

	// That the helper answers is the proof that the launcher applied the
	// confinement and then ran what it was given: the launcher execs nothing
	// when a step of it fails.
	if got := execLine(t, e, id, guest.Path, "version"); got != guest.Version {
		t.Errorf("`guest version` in the sandbox answered %q, want %q", got, guest.Version)
	}

	found, err := e.List(ctx, "boxfork=1")
	if err != nil {
		t.Fatalf("listing the sandboxes: %v", err)
	}
	if len(found) != 1 || found[0].ID != id {
		t.Errorf("the sandboxes carrying the label are %v, want the one sandbox %s", ids(found), id)
	}
	if other, err := e.List(ctx, "boxfork=2"); err != nil || len(other) != 0 {
		t.Errorf("%d sandboxes came back for a label none of them carries: %v", len(other), err)
	}

	if err := e.Pause(ctx, id); err != nil {
		t.Fatalf("holding the sandbox still: %v", err)
	}
	if c, err := e.Inspect(ctx, id); err != nil || !c.Paused || !c.Running {
		t.Errorf("the held sandbox is reported as running=%v paused=%v (%v)", c.Running, c.Paused, err)
	}
	// Nothing runs in a sandbox that was stopped: its processes could not
	// answer.
	if _, err := e.Exec(ctx, id, engine.ExecSpec{Argv: []string{guest.Path, "version"}}); err == nil {
		t.Error("a command was started in a sandbox that was held still")
	}
	if err := e.Unpause(ctx, id); err != nil {
		t.Fatalf("letting the sandbox carry on: %v", err)
	}
	if c, err := e.Inspect(ctx, id); err != nil || c.Paused || !c.Running {
		t.Errorf("the sandbox that carried on is reported as running=%v paused=%v (%v)", c.Running, c.Paused, err)
	}
	if got := execLine(t, e, id, guest.Path, "version"); got != guest.Version {
		t.Errorf("after it carried on the sandbox answered %q, want %q", got, guest.Version)
	}

	// A snapshot is a copy of the sandbox's folder, and a sandbox made from
	// it starts with those files.
	const kept = "kept-by-the-snapshot"
	if err := os.WriteFile(filepath.Join(b.Dir, kept), []byte("work"), 0o600); err != nil {
		t.Fatal(err)
	}
	const snapshot = "boxfork-snapshot:life"
	if err := e.Commit(ctx, id, snapshot); err != nil {
		t.Fatalf("saving the sandbox's files: %v", err)
	}
	if c, err := e.Inspect(ctx, id); err != nil || !c.Running || c.Paused {
		t.Errorf("after its files were saved the sandbox is running=%v paused=%v (%v)", c.Running, c.Paused, err)
	}
	again := createSandbox(t, e, "boxfork-sbx_from_snapshot", withImage(snapshot))
	from := boxOf(t, e, again)
	data, err := os.ReadFile(filepath.Join(from.Dir, kept))
	if err != nil || string(data) != "work" {
		t.Errorf("the sandbox made from the snapshot has %q at %s (%v), want the file the first one wrote", data, kept, err)
	}
	if st, err := os.Stat(filepath.Join(from.Dir, kept)); err == nil {
		if uid := int(st.Sys().(*syscall.Stat_t).Uid); uid != from.UID {
			t.Errorf("the file from the snapshot belongs to user %d, want the new sandbox's own user %d", uid, from.UID)
		}
	}
	if err := e.Remove(ctx, again); err != nil {
		t.Fatalf("taking away the sandbox made from the snapshot: %v", err)
	}

	if err := e.Kill(ctx, id); err != nil {
		t.Fatalf("ending the sandbox's processes: %v", err)
	}
	if c, err := e.Inspect(ctx, id); err != nil || c.Running {
		t.Errorf("the killed sandbox is reported as running=%v (%v)", c.Running, err)
	}
	// Nothing of the sandbox runs on. The user is free again once the last
	// of its processes has been collected, which is what lets a later
	// sandbox be given that user, so it is waited for and not read once.
	deadline := time.Now().Add(answerWait)
	for {
		busy, err := userBusy(b.UID)
		if err != nil {
			t.Fatalf("asking whether user %d still has a process: %v", b.UID, err)
		}
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s after the sandbox was killed, user %d still has %s", answerWait, b.UID, procsReport(b.UID))
		}
		<-tick()
	}

	if err := e.Remove(ctx, id); err != nil {
		t.Fatalf("taking the sandbox away: %v", err)
	}
	if _, err := os.Stat(b.Dir); !os.IsNotExist(err) {
		t.Errorf("the folder of the sandbox that was taken away is still at %s (%v)", b.Dir, err)
	}
	if inPasswd(t, b.User) {
		t.Errorf("the user %s of the sandbox that was taken away is still in the machine's list of users", b.User)
	}
	if _, err := e.Inspect(ctx, id); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("the sandbox that was taken away is still known to the engine: %v", err)
	}
	// Taking away what is not there is done, as it is for a container.
	if err := e.Remove(ctx, id); err != nil {
		t.Errorf("taking the sandbox away a second time: %v", err)
	}
}

// TestTwoSandboxesGetAUserAndARangeOfPortsOfTheirOwn is what keeps one
// sandbox's work out of the next one's: no two of them share the user whose
// files and signals they are, and no two of them share a port.
func TestTwoSandboxesGetAUserAndARangeOfPortsOfTheirOwn(t *testing.T) {
	e := newEngine(t)
	one := boxOf(t, e, createSandbox(t, e, "boxfork-sbx_one"))
	two := boxOf(t, e, createSandbox(t, e, "boxfork-sbx_two"))

	if one.UID == two.UID {
		t.Errorf("both sandboxes run as user %d", one.UID)
	}
	if one.GID == two.GID {
		t.Errorf("both sandboxes run in group %d", one.GID)
	}
	if one.User == two.User {
		t.Errorf("both sandboxes are called %s in the machine's list of users", one.User)
	}
	if one.Dir == two.Dir {
		t.Errorf("both sandboxes have their folder at %s", one.Dir)
	}
	for _, b := range []*Box{one, two} {
		if !inPasswd(t, b.User) {
			t.Errorf("the user %s of sandbox %s is not in the machine's list of users", b.User, b.Name)
		}
		if b.UID < lowUID {
			t.Errorf("sandbox %s was given user %d, which is one of the machine's own", b.Name, b.UID)
		}
	}
	if one.PortLo <= two.PortHi && two.PortLo <= one.PortHi {
		t.Fatalf("the ports of the two sandboxes overlap: %d to %d and %d to %d", one.PortLo, one.PortHi, two.PortLo, two.PortHi)
	}
	// And each is told only its own, so a server of one cannot take a port
	// of the other.
	for _, b := range []*Box{one, two} {
		spec := b.confine(nil, false)
		if len(spec.Bind) != 1 || spec.Bind[0].Lo != b.PortLo || spec.Bind[0].Hi != b.PortHi {
			t.Errorf("sandbox %s may listen on %v, want %d to %d", b.Name, spec.Bind, b.PortLo, b.PortHi)
		}
		if spec.UID != b.UID {
			t.Errorf("sandbox %s is confined as user %d, want %d", b.Name, spec.UID, b.UID)
		}
	}
}

// TestARestartedDaemonFindsItsSandboxesAgain is what the records on disk
// are for. A daemon that was restarted is a new engine on the same folder,
// and the sandboxes of the one before it are still running.
func TestARestartedDaemonFindsItsSandboxesAgain(t *testing.T) {
	needsThisKernel(t)
	ctx := context.Background()
	dir := t.TempDir()

	first := engineAt(t, dir)
	id := createSandbox(t, first, "boxfork-sbx_restart")
	startSandbox(t, first, id)
	b := boxOf(t, first, id)
	// The daemon is gone. Its sandboxes keep running: they are in a session
	// of their own and have no tie to its life.
	first.Close()

	second := engineAt(t, dir)
	c, err := second.Inspect(ctx, id)
	if err != nil {
		t.Fatalf("the restarted daemon does not know sandbox %s: %v", id, err)
	}
	if c.ID != id {
		t.Errorf("the sandbox came back as %s, want the same identifier %s", c.ID, id)
	}
	if !c.Running {
		t.Fatalf("the restarted daemon reports the sandbox as not running, and its first process %d is %s", b.PID, stateOf(b.PID))
	}
	if again := boxOf(t, second, id); again.UID != b.UID || again.PID != b.PID || again.Dir != b.Dir {
		t.Errorf("the restarted daemon reads user %d, process %d and folder %s, want %d, %d and %s", again.UID, again.PID, again.Dir, b.UID, b.PID, b.Dir)
	}
	if got := execLine(t, second, id, guest.Path, "version"); got != guest.Version {
		t.Errorf("a command in the sandbox of the earlier daemon answered %q, want %q", got, guest.Version)
	}

	// Its first process is ended from outside, as it would be by the
	// machine running out of memory.
	if err := syscall.Kill(b.PID, syscall.SIGKILL); err != nil {
		t.Fatalf("ending the sandbox's first process: %v", err)
	}
	second.Close()

	third := engineAt(t, dir)
	waitFor(t, "the sandbox whose first process was ended to be reported as no longer running", func() bool {
		c, err := third.Inspect(ctx, id)
		return err == nil && !c.Running
	})
	if err := third.Remove(ctx, id); err != nil {
		t.Fatalf("taking away the sandbox that is no longer running: %v", err)
	}
	if _, err := os.Stat(b.Dir); !os.IsNotExist(err) {
		t.Errorf("the folder of the sandbox that was taken away is still at %s (%v)", b.Dir, err)
	}
	if inPasswd(t, b.User) {
		t.Errorf("the user %s of the sandbox that was taken away is still in the machine's list of users", b.User)
	}
}

// TestAUserIsNotGivenAgainWhileAProcessOfItMayStillRun is the one thing a
// user may never be reused for. A process of the sandbox before would be
// handed the new sandbox's files and signals, so the machine itself is
// asked and not only the records.
func TestAUserIsNotGivenAgainWhileAProcessOfItMayStillRun(t *testing.T) {
	e := newEngine(t)
	id := createSandbox(t, e, "boxfork-sbx_holding")
	startSandbox(t, e, id)
	holding := boxOf(t, e, id)

	// Its record is lost while its processes run on, which is what a folder
	// that was wiped under the daemon looks like.
	e.mu.Lock()
	delete(e.boxes, holding.ID)
	e.mu.Unlock()
	if err := e.root.forget(holding.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		e.killAll(holding.UID, answerWait)
		os.RemoveAll(holding.Dir)
		delUser(holding.User)
	})
	if busy, err := userBusy(holding.UID); err != nil || !busy {
		t.Fatalf("user %d has no process of this machine (%v), so the test shows nothing", holding.UID, err)
	}

	next := boxOf(t, e, createSandbox(t, e, "boxfork-sbx_next"))
	if next.UID == holding.UID {
		t.Fatalf("user %d was given to a second sandbox while process %d of the first still runs as it", next.UID, holding.PID)
	}
}

// TestNoSandboxRunsAsAnAccountOfTheMachine puts accounts in the machine's
// own lists at the first users the engine gives out, as an image does that
// keeps an account there, and makes a sandbox: it runs as a user of its
// own, and a program in it that asks who it is gets the sandbox's name.
// The first rented container that ran the mode had ubuntu with user 1000,
// where the engine started, and its first sandbox ran as ubuntu.
func TestNoSandboxRunsAsAnAccountOfTheMachine(t *testing.T) {
	e := newEngine(t)
	user, group := e.uidLo, e.uidLo+1
	if err := appendLine("/etc/passwd", "boxfork-test-image:", fmt.Sprintf("boxfork-test-image:x:%d:%d::/nonexistent:/usr/sbin/nologin\n", user, user)); err != nil {
		t.Fatal(err)
	}
	if err := appendLine("/etc/group", "boxfork-test-group:", fmt.Sprintf("boxfork-test-group:x:%d:\n", group)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		appendLine("/etc/passwd", "boxfork-test-image:", "")
		appendLine("/etc/group", "boxfork-test-group:", "")
	})

	id := createSandbox(t, e, "boxfork-sbx_account")
	b := boxOf(t, e, id)
	if b.UID == user || b.GID == user || b.UID == group || b.GID == group {
		t.Fatalf("the sandbox runs as user %d and group %d, and the machine's account boxfork-test-image has user %d and boxfork-test-group has group %d", b.UID, b.GID, user, group)
	}
	startSandbox(t, e, id)
	if got := execLine(t, e, id, "/usr/bin/id", "-un"); got != b.User {
		t.Errorf("a program in the sandbox is told it is %q, want the sandbox's own %q", got, b.User)
	}
}

// TestASandboxOpensTheDeviceFileOfItsGPUAndNoOther is the kernel holding a
// sandbox to the GPUs it was given. A character device cannot be made in
// the container these tests run in, so the device files are plain files
// that every user may write, in a stand-in /dev that the engine reads in
// place of the machine's, as a rented container's NVIDIA files are open to
// every user: only Landlock keeps a sandbox from them. A sandbox given a
// GPU opens its file and the control file to read and write; a sandbox
// given none opens neither, not even to read; and neither opens the file
// of a GPU it was not given. A GPU whose file is not there is refused.
func TestASandboxOpensTheDeviceFileOfItsGPUAndNoOther(t *testing.T) {
	e := newEngine(t)
	top := t.TempDir()
	dev := filepath.Join(top, "dev")
	proc := filepath.Join(top, "proc", "driver", "nvidia")
	for minor, uuid := range []string{gpuA, gpuB, gpuC} {
		write(t, filepath.Join(proc, "gpus", fmt.Sprintf("0000:0%d:00.0", minor+1), "information"), fmt.Sprintf("GPU UUID: \t %s\nDevice Minor: \t %d\n", uuid, minor))
	}
	for _, name := range []string{"nvidiactl", "nvidia-uvm", "nvidia0", "nvidia1", "other"} {
		write(t, filepath.Join(dev, name), "")
		if err := os.Chmod(filepath.Join(dev, name), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	// The way to it is open to every user, as /dev is.
	for _, dir := range []string{filepath.Dir(top), top, dev} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	was := machineGPUFiles
	machineGPUFiles = gpuFiles{dev: dev, proc: proc}
	t.Cleanup(func() { machineGPUFiles = was })

	withGPU := func(uuids ...string) func(*engine.CreateSpec) {
		return func(spec *engine.CreateSpec) {
			spec.GPU = &engine.GPURequest{Driver: "nvidia", DeviceIDs: uuids}
		}
	}
	given := createSandbox(t, e, "boxfork-sbx_gpu", withGPU(gpuA))
	none := createSandbox(t, e, "boxfork-sbx_nogpu")
	startSandbox(t, e, given)
	startSandbox(t, e, none)

	// open says what a shell in a sandbox is told when it opens a file to
	// read (<) or to read and write (<>).
	open := func(id, how, file string) string {
		return execLine(t, e, id, "/bin/sh", "-c", `( eval "exec 3$1\"\$2\"" ) 2>&1 && echo opened`, "sh", how, filepath.Join(dev, file))
	}
	for _, c := range []struct {
		who, id, how, file string
		opens              bool
	}{
		{"the sandbox given the GPU", given, "<>", "nvidia0", true},
		{"the sandbox given the GPU", given, "<>", "nvidiactl", true},
		{"the sandbox given the GPU", given, "<>", "nvidia-uvm", true},
		{"the sandbox given the GPU", given, "<", "nvidia1", false},
		{"the sandbox given the GPU", given, "<>", "nvidia1", false},
		{"the sandbox given no GPU", none, "<>", "nvidia0", false},
		{"the sandbox given no GPU", none, "<", "nvidia0", false},
		{"the sandbox given no GPU", none, "<", "nvidiactl", false},
		{"the sandbox given no GPU", none, "<>", "nvidiactl", false},
		{"the sandbox given no GPU", none, "<", "other", true},
	} {
		got := open(c.id, c.how, c.file)
		switch {
		case c.opens && got != "opened":
			t.Errorf("%s cannot open %s with %s: %q", c.who, c.file, c.how, got)
		case !c.opens && !strings.Contains(got, "Permission denied"):
			t.Errorf("%s opens %s with %s, or is refused for another reason: %q", c.who, c.file, c.how, got)
		}
	}
	if got := execLine(t, e, given, "/bin/sh", "-c", `echo "$CUDA_VISIBLE_DEVICES $NVIDIA_VISIBLE_DEVICES"`); got != gpuA+" "+gpuA {
		t.Errorf("the sandbox given the GPU is told %q of its GPUs", got)
	}

	before := len(sandboxIDs(e))
	_, err := e.Create(context.Background(), engine.CreateSpec{Name: "boxfork-sbx_nofile", Image: theImage, GPU: &engine.GPURequest{Driver: "nvidia", DeviceIDs: []string{gpuC}}})
	var noGPU *gpu.ErrUnavailable
	if !errors.As(err, &noGPU) || !strings.Contains(err.Error(), filepath.Join(dev, "nvidia2")) {
		t.Errorf("a sandbox was asked for a GPU whose device file is not there, and the answer was %v, not a refusal of the GPU that names the file", err)
	}
	if after := len(sandboxIDs(e)); after != before {
		t.Errorf("the refused create left a sandbox: %d before, %d after", before, after)
	}
}

// TestTheEngineRefusesWhatItCannotConfine is the other half of the mode:
// what it will not do, and whether it says why. Everything of a sandbox
// goes through the launcher, so anything that would go around it is
// refused.
func TestTheEngineRefusesWhatItCannotConfine(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	id := createSandbox(t, e, "boxfork-sbx_refuse")
	startSandbox(t, e, id)

	// Only the sandbox helper is taken, and only at the path the daemon
	// knows it by: a sandbox's own files go in through the helper.
	before := read(t, "/etc/passwd")
	err := e.CopyIn(ctx, id, []engine.File{{Path: "/etc/passwd", Mode: 0o644, Data: []byte("boxfork-was-here\n")}})
	if err == nil {
		t.Fatal("a file that is not the sandbox helper was written to the machine")
	}
	if !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("writing another file came back as %v, want something a client is told it cannot have", err)
	}
	if !strings.Contains(err.Error(), guest.Path) {
		t.Errorf("the refusal does not say which file is taken: %v", err)
	}
	if read(t, "/etc/passwd") != before {
		t.Error("the machine's list of users was written by a CopyIn that was refused")
	}

	// One image, which is the container the daemon runs in.
	if _, err := e.LocalImage(ctx, theImage); err != nil {
		t.Errorf("the one image a sandbox may name was refused: %v", err)
	}
	_, err = e.LocalImage(ctx, "alpine:3.21")
	if err == nil {
		t.Fatal("an image that is not the container the daemon runs in was accepted")
	}
	if !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("another image came back as %v, want something a client is told it cannot have", err)
	}
	if !strings.Contains(err.Error(), theImage) {
		t.Errorf("the refusal does not say which image a sandbox may name: %v", err)
	}
	// Not as an image to look for: there is nothing to fetch.
	if errors.Is(err, engine.ErrNotFound) {
		t.Errorf("another image was reported as one that could be fetched: %v", err)
	}

	// Every process of a sandbox runs as the sandbox's own user.
	_, err = e.Exec(ctx, id, engine.ExecSpec{Argv: []string{guest.Path, "version"}, User: "root"})
	if err == nil {
		t.Fatal("a command in the sandbox was started as another user")
	}
	if !errors.Is(err, engine.ErrUnsupported) || !strings.Contains(err.Error(), "root") {
		t.Errorf("asking for another user came back as %v, want a refusal that names the user", err)
	}

	// A process needs a program. A name without a slash is looked for on
	// the PATH of the sandbox, so only no name at all is refused here;
	// TestASessionFindsItsProgramAndStartsInItsDirectory has the look-up.
	for _, argv := range [][]string{nil, {""}} {
		stream, err := e.Exec(ctx, id, engine.ExecSpec{Argv: argv})
		if err == nil {
			stream.Close()
			t.Errorf("%v was started in the sandbox, and it names no program", argv)
			continue
		}
		if !errors.Is(err, engine.ErrUnsupported) {
			t.Errorf("starting %v came back as %v, want something a client is told it cannot have", argv, err)
		}
		if !strings.Contains(err.Error(), "needs a program") {
			t.Errorf("the refusal of %v does not say that a process needs a program: %v", argv, err)
		}
	}

	// Two questions the engine answers itself, because the helper would
	// answer them for the whole container and not for the sandbox.
	if got := execLine(t, e, id, guest.Path, "procs"); got != "0" {
		t.Errorf("`guest procs` in the sandbox answered %q, want 0: the sandbox has nothing but its first process", got)
	}
	if got := execLine(t, e, id, guest.Path, "own"); got != guest.OwnKept {
		t.Errorf("`guest own` in the sandbox answered %q, want %q: a volume of this mode is a folder of the machine", got, guest.OwnKept)
	}

	// A program that is not the helper runs, and it runs as the sandbox's
	// own user: whatever is started goes through the launcher, so which
	// program it is is not the engine's business.
	b := boxOf(t, e, id)
	if got := execLine(t, e, id, "/usr/bin/id", "-u"); got != strconv.Itoa(b.UID) {
		t.Errorf("a program of the sandbox says it runs as user %q, want the sandbox's own user %d", got, b.UID)
	}
}

// TestASandboxWithItsNetworkOffNeedsAKernelThatGovernsPorts is where the
// mode depends on the kernel it runs on. What keeps a sandbox off the
// network is Landlock refusing every TCP connect and every port but its
// own, and a kernel that holds nothing to those rules cannot do it at all.
func TestASandboxWithItsNetworkOffNeedsAKernelThatGovernsPorts(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	facts := e.Facts()
	id, err := e.Create(ctx, engine.CreateSpec{Name: "boxfork-sbx_nonet", Image: theImage, Network: "none"})
	if facts.Ports {
		if err != nil {
			t.Fatalf("a sandbox with its network off was refused on a kernel whose Landlock governs ports (ABI %d): %v", facts.LandlockABI, err)
		}
		b := boxOf(t, e, id)
		if b.Network {
			t.Error("a sandbox that asked for no network has one")
		}
		spec := b.confine(nil, false)
		if spec.AnyPort || len(spec.Connect) != 0 || spec.Network {
			t.Errorf("a sandbox with no network may connect to %v (any port: %v, network: %v), want no port at all", spec.Connect, spec.AnyPort, spec.Network)
		}
		// A server of the sandbox on a port of its own range: the port
		// bridge reaches it, and the sandbox's own programs do not, because
		// a rule for that port would be a rule for it on every host.
		startSandbox(t, e, id)
		port := strconv.Itoa(b.PortLo)
		server, err := e.Exec(ctx, id, engine.ExecSpec{Argv: []string{guest.Path, "listen", port}})
		if err != nil {
			t.Fatalf("starting a server in the sandbox: %v", err)
		}
		defer server.Close()
		if got := firstLine(t, server); got != "OK" {
			t.Fatalf("the server of the sandbox could not listen on port %s of its own range: %s", port, got)
		}
		if got := execLine(t, e, id, guest.Path, "bridge", port); got != guest.BridgeOK {
			t.Errorf("the port bridge of a sandbox with no network does not reach port %s of its own range: %s", port, got)
		}
		if got := execLine(t, e, id, guest.Path, "dial", port); !strings.Contains(got, "permission denied") {
			t.Errorf("a program of a sandbox with no network connected to port %s, which a rule would let it reach on every host: %s", port, got)
		}
	} else {
		if err == nil {
			t.Fatalf("a sandbox with its network off was made on a kernel that holds nothing to a Landlock ruleset for ports (%s), so nothing keeps it off the network", facts.PortsWhy)
		}
		if !errors.Is(err, engine.ErrUnsupported) {
			t.Errorf("the refusal came back as %v, want something a client is told it cannot have", err)
		}
		if !strings.Contains(err.Error(), "Landlock") {
			t.Errorf("the refusal does not say what the kernel is missing: %v", err)
		}
	}
	// With its network on a sandbox is made on either kind of kernel: it is
	// on the container's own network, as every sandbox of this mode is.
	with := boxOf(t, e, createSandbox(t, e, "boxfork-sbx_net"))
	if !with.Network {
		t.Error("a sandbox that asked for a network has none")
	}
	if !with.confine(nil, false).AnyPort {
		t.Error("a sandbox with a network is held to a range of ports it may connect to")
	}
}

// TestASnapshotWhileCommandsStartHoldsEveryOneStill takes snapshots of a
// sandbox over and over while commands start in it and the daemon asks
// about it. A command is either refused while the files are being saved or
// runs; the sandbox is never left stopped; and under the race detector no
// field of the box is read while another goroutine writes it.
func TestASnapshotWhileCommandsStartHoldsEveryOneStill(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	id := createSandbox(t, e, "boxfork-sbx_saverace")
	startSandbox(t, e, id)
	b := boxOf(t, e, id)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var ran, refused atomic.Int64
	var wrong atomic.Value
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				stream, err := e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"/bin/sh", "-c", "echo x >>log"}})
				if err != nil {
					if strings.Contains(err.Error(), "files are being saved") {
						refused.Add(1)
					} else {
						wrong.Store("a command was refused for another reason: " + err.Error())
					}
					continue
				}
				if code, err := stream.Wait(ctx); err != nil || code != 0 {
					wrong.Store(fmt.Sprintf("a command ended with %d (%v)", code, err))
				}
				stream.Close()
				ran.Add(1)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := e.Inspect(ctx, id); err != nil {
				wrong.Store("looking at the sandbox: " + err.Error())
			}
			if _, err := e.List(ctx, "boxfork=1"); err != nil {
				wrong.Store("listing the sandboxes: " + err.Error())
			}
		}
	}()
	snaps := 0
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); snaps++ {
		ref := fmt.Sprintf("%ssaverace-%d", SnapshotPrefix, snaps)
		if err := e.Commit(ctx, id, ref); err != nil {
			t.Fatalf("snapshot %d: %v", snaps, err)
		}
		e.RemoveImage(ctx, ref)
	}
	close(stop)
	wg.Wait()
	t.Logf("%d snapshots; %d commands ran and %d were refused while the files were being saved", snaps, ran.Load(), refused.Load())
	if w := wrong.Load(); w != nil {
		t.Error(w)
	}
	if ran.Load() == 0 || refused.Load() == 0 {
		t.Fatalf("%d commands ran and %d were refused; both have to happen for this to prove anything", ran.Load(), refused.Load())
	}
	if got := procState(b.now().pid); got == "T" {
		t.Fatal("the sandbox's first process is still stopped after the last snapshot")
	}
	if got := execLine(t, e, id, guest.Path, "version"); got != guest.Version {
		t.Errorf("a command after the snapshots answered %q", got)
	}
}

// TestAKillWhileCommandsStartTakesNoExitStatusAway is a reset's moment: it
// ends every process of the sandbox while new commands are being started
// and waited for, and the collector of strays runs as well. Each command
// must be told how it really ended, its own status or the signal that
// killed it, and never that its status was lost: a wait for a process this
// program started, made anywhere but where it was started, takes that
// answer away.
func TestAKillWhileCommandsStartTakesNoExitStatusAway(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	id := createSandbox(t, e, "boxfork-sbx_killrace")
	startSandbox(t, e, id)

	var (
		mu                      sync.Mutex
		finished, killed, other int
		lost                    []string
	)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				stream, err := e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"/bin/sh", "-c", "exit 42"}})
				if err != nil {
					// Between a kill and the next start the sandbox takes no
					// command, which is not what this is about.
					continue
				}
				code, err := stream.Wait(ctx)
				stream.Close()
				mu.Lock()
				switch {
				case err != nil:
					lost = append(lost, err.Error())
				case code == 42:
					finished++
				case code == 128+int(syscall.SIGKILL):
					killed++
				default:
					other++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				reapStrays()
			}
		}
	}()
	deadline := time.Now().Add(15 * time.Second)
	rounds := 0
	for ; time.Now().Before(deadline); rounds++ {
		if err := e.Kill(ctx, id); err != nil {
			t.Fatalf("round %d: ending the processes of the sandbox: %v", rounds, err)
		}
		if err := e.Start(ctx, id); err != nil {
			t.Fatalf("round %d: starting the sandbox again: %v", rounds, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(stop)
	wg.Wait()
	t.Logf("%d kills; %d commands finished, %d were killed, %d ended otherwise, %d lost their status", rounds, finished, killed, other, len(lost))
	if len(lost) > 0 {
		t.Errorf("%d commands were told their exit status was lost, the first: %s", len(lost), lost[0])
	}
	if other > 0 {
		t.Errorf("%d commands ended with a status that is neither their own nor the kill's", other)
	}
	if finished == 0 || killed == 0 {
		t.Fatalf("the commands finished %d times and were killed %d times; both have to happen for this to prove anything", finished, killed)
	}
}

// TestASnapshotWhoseFilesAreGoneIsNotFound is what lets the daemon drop
// such a snapshot at its start, and tell a client that a sandbox made from
// it cannot come back, instead of telling it to change the image of its
// container. An image that is not a snapshot is still refused as one this
// mode cannot take. It needs no root: it asks the engine's folder alone.
func TestASnapshotWhoseFilesAreGoneIsNotFound(t *testing.T) {
	e := &Engine{cfg: Config{Image: theImage}, root: root(t.TempDir())}
	ctx := context.Background()
	kept := SnapshotPrefix + "kept"
	if err := os.MkdirAll(e.root.imagePath(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.LocalImage(ctx, kept); err != nil {
		t.Fatalf("a snapshot whose files are here: %v", err)
	}
	_, err := e.LocalImage(ctx, SnapshotPrefix+"gone")
	if !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("a snapshot whose files are gone answered %v, want something that is not found", err)
	}
	if errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("a snapshot whose files are gone is answered as an image this mode cannot take: %v", err)
	}
	if _, err := e.LocalImage(ctx, "ubuntu:24.04"); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("an image that is not this container answered %v, want one this mode cannot take", err)
	}
	if _, err := e.LocalImage(ctx, theImage); err != nil {
		t.Errorf("the container the daemon runs in: %v", err)
	}
}

// TestADaemonKilledInTheMiddleOfASnapshotLeavesNoSandboxStopped is the
// state a daemon leaves when it is killed between the stop and the continue
// of a snapshot: the sandbox's processes stopped, and its record not
// paused. The next daemon lets it carry on, and keeps a sandbox the user
// paused as it was.
func TestADaemonKilledInTheMiddleOfASnapshotLeavesNoSandboxStopped(t *testing.T) {
	needsThisKernel(t)
	ctx := context.Background()
	dir := t.TempDir()

	first := engineAt(t, dir)
	saving := createSandbox(t, first, "boxfork-sbx_saving")
	startSandbox(t, first, saving)
	paused := createSandbox(t, first, "boxfork-sbx_paused")
	startSandbox(t, first, paused)
	if err := first.Pause(ctx, paused); err != nil {
		t.Fatalf("pausing a sandbox: %v", err)
	}
	s, p := boxOf(t, first, saving), boxOf(t, first, paused)
	// What Commit does before it copies the folder, and then the daemon is
	// gone before it could do the rest.
	if _, err := signalUser(s.UID, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first process of the sandbox being saved to stop", func() bool { return procState(s.PID) == "T" })
	first.Close()

	second := engineAt(t, dir)
	waitFor(t, "the restarted daemon to let the sandbox it was saving carry on", func() bool { return procState(s.PID) != "T" })
	if c, err := second.Inspect(ctx, saving); err != nil || !c.Running || c.Paused {
		t.Errorf("the sandbox that was being saved is reported as running=%v paused=%v (%v)", c.Running, c.Paused, err)
	}
	if got := execLine(t, second, saving, guest.Path, "version"); got != guest.Version {
		t.Errorf("a command in the sandbox that was being saved answered %q", got)
	}
	if got := procState(p.PID); got != "T" {
		t.Errorf("the restarted daemon let a sandbox the user paused carry on: its first process is %q", got)
	}
	if c, err := second.Inspect(ctx, paused); err != nil || !c.Running || !c.Paused {
		t.Errorf("the sandbox the user paused is reported as running=%v paused=%v (%v)", c.Running, c.Paused, err)
	}
}

// chainScript is a program whose process changes at each step: each step
// starts the next one and ends, so a list of the processes and a signal to
// each one is always a step behind it. Its first process stays and ignores
// SIGCHLD, so no step waits to be collected. Each step adds a line to
// alive.log; it takes about 3000 steps a second.
const chainScript = `#!/bin/sh
if [ "${1:-}" = step ]; then
	[ -e stop ] && exit 0
	echo x >>alive.log
	sh "$0" step &
	exit 0
fi
trap '' CHLD
sh "$0" step &
while [ ! -e stop ]; do sleep 0.1; done
`

// collectOften collects the processes given to this process, the
// subreaper, every millisecond until the test ends, so that the ended
// steps of a chain do not hold the limit of their sandbox.
func collectOften(t *testing.T) {
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				reapStrays()
			}
		}
	}()
	t.Cleanup(func() { close(stop) })
}

// chainRun is a run of fork chains (chainMain) in a sandbox, and the read
// end of a pipe whose write end each process of the chains holds: a step
// gets it from the step before it. The read end says that the file ended
// only once every one of those processes has ended. A list of the
// processes cannot say that: a chain's step lives for a moment, and the
// list may not see the step that runs.
type chainRun struct {
	b       *Box
	witness int
	alive   string
}

// ended says whether every process of the chains has ended.
func (c chainRun) ended() bool {
	n, err := syscall.Read(c.witness, make([]byte, 1))
	return n == 0 && err == nil
}

// grown is the size of alive.log, to which each step adds a line.
func (c chainRun) grown() int64 {
	st, err := os.Stat(c.alive)
	if err != nil {
		return -1
	}
	return st.Size()
}

// startChains starts n fork chains in a new sandbox of their own, which
// has a low limit of processes, and waits until they run. mode is "plain"
// or "stubborn".
func startChains(t *testing.T, e *Engine, link func(*Box) string, name, mode string, n int) chainRun {
	t.Helper()
	id := createSandbox(t, e, name, func(s *engine.CreateSpec) { s.PidsLimit = int64(16 * (n + 1)) })
	startSandbox(t, e, id)
	b := boxOf(t, e, id)
	link(b)
	fifo := filepath.Join(b.Dir, "witness")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(fifo, b.UID, b.GID); err != nil {
		t.Fatal(err)
	}
	witness, err := syscall.Open(fifo, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(witness) })
	runIn(t, e, id, fmt.Sprintf("i=0; while [ $i -lt %d ]; do GOMAXPROCS=1 %s=%s ./chain </dev/null >witness 2>&1 & i=$((i+1)); done", n, chainEnv, mode))
	c := chainRun{b: b, witness: witness, alive: filepath.Join(b.Dir, "alive.log")}
	for deadline := time.Now().Add(answerWait); c.grown() <= 2000; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			var seen []string
			ps, _ := procsOf(b.UID)
			for _, p := range ps {
				name, state := procNameState(p.pid)
				seen = append(seen, fmt.Sprintf("%d %s %s", p.pid, name, state))
			}
			t.Fatalf("%s did not take its first steps: alive.log has %d bytes; the processes of user %d: %v", name, c.grown(), b.UID, seen)
		}
	}
	return c
}

// endLeftovers ends what a failed round left running, in one step, so that
// it does not fill the machine for the rounds after it.
func endLeftovers(t *testing.T, e *Engine, c chainRun) {
	t.Helper()
	for range 100 {
		e.signalAs(c.b.UID, "KILL")
		if c.ended() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the processes of user %d would not end", c.b.UID)
}

// When the daemon says that a sandbox is removed, no process of its user
// runs, whatever its program does. A program that starts a new process at
// each step and lets the old one end was a step ahead of a list of the
// processes and a kill to each one: it ran on in the folder of the removed
// sandbox, or the removal said it was done while it ran.
func TestARemovalEndsEveryProcessOfTheSandbox(t *testing.T) {
	e := newEngine(t)
	link := chainProgram(t)
	collectOften(t)
	for vi, v := range []struct {
		name   string
		mode   string
		chains int
	}{
		{"a program that forks and ends at each step", "plain", 1},
		{"the same that ignores each signal it can", "stubborn", 1},
		{"eight of them at once", "plain", 8},
	} {
		left := 0
		for round := 0; round < 50; round++ {
			c := startChains(t, e, link, fmt.Sprintf("boxfork-sbx_rm%d-%d", vi, round), v.mode, v.chains)
			if err := e.Remove(context.Background(), c.b.ID); err != nil || !c.ended() {
				left++
				t.Errorf("%s, round %d: the removal answered %v, and a process of user %d ran after it: %v", v.name, round, err, c.b.UID, !c.ended())
				endLeftovers(t, e, c)
			}
		}
		t.Logf("%s: 50 removals, %d with a process of the user left or a removal that failed", v.name, left)
	}
}

// A kill, which is also what a reset does first, ends every process of the
// sandbox in the same way, and the sandbox stays.
func TestAKillEndsEveryProcessOfTheSandbox(t *testing.T) {
	e := newEngine(t)
	link := chainProgram(t)
	collectOften(t)
	left := 0
	for round := 0; round < 50; round++ {
		c := startChains(t, e, link, fmt.Sprintf("boxfork-sbx_kill%d", round), "plain", 1)
		if err := e.Kill(context.Background(), c.b.ID); err != nil || !c.ended() {
			left++
			t.Errorf("round %d: the kill answered %v, and a process of user %d ran after it: %v", round, err, c.b.UID, !c.ended())
			endLeftovers(t, e, c)
		}
		if _, err := os.Stat(c.b.Dir); err != nil {
			t.Fatalf("round %d: the folder of a killed sandbox is not there: %v", round, err)
		}
		if err := e.Remove(context.Background(), c.b.ID); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("50 kills, %d with a process of the user left or a kill that failed", left)
}

// A pause stops every process of the sandbox, a fork chain too: nothing of
// it runs until it is resumed.
func TestAPauseStopsEveryProcessOfTheSandbox(t *testing.T) {
	e := newEngine(t)
	link := chainProgram(t)
	collectOften(t)
	moving := 0
	for round := 0; round < 20; round++ {
		c := startChains(t, e, link, fmt.Sprintf("boxfork-sbx_pause%d", round), "plain", 1)
		if err := e.Pause(context.Background(), c.b.ID); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		before := c.grown()
		time.Sleep(200 * time.Millisecond)
		if after := c.grown(); after != before {
			moving++
			t.Errorf("round %d: after the pause the program wrote %d bytes more", round, after-before)
		}
		if err := e.Remove(context.Background(), c.b.ID); err != nil {
			t.Fatal(err)
		}
		if !c.ended() {
			endLeftovers(t, e, c)
		}
	}
	t.Logf("20 pauses, %d with a process that still ran", moving)
}

// A daemon that starts and finds a sandbox whose first process is gone
// ends what that sandbox left running: a sandbox that does not run has no
// process, as a container that does not run has none. Before, the rest of
// a fork chain ran on until the sandbox was removed, and a removal could
// not end it.
func TestADaemonStartEndsWhatASandboxThatDoesNotRunLeft(t *testing.T) {
	needsThisKernel(t)
	dir := t.TempDir()
	first := engineAt(t, dir)
	link := chainProgram(t)
	collectOften(t)
	c := startChains(t, first, link, "boxfork-sbx_leftover", "plain", 1)
	first.Close()
	// Its first process ends, and the chain runs on without it.
	if err := syscall.Kill(c.b.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first process of the sandbox to end", func() bool { return !c.b.alive() })
	if c.ended() {
		t.Fatal("the chain ended with the first process of its sandbox, so the test shows nothing")
	}
	second := engineAt(t, dir)
	if !c.ended() {
		t.Errorf("a process of user %d still runs after the daemon started again", c.b.UID)
		endLeftovers(t, second, c)
	}
	if running, err := second.Inspect(context.Background(), c.b.ID); err != nil || running.Running {
		t.Fatalf("the daemon says the sandbox runs (%v), or does not know it: %v", running.Running, err)
	}
}

// The System V IPC objects of a sandbox go with it. They are not a
// process's, so they stayed after its removal, and the next sandbox of
// the same user owned them and could read what was in them.
func TestARemovalLeavesNoIPCObjectOfTheSandbox(t *testing.T) {
	e := newEngine(t)
	link := chainProgram(t)
	id := createSandbox(t, e, "boxfork-sbx_ipc")
	startSandbox(t, e, id)
	b := boxOf(t, e, id)
	link(b)
	said := execLine(t, e, id, "/bin/sh", "-c", chainEnv+"=ipc ./chain")
	t.Logf("the sandbox made: %s", strings.ReplaceAll(strings.TrimSpace(said), "\n", "; "))
	made, err := guest.IPCOf(b.UID)
	if err != nil {
		t.Fatal(err)
	}
	if len(made) < 3 {
		t.Fatalf("the sandbox made %d System V IPC objects, not 3, so the test shows nothing: %q", len(made), said)
	}
	if err := e.Remove(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if left, err := guest.IPCOf(b.UID); err != nil || len(left) > 0 {
		t.Fatalf("after the removal, user %d still has these System V IPC objects: %v (%v)", b.UID, left, err)
	}
}

// A user whose last sandbox left an object that cannot be removed yet is
// not given to the next sandbox: a shared memory segment that a process of
// another user holds stays until that process lets it go.
func TestAUserIsNotGivenOutWhileAnObjectOfItsLastSandboxStays(t *testing.T) {
	e := newEngine(t)
	link := chainProgram(t)
	id := createSandbox(t, e, "boxfork-sbx_ipc1")
	startSandbox(t, e, id)
	first := boxOf(t, e, id)
	link(first)
	// Made so that another user may attach it.
	execLine(t, e, id, "/bin/sh", "-c", chainEnv+"=ipc-shared ./chain")
	var shm int
	objs, err := guest.IPCOf(first.UID)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		if o.Kind == "shm" {
			shm = o.ID
		}
	}
	if shm == 0 {
		t.Fatalf("the sandbox made no shared memory segment: %v", objs)
	}
	// Another user holds it: this test, as root.
	at, _, errno := syscall.Syscall(syscall.SYS_SHMAT, uintptr(shm), 0, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	held := true
	t.Cleanup(func() {
		if held {
			syscall.Syscall(syscall.SYS_SHMDT, at, 0, 0)
		}
	})
	if err := e.Remove(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	next := boxOf(t, e, createSandbox(t, e, "boxfork-sbx_ipc2"))
	if next.UID == first.UID {
		t.Fatalf("user %d went to the next sandbox while its last sandbox's segment %d was still there", first.UID, shm)
	}
	syscall.Syscall(syscall.SYS_SHMDT, at, 0, 0)
	held = false
	if busy, err := userBusy(first.UID); err != nil || busy {
		t.Fatalf("user %d is still taken (%v) after the segment was let go", first.UID, err)
	}
}

// runIn starts a line of shell in a sandbox and leaves it running.
func runIn(t *testing.T, e *Engine, id, line string) {
	t.Helper()
	stream, err := e.ExecPipes(context.Background(), id, engine.ExecSpec{Argv: []string{"/bin/sh", "-c", line}})
	if err != nil {
		t.Fatalf("starting %q: %v", line, err)
	}
	if _, err := stream.Wait(context.Background()); err != nil {
		t.Fatalf("waiting for %q: %v", line, err)
	}
	stream.Close()
}

// stillFor says that no process of the user runs, and that no process of it
// starts, for the whole of a span.
func stillFor(uid int, span time.Duration) error {
	first, err := procsOf(uid)
	if err != nil {
		return err
	}
	end := time.Now().Add(span)
	for time.Now().Before(end) {
		if r, err := runningOf(uid); err != nil || len(r) > 0 {
			return fmt.Errorf("processes of the sandbox run: %v (%v)", r, err)
		}
		now, err := procsOf(uid)
		if err != nil {
			return err
		}
		if len(now) > len(first) {
			return fmt.Errorf("the sandbox has %d processes, and had %d when it stopped", len(now), len(first))
		}
		time.Sleep(5 * time.Millisecond)
	}
	return nil
}

// A program that starts a new process at each step and lets the old one end
// ran through a stop that lists the processes and signals each one. The
// stop is now one step that a fork cannot race, so each copy is of a
// sandbox that stands still, or the copy is refused; and the program goes
// on after each one.
func TestASnapshotHoldsASandboxThatChangesItsProcessAtEachStep(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	id := createSandbox(t, e, "boxfork-sbx_chain")
	startSandbox(t, e, id)
	b := boxOf(t, e, id)
	if err := os.WriteFile(filepath.Join(b.Dir, "chain"), []byte(chainScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(filepath.Join(b.Dir, "chain"), b.UID, b.GID); err != nil {
		t.Fatal(err)
	}
	// Each step that ends is given to this process, which the engine made
	// the subreaper; it collects them often, so that the ended steps do not
	// fill the table of processes of the container between two sweeps.
	collecting := make(chan struct{})
	go func() {
		for {
			select {
			case <-collecting:
				return
			case <-time.After(time.Millisecond):
				reapStrays()
			}
		}
	}()
	defer close(collecting)
	runIn(t, e, id, "./chain </dev/null >/dev/null 2>&1 &")
	defer os.WriteFile(filepath.Join(b.Dir, "stop"), nil, 0o644)
	alive := filepath.Join(b.Dir, "alive.log")
	lines := func() int { body, _ := os.ReadFile(alive); return strings.Count(string(body), "\n") }
	waitFor(t, "the program to take its first steps", func() bool { return lines() > 100 })

	e.held = func(b *Box) error { return stillFor(b.UID, 50*time.Millisecond) }
	copies, refused := 0, 0
	for round := 0; round < 20; round++ {
		err := e.Commit(ctx, id, fmt.Sprintf("boxfork-snapshot:chain%d", round))
		switch {
		case err == nil:
			copies++
		case strings.Contains(err.Error(), "did not stop"):
			refused++
		default:
			t.Fatalf("round %d: the copy failed for another reason: %v", round, err)
		}
		before := lines()
		waitFor(t, "the program to go on after the copy", func() bool { return lines() > before+20 })
	}
	t.Logf("%d copies of a sandbox that stood still, %d refused", copies, refused)
	// The program never waits for a disk, so each process of it stops at
	// once and no copy is refused.
	if refused > 0 {
		t.Errorf("%d of 20 copies were refused because a program of the sandbox did not stop", refused)
	}
}

// A busy sandbox, a build with a hundred processes, stops for a copy and
// goes on after it: each of its processes runs again, and each one does its
// work again.
func TestASnapshotHoldsABusySandboxAndItCarriesOn(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	id := createSandbox(t, e, "boxfork-sbx_busy")
	startSandbox(t, e, id)
	b := boxOf(t, e, id)
	runIn(t, e, id, `mkdir -p count; i=0; while [ $i -lt 100 ]; do (while :; do echo x >>count/$i; sleep 0.01; done) </dev/null >/dev/null 2>&1 & i=$((i+1)); done`)
	waitFor(t, "the hundred programs to start", func() bool { n, _ := runningOrSleeping(b.UID); return n >= 100 })
	e.held = func(b *Box) error { return stillFor(b.UID, 20*time.Millisecond) }
	if err := e.Commit(ctx, id, "boxfork-snapshot:busy"); err != nil {
		t.Fatalf("the copy of a busy sandbox: %v", err)
	}
	size := func() int64 {
		var n int64
		filepath.WalkDir(filepath.Join(b.Dir, "count"), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					n += info.Size()
				}
			}
			return nil
		})
		return n
	}
	before := size()
	waitFor(t, "every process of the sandbox to run again", func() bool { n, _ := runningOrSleeping(b.UID); return n >= 100 && stoppedOf(b.UID) == 0 })
	waitFor(t, "the programs to do their work again", func() bool { return size() > before+100*4 })
}

// stoppedOf counts the processes of a user that are stopped.
func stoppedOf(uid int) int {
	ps, _ := procsOf(uid)
	n := 0
	for _, p := range ps {
		if procState(p.pid) == "T" {
			n++
		}
	}
	return n
}

// runningOrSleeping counts the processes of a user that are not stopped.
func runningOrSleeping(uid int) (int, error) {
	ps, err := procsOf(uid)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range ps {
		if !p.zombie && procState(p.pid) != "T" {
			n++
		}
	}
	return n, nil
}

// A failure after the stop lets every process of the sandbox carry on, and
// not only the ones that the daemon started.
func TestAFailureAfterTheStopLetsTheSandboxCarryOn(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	id := createSandbox(t, e, "boxfork-sbx_fault")
	startSandbox(t, e, id)
	b := boxOf(t, e, id)
	runIn(t, e, id, "sleep 900 </dev/null >/dev/null 2>&1 &")
	waitFor(t, "the program to start", func() bool { n, _ := runningOrSleeping(b.UID); return n >= 2 })
	e.held = func(*Box) error { return errors.New("a fault put in after the stop") }
	if err := e.Commit(ctx, id, "boxfork-snapshot:fault"); err == nil || !strings.Contains(err.Error(), "a fault put in") {
		t.Fatalf("the copy with a fault after the stop gave %v", err)
	}
	waitFor(t, "every process of the sandbox to carry on", func() bool {
		n, _ := runningOrSleeping(b.UID)
		return n >= 2 && stoppedOf(b.UID) == 0
	})
	if got := execLine(t, e, id, guest.Path, "version"); got != guest.Version {
		t.Errorf("a command after the failed copy answered %q", got)
	}
}

// procState is the letter /proc gives a process's state: "T" for one that
// is stopped, "" for one that is gone.
func procState(pid int) string {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	end := strings.LastIndex(string(stat), ")")
	if end < 0 {
		return ""
	}
	f := strings.Fields(string(stat[end+1:]))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// TestASecondSandboxOfOneNameIsRefusedAndTheEngineAnswersOn is a create
// refused because the name is taken. The refusal must leave the engine as
// it was: every other call of it takes the same lock.
func TestASecondSandboxOfOneNameIsRefusedAndTheEngineAnswersOn(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	first := createSandbox(t, e, "boxfork-sbx_twice")
	// ErrExists: the manager then tries another name, and does not remove
	// the sandbox that has this one.
	if _, err := e.Create(ctx, engine.CreateSpec{Name: "boxfork-sbx_twice", Image: theImage}); !errors.Is(err, engine.ErrExists) {
		t.Fatalf("a second sandbox under a name a sandbox already has: %v", err)
	}
	answered := make(chan error, 1)
	go func() {
		_, err := e.List(ctx, "boxfork=1")
		if err == nil {
			_, err = e.Inspect(ctx, first)
		}
		answered <- err
	}()
	select {
	case err := <-answered:
		if err != nil {
			t.Fatalf("the engine answered with an error after the refusal: %v", err)
		}
	case <-time.After(answerWait):
		// The lock the refusal kept is let go here, so that the rest of the
		// run, and the removal of the sandbox after it, is not held up too.
		t.Errorf("the engine answered nothing for %s after a create was refused for a name that is taken", answerWait)
		e.mu.Unlock()
		<-answered
	}
}

// TestASandboxsEnvironmentIsOnNoCommandLine watches the command line of
// every process of the machine while commands start in a sandbox whose
// creator gave it a secret. The command line of a process is there for
// every user to read, so a secret on one would be a secret every other
// sandbox reads.
//
// The launcher's command line lives from the fork to the exec, so the
// watcher counts the launchers it saw as well: a watch that never saw one
// proves nothing, and fails.
func TestASandboxsEnvironmentIsOnNoCommandLine(t *testing.T) {
	e := newEngine(t)
	secret := "boxfork-test-secret-" + newID()
	id := createSandbox(t, e, "boxfork-sbx_secret", func(s *engine.CreateSpec) {
		s.Env = map[string]string{"THE_SECRET": secret}
	})
	startSandbox(t, e, id)
	if got := execLine(t, e, id, "/bin/sh", "-c", "echo $THE_SECRET"); got != secret {
		t.Fatalf("the sandbox does not have the variable its creator gave it: %q", got)
	}

	var seen, found atomic.Int64
	var where atomic.Value
	stop := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case <-stop:
				return
			default:
			}
			entries, _ := os.ReadDir("/proc")
			for _, entry := range entries {
				if _, err := strconv.Atoi(entry.Name()); err != nil {
					continue
				}
				cmdline, err := os.ReadFile("/proc/" + entry.Name() + "/cmdline")
				if err != nil {
					continue
				}
				if bytes.Contains(cmdline, []byte("\x00confine\x00")) {
					seen.Add(1)
				}
				if holdsSecret(cmdline, secret) {
					found.Add(1)
					where.Store(strings.ReplaceAll(string(cmdline), "\x00", " "))
				}
			}
		}
	}()
	for i := 0; i < 400 && seen.Load() < 20; i++ {
		execLine(t, e, id, "/bin/sh", "-c", "true")
	}
	close(stop)
	<-watched
	if n := found.Load(); n > 0 {
		t.Errorf("the secret of the sandbox was on a command line %d times, the last: %.200s", n, where.Load())
	}
	if seen.Load() == 0 {
		t.Fatal("the watch saw no launcher's command line at all, so it proves nothing about one")
	}
	t.Logf("the watch saw %d command lines of the launcher", seen.Load())
}

// holdsSecret reports whether a command line holds a secret, as it is or in
// a word that is the secret's spec packed as base64.
func holdsSecret(cmdline []byte, secret string) bool {
	if bytes.Contains(cmdline, []byte(secret)) {
		return true
	}
	for _, word := range bytes.Split(cmdline, []byte{0}) {
		for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.StdEncoding, base64.RawStdEncoding} {
			if raw, err := enc.DecodeString(string(word)); err == nil && bytes.Contains(raw, []byte(secret)) {
				return true
			}
		}
	}
	return false
}

// TestTwoHelpersPutInPlaceAtOnceLeaveAWholeOne is two creates that put the
// sandbox helper on the machine at the same time, with helpers that are
// not the same. Each one must move a whole file of its own into place, and
// what is left there must be one of the two whole. It needs no root.
func TestTwoHelpersPutInPlaceAtOnceLeaveAWholeOne(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "guest")
	helpers := make([][]byte, 8)
	for i := range helpers {
		helpers[i] = bytes.Repeat([]byte{byte('a' + i)}, 256<<10)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8*20)
	for i := range helpers {
		wg.Add(1)
		go func(data []byte) {
			defer wg.Done()
			for round := 0; round < 20; round++ {
				if err := installHelperAt(dest, data, 0o755); err != nil {
					errs <- err
				}
			}
		}(helpers[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("putting a helper in place while another one was: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	whole := false
	for _, h := range helpers {
		whole = whole || bytes.Equal(got, h)
	}
	if !whole {
		t.Errorf("the helper left in place is %d bytes and none of the helpers that were put there", len(got))
	}
	if left, _ := filepath.Glob(dest + ".new*"); len(left) > 0 {
		t.Errorf("files of the writing were left beside the helper: %v", left)
	}
}

// TestACreateHoldsNoOtherCallWhileItAsksWhetherAUserIsBusy is the read of
// the whole process table that a create makes for the user it picks. Every
// other call of the engine waits for the engine's lock, so that read is
// made without it. It needs no root: the create is stopped at that read.
func TestACreateHoldsNoOtherCallWhileItAsksWhetherAUserIsBusy(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	e := &Engine{
		cfg: Config{Image: theImage}, root: root(t.TempDir()), boxes: map[string]*Box{},
		uidLo: 500000, uidHi: 500010, claimed: map[int]bool{},
		busy: func(int) (bool, error) {
			once.Do(func() { close(entered) })
			<-release
			return false, errors.New("the test ends the create here")
		},
	}
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := e.Create(ctx, engine.CreateSpec{Name: "boxfork-sbx_busy", Image: theImage})
		done <- err
	}()
	<-entered
	listed := make(chan error, 1)
	go func() {
		_, err := e.List(ctx, "boxfork=1")
		listed <- err
	}()
	select {
	case err := <-listed:
		if err != nil {
			t.Errorf("listing the sandboxes while a create asks about a user: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("a list waited 5s for a create that was asking whether a user is busy")
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("the create went on after the question about its user failed")
	}
	if len(e.claimed) != 0 {
		t.Errorf("the create left users claimed: %v", e.claimed)
	}
}

// TestASessionThatIsClosedUnreadLeavesNoReaderBehind is a client that
// stops reading a session's output and goes away. The readers of the
// output must end when the session is closed, whatever they were waiting
// on. It needs no root and no kernel of the mode.
func TestASessionThatIsClosedUnreadLeavesNoReaderBehind(t *testing.T) {
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	m := newMixer(outR, errR, closed)
	// More pieces than the mixer holds, and nobody reads them.
	for i := 0; i < 32; i++ {
		outW.Write([]byte("out"))
		errW.Write([]byte("err"))
		time.Sleep(time.Millisecond)
	}
	// What run.Close does.
	close(closed)
	outR.Close()
	errR.Close()
	select {
	case <-m.gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the readers of a session's output still wait 5s after the session was closed")
	}
	outW.Close()
	errW.Close()
}

// A session finds its program on the PATH of the sandbox and starts in the
// directory that it asks for, as boxfork run starts an agent of the
// container in the copy of a project in the folder. The sandbox looks for
// the program and enters the directory as its own user and under its own
// rules, so a directory of another sandbox is no way in: the program does
// not start at all.
func TestASessionFindsItsProgramAndStartsInItsDirectory(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	a := createSandbox(t, e, "boxfork-sbx_cwda")
	startSandbox(t, e, a)
	b := createSandbox(t, e, "boxfork-sbx_cwdb")
	startSandbox(t, e, b)
	dirA, dirB := boxOf(t, e, a).Dir, boxOf(t, e, b).Dir

	// started runs a program in a sandbox, started in cwd, and gives back
	// both outputs and the exit status.
	started := func(id, cwd string, argv ...string) (string, int) {
		t.Helper()
		stream, err := e.ExecPipes(ctx, id, engine.ExecSpec{Argv: argv, WorkingDir: cwd})
		if err != nil {
			t.Fatalf("starting %q in %s: %v", argv, cwd, err)
		}
		defer stream.Close()
		var out []byte
		buf := make([]byte, 4096)
		for {
			n, _, err := stream.Next(buf)
			out = append(out, buf[:n]...)
			if err != nil {
				break
			}
		}
		code, err := stream.Wait(ctx)
		if err != nil {
			t.Fatalf("waiting for %q: %v", argv, err)
		}
		return string(out), code
	}
	// session runs one line of shell. The shell is named as a client names
	// it, by a name and not by a path.
	session := func(id, cwd, line string) (string, int) {
		t.Helper()
		return started(id, cwd, "sh", "-c", line)
	}

	if out, code := session(a, "", "mkdir work"); code != 0 {
		t.Fatalf("making a directory in the folder: %d, %q", code, out)
	}
	work := filepath.Join(dirA, "work")
	out, code := session(a, work, `pwd; echo "PWD=$PWD"; echo made >here`)
	if code != 0 {
		t.Fatalf("a session in %s ended with %d: %q", work, code, out)
	}
	if want := work + "\nPWD=" + work + "\n"; out != want {
		t.Errorf("a session asked to start in %s said %q, want %q", work, out, want)
	}
	if got := read(t, filepath.Join(work, "here")); got != "made\n" {
		t.Errorf("the file the session wrote where it started holds %q", got)
	}

	out, code = session(a, dirB, "pwd; ls")
	if code == 0 {
		t.Fatalf("a session of one sandbox started in the folder of another and said %q", out)
	}
	if !strings.Contains(out, "permission denied") || strings.Contains(out, dirB+"\n") {
		t.Errorf("a session asked to start in the folder of another sandbox said %q, want the kernel's refusal and nothing of that folder", out)
	}
	// The same where the other sandbox opened its folder to every user:
	// its mode lets the user in, and Landlock gives the sandbox no access.
	if out, code := session(b, "", "chmod 777 ."); code != 0 {
		t.Fatalf("opening the folder of the other sandbox: %d, %q", code, out)
	}
	out, code = session(a, dirB, "pwd; ls")
	if code == 0 || !strings.Contains(out, "permission denied") || strings.Contains(out, dirB+"\n") {
		t.Errorf("a session asked to start in a folder of another sandbox that is open to every user ended with %d and said %q, want no start and the kernel's refusal", code, out)
	}

	// A program of that name in the open folder comes first on the PATH.
	// Its mode lets the user run it and Landlock does not, so the next one
	// on the PATH runs, as execvp has it.
	if out, code := session(b, "", `printf '#!/bin/sh\necho from-the-other-sandbox\n' >sh && chmod 755 sh`); code != 0 {
		t.Fatalf("writing a program in the other sandbox: %d, %q", code, out)
	}
	stream, err := e.ExecPipes(ctx, a, engine.ExecSpec{Argv: []string{"sh", "-c", "echo the-next-one"}, Env: []string{"PATH=" + dirB + ":/usr/bin:/bin"}})
	if err != nil {
		t.Fatalf("starting sh with the other folder first on the PATH: %v", err)
	}
	var got []byte
	buf := make([]byte, 4096)
	for {
		n, _, err := stream.Next(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			break
		}
	}
	code, err = stream.Wait(ctx)
	stream.Close()
	if err != nil || code != 0 || string(got) != "the-next-one\n" {
		t.Errorf("sh with the other folder first on the PATH ended with %d (%v) and said %q, want the next sh on the PATH", code, err, got)
	}
	if _, err := e.ExecPipes(ctx, a, engine.ExecSpec{Argv: []string{"/bin/sh", "-c", "pwd"}, WorkingDir: "work"}); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("a directory that is not a path was taken, or refused as %v", err)
	}

	// A name that no directory of the PATH holds starts nothing, and the
	// error output says where it was looked for.
	out, code = started(a, "", "no-such-program-of-the-container", "--version")
	if code == 0 || !strings.Contains(out, "no directory of the PATH of the sandbox") {
		t.Errorf("a program that is not there ended with %d and said %q", code, out)
	}
	// A path with a slash is that path, from where the program starts.
	if out, code := session(a, "", `printf '#!/bin/sh\necho from-the-folder\n' >work/tool && chmod 755 work/tool`); code != 0 {
		t.Fatalf("writing a program in the folder: %d, %q", code, out)
	}
	if out, code := started(a, work, "./tool"); code != 0 || out != "from-the-folder\n" {
		t.Errorf("./tool in %s ended with %d and said %q", work, code, out)
	}
}

// The launcher uses what a client chose, the directory to start in and the
// name and the PATH of the program, only after it is the sandbox: its user,
// no new privileges, Landlock and the seccomp filter. Two uses show it.
// The look-up runs as the user of the sandbox: a program in a directory
// that only root can enter is not found, where root would find it and the
// exec would then fail. And the directory to start in is checked where the
// change of directory led, after the user: a folder of the engine that is
// not the sandbox's own is no place to start, whatever its mode.
func TestTheLauncherUsesWhatAClientChoseOnlyAsTheSandbox(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	a := createSandbox(t, e, "boxfork-sbx_ordera")
	startSandbox(t, e, a)
	b := createSandbox(t, e, "boxfork-sbx_orderb")
	startSandbox(t, e, b)

	run := func(id, cwd string, env []string, argv ...string) (string, int) {
		t.Helper()
		stream, err := e.ExecPipes(ctx, id, engine.ExecSpec{Argv: argv, Env: env, WorkingDir: cwd})
		if err != nil {
			t.Fatalf("starting %q: %v", argv, err)
		}
		defer stream.Close()
		var out []byte
		buf := make([]byte, 4096)
		for {
			n, _, err := stream.Next(buf)
			out = append(out, buf[:n]...)
			if err != nil {
				break
			}
		}
		code, err := stream.Wait(ctx)
		if err != nil {
			t.Fatalf("waiting for %q: %v", argv, err)
		}
		return string(out), code
	}

	rootOnly := filepath.Join(t.TempDir(), "root-only")
	if err := os.Mkdir(rootOnly, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rootOnly, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootOnly, "held-by-root"), []byte("#!/bin/sh\necho ran\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code := run(a, "", []string{"PATH=" + rootOnly}, "held-by-root")
	if code == 0 || !strings.Contains(out, "no directory of the PATH of the sandbox") || strings.Contains(out, "permission denied") {
		t.Errorf("a program that only root can reach ended with %d and said %q, want the look-up of the user of the sandbox, which finds nothing", code, out)
	}

	if out, code := run(b, "", nil, "sh", "-c", "chmod 777 ."); code != 0 {
		t.Fatalf("opening the folder of the other sandbox: %d, %q", code, out)
	}
	out, code = run(a, boxOf(t, e, b).Dir, nil, "sh", "-c", "echo started")
	if code == 0 || strings.Contains(out, "started") || !strings.Contains(out, "permission denied") {
		t.Errorf("a session in a folder that its mode opens and Landlock does not ended with %d and said %q, want no start", code, out)
	}
}

// A program of a sandbox can swap a directory or a file of its folder for a
// link while a snapshot copies the folder, and a program that slipped past
// the stop does it in the middle of the copy. The copy follows no link, so
// nothing from outside the folder gets into it, however many times the
// program tries. It needs no root: the copy runs as this user here.
func TestACopyOfAFolderReadsNothingThroughALinkSwappedIntoIt(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	src := filepath.Join(base, "folder")
	for _, d := range []string{filepath.Join(outside, "dir"), filepath.Join(src, "swap")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const secret = "a file of the daemon, outside the folder\n"
	for path, body := range map[string]string{
		filepath.Join(outside, "key"):        secret,
		filepath.Join(outside, "dir", "key"): secret,
		filepath.Join(src, "swap", "key"):    "of the sandbox\n",
		filepath.Join(src, "key"):            "of the sandbox\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The program: a directory and a file of the folder, each swapped for
	// a link to the same name outside it, and back, without end.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		dir, file := filepath.Join(src, "swap"), filepath.Join(src, "key")
		for {
			select {
			case <-stop:
				return
			default:
			}
			os.Rename(dir, dir+".away")
			os.Symlink(filepath.Join(outside, "dir"), dir)
			os.Rename(file, file+".away")
			os.Symlink(filepath.Join(outside, "key"), file)
			for i := 0; i < 50; i++ {
				runtime.Gosched()
			}
			os.Remove(dir)
			os.Rename(dir+".away", dir)
			os.Remove(file)
			os.Rename(file+".away", file)
		}
	}()
	defer func() { close(stop); <-done }()

	uid, gid := os.Getuid(), os.Getgid()
	links := 0
	for round := 0; round < 3000; round++ {
		to := filepath.Join(base, "copy", strconv.Itoa(round))
		if err := copyTree(src, to, uid, gid); err != nil {
			t.Fatalf("round %d: the copy failed: %v", round, err)
		}
		err := filepath.WalkDir(to, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&fs.ModeSymlink != 0 {
				links++
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if string(body) == secret {
				return fmt.Errorf("%s of the copy holds the file from outside the folder", path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
	}
	if links == 0 {
		t.Fatal("no copy caught a link, so the program never swapped in the middle of one and this test proves nothing")
	}
}

// A session and a command of the helper keep to one rule for the directory
// they start in: not in a folder of the engine that is not the sandbox's
// own, such as the folder of another sandbox that opened it to every user,
// and anywhere else, / and /tmp included. A volume of the sandbox is its
// own.
func TestASessionAndACommandStartWhereTheRuleLetsThem(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	if _, err := e.CreateVolume(ctx, "v", nil); err != nil {
		t.Fatal(err)
	}
	roots := filepath.Join(t.TempDir(), "roots")
	if err := os.Mkdir(roots, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(roots), 0o755); err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(roots, "vol")
	a := createSandbox(t, e, "boxfork-sbx_rulea", func(s *engine.CreateSpec) { s.Mounts = []engine.Mount{{Volume: "v", Path: mount}} })
	startSandbox(t, e, a)
	b := createSandbox(t, e, "boxfork-sbx_ruleb")
	startSandbox(t, e, b)
	dirB := boxOf(t, e, b).Dir
	if err := os.Chmod(dirB, 0o777); err != nil {
		t.Fatal(err)
	}

	// session starts pwd as a terminal session does; command, as a command
	// of a client does, through the helper's run.
	session := func(cwd string) (string, bool) {
		stream, err := e.ExecPipes(ctx, a, engine.ExecSpec{Argv: []string{"pwd"}, WorkingDir: cwd})
		if err != nil {
			t.Fatalf("starting a session in %s: %v", cwd, err)
		}
		defer stream.Close()
		var out []byte
		buf := make([]byte, 4096)
		for {
			n, _, err := stream.Next(buf)
			out = append(out, buf[:n]...)
			if err != nil {
				break
			}
		}
		code, err := stream.Wait(ctx)
		return string(out), err == nil && code == 0
	}
	command := func(cwd string) (string, bool) {
		stream, err := e.Exec(ctx, a, engine.ExecSpec{Argv: []string{guest.Path, "run"}})
		if err != nil {
			t.Fatalf("starting the helper's run: %v", err)
		}
		defer stream.Close()
		spec, _ := json.Marshal(guest.RunSpec{Argv: []string{"pwd"}, Cwd: cwd})
		guest.WriteFrame(stream.Stdin, guest.FrameSpec, spec)
		guest.WriteFrame(stream.Stdin, guest.FrameStdinEOF, nil)
		var out []byte
		for {
			typ, p, err := guest.ReadFrame(stream.Stdout)
			if err != nil {
				return string(out), false
			}
			switch typ {
			case guest.FrameStdout:
				out = append(out, p...)
			case guest.FrameExit:
				var x guest.Exit
				json.Unmarshal(p, &x)
				if x.Error != "" {
					out = append(out, x.Error...)
				}
				return string(out), x.Error == "" && x.ExitCode == 0
			}
		}
	}
	for name, start := range map[string]func(string) (string, bool){"a session": session, "a command": command} {
		for _, cwd := range []string{"/", "/tmp", mount} {
			if out, ok := start(cwd); !ok {
				t.Errorf("%s did not start in %s: %q", name, cwd, out)
			}
		}
		out, ok := start(dirB)
		if ok || strings.Contains(out, dirB+"\n") || !strings.Contains(out, "permission denied") {
			t.Errorf("%s in the folder of another sandbox that is open to every user gave %v and %q, want no start and the refusal", name, ok, out)
		}
	}
}

// A copy of a folder keeps the time of change of each file, directory and
// link, as a build tool that reads them expects of a snapshot, a fork and a
// reset. It needs no root.
func TestACopyKeepsTheTimeOfEachEntry(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "folder")
	if err := os.MkdirAll(filepath.Join(src, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "dir", "file"), []byte("of the sandbox\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dir/file", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2020, 3, 4, 5, 6, 7, 800000000, time.UTC)
	var st syscall.Stat_t
	if err := syscall.Lstat(filepath.Join(src, "link"), &st); err != nil {
		t.Fatal(err)
	}
	st.Atim, st.Mtim = syscall.NsecToTimespec(old.UnixNano()), syscall.NsecToTimespec(old.Add(time.Hour).UnixNano())
	if err := setTimes(filepath.Join(src, "link"), &st, true); err != nil {
		t.Fatal(err)
	}
	for i, p := range []string{filepath.Join(src, "dir", "file"), filepath.Join(src, "dir"), src} {
		at := old.Add(time.Duration(i+2) * time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	to := filepath.Join(base, "copy")
	if err := copyTree(src, to, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{".", "dir", "dir/file", "link"} {
		a, errA := os.Lstat(filepath.Join(src, rel))
		b, errB := os.Lstat(filepath.Join(to, rel))
		if errA != nil || errB != nil {
			t.Fatalf("%s: %v, %v", rel, errA, errB)
		}
		if !a.ModTime().Equal(b.ModTime()) {
			t.Errorf("%s changed at %v, and its copy at %v", rel, a.ModTime(), b.ModTime())
		}
	}
}

// newEngine is an engine on a folder of its own, for a test that needs one
// engine.
func newEngine(t *testing.T) *Engine {
	t.Helper()
	needsThisKernel(t)
	return engineAt(t, t.TempDir())
}

// engineAt is an engine on a folder, and the promise that it leaves nothing
// of what it made behind.
func engineAt(t *testing.T, dir string) *Engine {
	t.Helper()
	eng, err := New(Config{Root: dir, Image: theImage})
	if err != nil {
		t.Fatalf("the engine would not start on this machine: %v", err)
	}
	e, ok := eng.(*Engine)
	if !ok {
		t.Fatalf("New made a %T, not this package's engine", eng)
	}
	t.Cleanup(func() {
		for _, id := range sandboxIDs(e) {
			if err := e.Remove(context.Background(), id); err != nil {
				t.Errorf("taking away sandbox %s after the test: %v", id, err)
			}
		}
		e.Close()
	})
	return e
}

// sandboxIDs is every sandbox the engine has.
func sandboxIDs(e *Engine) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, 0, len(e.boxes))
	for id := range e.boxes {
		out = append(out, id)
	}
	return out
}

// needsThisKernel skips where this machine cannot keep sandboxes apart this
// way, and says which of the things the mode rests on is missing.
func needsThisKernel(t *testing.T) {
	t.Helper()
	if uid := os.Geteuid(); uid != 0 {
		kerneltest.Absent(t, "this mode gives each sandbox a Linux user of its own, so these tests need to be root in a container; they run as user %d", uid)
	}
	if _, err := guest.LandlockABI(); err != nil {
		kerneltest.Absent(t, "this kernel has no Landlock, which is what keeps a sandbox to its own folder: %v", err)
	}
	if err := guest.SeccompOK(); err != nil {
		kerneltest.Absent(t, "this kernel takes no seccomp filter, which refuses the calls a sandbox does not need: %v", err)
	}
	held, err := guest.Enforces()
	if err != nil {
		kerneltest.Absent(t, "what this kernel's Landlock enforces could not be measured: %v", err)
	}
	if !held.Files {
		kerneltest.Absent(t, "this kernel takes a Landlock ruleset and holds nothing to it (%s), so the engine will not start here", held.Why)
	}
	if _, err := guestbin.For(runtime.GOARCH); err != nil {
		kerneltest.Absent(t, "the sandbox helper for %s is not built into this test, so no sandbox could be started: %v", runtime.GOARCH, err)
	}
}

// withImage makes a sandbox from a snapshot instead of from the container
// the daemon runs in.
func withImage(ref string) func(*engine.CreateSpec) {
	return func(spec *engine.CreateSpec) { spec.Image = ref }
}

// createSandbox makes a sandbox and has the test take it away again.
func createSandbox(t *testing.T, e *Engine, name string, with ...func(*engine.CreateSpec)) string {
	t.Helper()
	spec := engine.CreateSpec{Name: name, Image: theImage, Labels: map[string]string{"boxfork": "1"}}
	for _, f := range with {
		f(&spec)
	}
	id, err := e.Create(context.Background(), spec)
	if err != nil {
		t.Fatalf("making sandbox %s: %v", name, err)
	}
	return id
}

// startSandbox puts the helper on the machine and starts the sandbox's
// first process.
func startSandbox(t *testing.T, e *Engine, id string) {
	t.Helper()
	bin, err := guestbin.For(runtime.GOARCH)
	if err != nil {
		t.Fatalf("the sandbox helper for %s: %v", runtime.GOARCH, err)
	}
	if err := e.CopyIn(context.Background(), id, []engine.File{{Path: guest.Path, Mode: 0o755, Data: bin}}); err != nil {
		t.Fatalf("putting the sandbox helper on the machine: %v", err)
	}
	if err := e.Start(context.Background(), id); err != nil {
		t.Fatalf("starting sandbox %s: %v", id, err)
	}
}

// boxOf is the engine's own record of a sandbox, for a test that asks about
// the user and the ports it was given.
func boxOf(t *testing.T, e *Engine, id string) *Box {
	t.Helper()
	b, err := e.box(id)
	if err != nil {
		t.Fatalf("the engine has no sandbox %s: %v", id, err)
	}
	return b
}

// execLine runs one command of the helper in a sandbox and gives back the
// one line it answered.
func execLine(t *testing.T, e *Engine, id string, argv ...string) string {
	t.Helper()
	stream, err := e.Exec(context.Background(), id, engine.ExecSpec{Argv: argv})
	if err != nil {
		t.Fatalf("running %v in sandbox %s: %v", argv, id, err)
	}
	defer stream.Close()
	type answer struct {
		out []byte
		err error
	}
	done := make(chan answer, 1)
	go func() {
		out, err := io.ReadAll(stream.Stdout)
		done <- answer{out, err}
	}()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("reading what %v answered: %v; it said %q on its error output", argv, got.err, stream.Stderr())
		}
		return strings.TrimSpace(string(got.out))
	case <-time.After(answerWait):
		t.Fatalf("%v answered nothing within %s; it said %q on its error output", argv, answerWait, stream.Stderr())
	}
	return ""
}

// firstLine reads the first line a process wrote, within a bound.
func firstLine(t *testing.T, stream *engine.ExecStream) string {
	t.Helper()
	line := make(chan string, 1)
	go func() {
		var b []byte
		one := make([]byte, 1)
		for {
			n, err := stream.Stdout.Read(one)
			if n == 1 && one[0] != '\n' {
				b = append(b, one[0])
				continue
			}
			if n == 1 || err != nil {
				line <- string(b)
				return
			}
		}
	}()
	select {
	case got := <-line:
		return got
	case <-time.After(answerWait):
		t.Fatalf("the process wrote no line within %s", answerWait)
	}
	return ""
}

// waitFor polls a condition until it holds, within a bound.
func waitFor(t *testing.T, what string, holds func() bool) {
	t.Helper()
	deadline := time.Now().Add(answerWait)
	for !holds() {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", answerWait, what)
		}
		<-tick()
	}
}

// inPasswd reports whether a user is in the machine's own list of users.
func inPasswd(t *testing.T, name string) bool {
	t.Helper()
	for _, line := range strings.Split(read(t, "/etc/passwd"), "\n") {
		if strings.HasPrefix(line, name+":") {
			return true
		}
	}
	return false
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

// procsReport names every process of a user and what it is doing, for a
// failure that has to say which process of a sandbox outlived it.
func procsReport(uid int) string {
	ps, err := procsOf(uid)
	if err != nil {
		return "the processes of the user could not be read: " + err.Error()
	}
	if len(ps) == 0 {
		return "no process of the user"
	}
	var out []string
	for _, p := range ps {
		cmdline, _ := os.ReadFile("/proc/" + strconv.Itoa(p.pid) + "/cmdline")
		out = append(out, fmt.Sprintf("process %d (%s) %q", p.pid, stateOf(p.pid), strings.ReplaceAll(strings.TrimRight(string(cmdline), "\x00"), "\x00", " ")))
	}
	return strings.Join(out, "; ")
}

// stateOf is what /proc says about a process, for a failure that has to say
// whether it is gone, running or waiting to be collected.
func stateOf(pid int) string {
	p, err := readProc(pid)
	switch {
	case err != nil:
		return "gone"
	case p.zombie:
		return "waiting to be collected"
	default:
		return "running as user " + strconv.Itoa(p.uid)
	}
}

// ids names the sandboxes of a listing, for a failure to show.
func ids(cs []engine.Container) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

// TestAVolumeIsMountedOnlyInAFolderThatOnlyRootChanges is where the daemon,
// as root, makes the link of a volume. The path is the client's, and a
// folder on it can be a sandbox's own, such as one that a sandbox made in a
// volume it shares. That sandbox could put a link to any folder of the
// machine in the place of its folder, and root would make the link there,
// under a name the client chose; it could also put a link of its own in
// the place of the volume's link later. So the link goes only in a folder
// of root's that no other user may change: one that only root may write,
// or one that all may write but that has the sticky bit, as the folder of
// a volume and /tmp have. The folder is opened once and the link is made
// in the folder that was looked at, so a change of the path between the
// two does not move it.
func TestAVolumeIsMountedOnlyInAFolderThatOnlyRootChanges(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	if _, err := e.CreateVolume(ctx, "v", nil); err != nil {
		t.Fatal(err)
	}
	vol := e.root.volumePath("v")
	base := t.TempDir()
	folder := func(name string, mode os.FileMode, uid int) string {
		t.Helper()
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(p, uid, uid); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// base is the test's own folder, 0700 and root's; the folders below
	// are what a folder on the way to a mount can be.
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	sandboxes := folder("a-sandboxs", 0o755, 512345)
	open := folder("open", 0o777, 0)
	link := filepath.Join(base, "link")
	if err := os.Symlink(sandboxes, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(sandboxes, "in"), filepath.Join(open, "in"), filepath.Join(link, "in")} {
		err := e.mount(engine.Mount{Volume: "v", Path: p})
		if !errors.Is(err, engine.ErrUnsupported) || !strings.Contains(err.Error(), p) || !strings.Contains(err.Error(), "root") {
			t.Errorf("a mount at %s, in a folder that another user may change, gave %v; want it refused with the path and why", p, err)
		}
		if _, lerr := os.Lstat(p); lerr == nil {
			t.Errorf("the refused mount left a link at %s", p)
		}
	}
	for _, p := range []string{filepath.Join(folder("roots", 0o755, 0), "in"), filepath.Join(folder("sticky", 0o777|os.ModeSticky, 0), "in")} {
		if err := e.mount(engine.Mount{Volume: "v", Path: p}); err != nil {
			t.Errorf("a mount at %s, in a folder only root changes, was refused: %v", p, err)
			continue
		}
		if dest, err := os.Readlink(p); err != nil || dest != vol {
			t.Errorf("the mount at %s leads to %q (%v), want %s", p, dest, err, vol)
		}
		if err := e.mount(engine.Mount{Volume: "v", Path: p}); err != nil {
			t.Errorf("a second sandbox that mounts the same volume at %s was refused: %v", p, err)
		}
	}
}
