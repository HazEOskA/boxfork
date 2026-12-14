package sandbox

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"boxfork/internal/engine"
	"boxfork/internal/engine/enginetest"
	"boxfork/internal/gpu"
)

// sameFolder makes the state file at path the one of the folder it is in,
// as for a restart of its daemon there, where a test put it in a new folder.
func sameFolder(path string) error {
	st, err := loadState(path)
	if err != nil {
		return err
	}
	st.Folder = folderID(filepath.Dir(path))
	return writeState(path, st)
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustMark(t *testing.T, path string) (mark, copiedFrom string) {
	t.Helper()
	mark, copiedFrom, err := Mark(path)
	if err != nil || mark == "" {
		t.Fatalf("the mark of %s: %q, %v", path, mark, err)
	}
	return mark, copiedFrom
}

// The mark belongs to one data folder: it stays over a restart, a move of
// the folder and an upgrade, and a copy of the folder gets a mark of its own.
func TestTheMarkStaysWithItsDataFolder(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "one", "state.json")
	first, copied := mustMark(t, path)
	if copied != "" {
		t.Fatalf("a new folder is a copy of %q", copied)
	}
	if again, _ := mustMark(t, path); again != first {
		t.Fatalf("a restart: %q, then %q", first, again)
	}
	moved := filepath.Join(root, "moved", "state.json")
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(moved)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Dir(path), filepath.Dir(moved)); err != nil {
		t.Fatal(err)
	}
	if got, copied := mustMark(t, moved); got != first || copied != "" {
		t.Fatalf("a move of the folder: %q (copy of %q), want %q", got, copied, first)
	}

	b, err := os.ReadFile(moved)
	if err != nil {
		t.Fatal(err)
	}
	copyOf := filepath.Join(root, "copy", "state.json")
	writeFile(t, copyOf, string(b))
	second, copied := mustMark(t, copyOf)
	if second == first || copied != first {
		t.Fatalf("a copy of the folder has the mark %q, a copy of %q; the original has %q", second, copied, first)
	}
	if again, copied := mustMark(t, copyOf); again != second || copied != "" {
		t.Fatalf("a restart of the copy: %q (copy of %q), want %q", again, copied, second)
	}
	if got, _ := mustMark(t, moved); got != first {
		t.Fatalf("the original after the copy: %q, want %q", got, first)
	}

	// The first build with a mark wrote no folder: an upgrade keeps its mark.
	earlier := filepath.Join(root, "earlier", "state.json")
	writeFile(t, earlier, `{"version":1,"daemon":"earliermark","sandboxes":[]}`)
	if got, copied := mustMark(t, earlier); got != "earliermark" || copied != "" {
		t.Fatalf("an upgrade from the first build with a mark: %q (copy of %q)", got, copied)
	}
	// 0.4.1 wrote no mark.
	old := filepath.Join(root, "old", "state.json")
	writeFile(t, old, `{"version":1,"sandboxes":[]}`)
	if got, _ := mustMark(t, old); got == first || got == second {
		t.Fatalf("a state file of 0.4.1 got the mark %q of another folder", got)
	}
}

// A copy of a data folder runs beside its original on one engine, as a
// backup or a test of an upgrade can do. The copy removes no sandbox that
// the original makes after the copy.
func TestACopyOfADataFolderLeavesTheNewSandboxesOfTheOriginal(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 0, nil)
	mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	b, err := os.ReadFile(e.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	copied := e.cfg
	copied.StatePath = filepath.Join(t.TempDir(), "state.json")
	writeFile(t, copied.StatePath, string(b))
	other, err := New(ctx, copied)
	if err != nil {
		t.Fatal(err)
	}
	if other.Mark() == e.m.Mark() {
		t.Fatalf("the copy has the mark of its original, %s", e.m.Mark())
	}

	z := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	if out := say(t, e.m, z.ID, "echo work"); out != "work" {
		t.Fatalf("the new sandbox said %q", out)
	}
	if _, err := New(ctx, copied); err != nil {
		t.Fatal(err)
	}
	if cs := containersOf(e, z.ID); len(cs) != 1 {
		t.Fatalf("after a restart of the copy, the new sandbox of the original has %d containers", len(cs))
	}
	if got := e.m.Reconcile(ctx); len(got) != 0 {
		t.Fatalf("the original lost %v", got)
	}
	if out := say(t, e.m, z.ID, "echo still"); out != "still" {
		t.Fatalf("the new sandbox said %q", out)
	}
}

// start starts a container on the test engine as an earlier build, another
// daemon or a person can have made it.
func start(t *testing.T, e *env, spec engine.CreateSpec) string {
	t.Helper()
	id, err := e.eng.Create(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.eng.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	return id
}

// A container that a start leaves alone and that holds what a call waits
// for is named in the refusal, with the command that removes it: the daemon
// will never remove it.
func TestARefusalNamesTheContainerLeftAloneThatHoldsItsObject(t *testing.T) {
	ctx := context.Background()
	old := map[string]string{LabelManaged: "true", LabelID: "sbx_old", LabelGPUs: ""}
	says := func(t *testing.T, err error, id string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), shortID(id)) || !strings.Contains(err.Error(), "docker rm -f "+shortID(id)) || !strings.Contains(err.Error(), "does not remove") {
			t.Fatalf("the refusal does not name the container %s and how to remove it: %v", shortID(id), err)
		}
	}

	t.Run("a volume", func(t *testing.T) {
		e := setup(t, 0, nil)
		mustVolume(t, e.m, "vold")
		id := start(t, e, engine.CreateSpec{Name: "boxfork-sbx_old", Labels: old, Mounts: []engine.Mount{{Volume: volumePrefix + "vold", Path: "/data"}}})
		m2, err := New(ctx, e.cfg)
		if err != nil {
			t.Fatal(err)
		}
		err = m2.DeleteVolume(ctx, "vold")
		var inUse *InUseError
		if !errors.As(err, &inUse) {
			t.Fatalf("the delete of the volume: %v", err)
		}
		says(t, err, id)
	})

	t.Run("a snapshot", func(t *testing.T) {
		e := setup(t, 0, nil)
		sb := mustCreate(t, e.m, CreateRequest{})
		snap, err := e.m.Snapshot(ctx, sb.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		id := start(t, e, engine.CreateSpec{Name: "boxfork-sbx_old", Image: snapshotRef(snap.ID), Labels: old})
		m2, err := New(ctx, e.cfg)
		if err != nil {
			t.Fatal(err)
		}
		err = m2.DeleteSnapshot(ctx, snap.ID)
		var inUse *InUseError
		if !errors.As(err, &inUse) {
			t.Fatalf("the delete of the snapshot: %v", err)
		}
		says(t, err, id)
	})

	t.Run("a GPU", func(t *testing.T) {
		e := setup(t, 1, nil)
		labels := map[string]string{LabelManaged: "true", LabelID: "sbx_old", LabelGPUs: "GPU-a"}
		id := start(t, e, engine.CreateSpec{Name: "boxfork-sbx_old", Labels: labels})
		m2, err := New(ctx, e.cfg)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m2.Create(ctx, CreateRequest{GPU: &gpu.Request{Count: 1}})
		var unavailable *gpu.ErrUnavailable
		if !errors.As(err, &unavailable) {
			t.Fatalf("a create with a GPU: %v", err)
		}
		says(t, err, id)
	})
}

// A daemon that stopped in the middle of its check of gVisor leaves the
// trial container. It has the mark of the daemon, so the next start
// removes it.
func TestAStartRemovesTheTrialContainerThatItsDaemonLeft(t *testing.T) {
	ctx := context.Background()
	helper := func(string) ([]byte, error) { return []byte("helper"), nil }
	path := filepath.Join(t.TempDir(), "state.json")
	mark, _ := mustMark(t, path)
	eng := enginetest.New("ubuntu:24.04")
	eng.Runtimes = []string{"runc", RuntimeGVisor}
	eng.SetFail("Remove", errors.New("the daemon stopped"))
	_, _ = Detect(ctx, eng, "auto", "ubuntu:24.04", mark, helper)
	if n := len(eng.Containers()); n != 1 {
		t.Fatalf("%d trial containers left, want 1", n)
	}
	eng.SetFail("Remove", nil)
	if again, _ := mustMark(t, path); again != mark {
		t.Fatalf("the next start has the mark %q, want %q", again, mark)
	}
	if _, err := New(ctx, Config{Engine: eng, Helper: helper, StatePath: path}); err != nil {
		t.Fatal(err)
	}
	if n := len(eng.Containers()); n != 0 {
		t.Fatalf("the start left %d trial containers", n)
	}
}

// A record proves that its container is the daemon's own, also one of 0.4.1
// with no mark. A start that drops the record removes that container.
func TestAStartRemovesTheContainerOfARecordItDrops(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 0, nil)
	sb := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	c := containersOf(e, sb.ID)[0]
	e.eng.Restyle(c.ID, "boxfork-"+sb.ID, map[string]string{LabelManaged: "true", LabelID: sb.ID, LabelGPUs: ""})
	st, err := loadState(e.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	st.Daemon, st.Folder = "", ""
	if err := writeState(e.cfg.StatePath, st); err != nil {
		t.Fatal(err)
	}
	// It stopped while the daemon was down.
	e.eng.Stop(c.ID)
	m2, err := New(ctx, e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Get(sb.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the sandbox whose container stopped: %v", err)
	}
	if left := containerIDs(e); len(left) != 0 {
		t.Fatalf("the start left the container of the record it dropped: %v", left)
	}
}

// The mark is the label of each container of the daemon, and the warning for
// a container that a start leaves alone gives its mark and the daemon's.
func TestTheWarningForAContainerLeftAloneGivesTheTwoMarks(t *testing.T) {
	ctx := context.Background()
	var logged bytes.Buffer
	e := setup(t, 0, func(c *Config) {
		c.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn}))
	})
	sb := mustCreate(t, e.m, CreateRequest{})
	if got := containersOf(e, sb.ID)[0].Spec.Labels[LabelDaemon]; got != e.m.Mark() || got == "" {
		t.Fatalf("the label of the container is %q, the mark of the daemon %q", got, e.m.Mark())
	}
	id := start(t, e, engine.CreateSpec{Name: "boxfork-theirs", Labels: map[string]string{LabelManaged: "true", LabelID: "sbx_theirs", LabelDaemon: "theirmark"}})
	if _, err := New(ctx, e.cfg); err != nil {
		t.Fatal(err)
	}
	var line string
	for _, l := range strings.Split(logged.String(), "\n") {
		if strings.Contains(l, id) {
			line = l
		}
	}
	if !strings.Contains(line, "its_mark=theirmark") || !strings.Contains(line, "mark="+e.m.Mark()) {
		t.Fatalf("the warning for the container left alone: %q", line)
	}
}
