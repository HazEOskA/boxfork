package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// beside starts a second daemon on the engine of e, with a data folder of
// its own, and its log at the level of warnings in the buffer it returns.
func beside(t *testing.T, e *env, path string) (*Manager, *bytes.Buffer) {
	t.Helper()
	cfg := e.cfg
	cfg.StatePath = path
	logged := &bytes.Buffer{}
	cfg.Log = slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelWarn}))
	m, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return m, logged
}

// Two daemons on one engine, each with a data folder of its own: the steps
// of the tester. Daemon B lists and mounts the volume that daemon A made,
// as before, but it does not delete it: the answer names the mark of A and
// how to delete it. A volume of an earlier build has no mark, and B deletes
// it as before; each daemon deletes its own.
func TestADaemonDoesNotDeleteAVolumeOfAnotherDaemon(t *testing.T) {
	ctx := context.Background()
	a := setup(t, 0, nil)
	mustVolume(t, a.m, "models")
	if v, _ := a.eng.Volume(ctx, "boxfork-vol-models"); v.Labels[LabelDaemon] != a.m.Mark() {
		t.Fatalf("the labels of a new volume: %v", v.Labels)
	}
	b, _ := beside(t, a, filepath.Join(t.TempDir(), "state.json"))
	if got := volumes(t, b); len(got) != 1 || got[0].Name != "models" {
		t.Fatalf("B lists %+v", got)
	}
	sb := mustCreate(t, b, CreateRequest{Volumes: []Mount{{Name: "models", Path: "/models"}}, Timeout: dur(time.Hour)})
	if err := b.Kill(ctx, sb.ID); err != nil {
		t.Fatal(err)
	}
	err := b.DeleteVolume(ctx, "models")
	var foreign *ForeignError
	if !errors.As(err, &foreign) || !strings.Contains(err.Error(), a.m.Mark()) || !strings.Contains(err.Error(), "docker volume rm boxfork-vol-models") {
		t.Fatalf("B deletes the volume of A: %v", err)
	}
	if !slices.Contains(a.eng.VolumeNames(), "boxfork-vol-models") {
		t.Fatal("the volume of A is gone")
	}

	a.eng.AddVolume("boxfork-vol-old", map[string]string{LabelManaged: "true", LabelVolume: "old"})
	if err := b.DeleteVolume(ctx, "old"); err != nil {
		t.Fatalf("B deletes a volume of an earlier build: %v", err)
	}
	mustVolume(t, b, "own")
	if err := b.DeleteVolume(ctx, "own"); err != nil {
		t.Fatalf("B deletes its own volume: %v", err)
	}
	if err := a.m.DeleteVolume(ctx, "models"); err != nil {
		t.Fatalf("A deletes its own volume: %v", err)
	}
}

// A default volume is made during New, before any client can ask for one.
// No container mounts it here: the engine's in-use check must not hide a
// missing mark of its daemon.
func TestADaemonDoesNotDeleteADefaultVolumeOfAnotherDaemon(t *testing.T) {
	ctx := context.Background()
	a := setup(t, 0, func(cfg *Config) {
		cfg.DefaultVolumes = []Mount{{Name: "startup", Path: "/models", ReadOnly: true}}
	})
	before, err := a.eng.Volume(ctx, "boxfork-vol-startup")
	if err != nil {
		t.Fatal(err)
	}
	before.Labels = maps.Clone(before.Labels)
	if a.m.Mark() == "" || before.Labels[LabelDaemon] != a.m.Mark() {
		t.Errorf("the default volume has labels %v, want the mark %q", before.Labels, a.m.Mark())
	}
	cfg := a.cfg
	cfg.StatePath = filepath.Join(t.TempDir(), "state.json")
	// B must have no default: otherwise that setting alone refuses the
	// delete, without testing the owner of the volume.
	cfg.DefaultVolumes = nil
	b, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if b.Mark() == "" || b.Mark() == a.m.Mark() {
		t.Fatalf("the marks of A and B: %q and %q", a.m.Mark(), b.Mark())
	}
	if got := a.eng.Containers(); len(got) != 0 {
		t.Fatalf("containers before the delete: %v", got)
	}
	err = b.DeleteVolume(ctx, "startup")
	var foreign *ForeignError
	if !errors.As(err, &foreign) || !strings.Contains(err.Error(), a.m.Mark()) {
		t.Errorf("B deletes the default volume of A: %v", err)
	}
	after, err := a.eng.Volume(ctx, "boxfork-vol-startup")
	if err != nil {
		t.Fatalf("the default volume after the delete of B: %v", err)
	}
	if after.Name != before.Name || !after.CreatedAt.Equal(before.CreatedAt) || !maps.Equal(after.Labels, before.Labels) {
		t.Fatalf("the default volume changed: before %+v, after %+v", before, after)
	}
}

// A restart keeps an existing default volume and gives a new default the
// same mark. Removing the default setting still lets its daemon delete it.
func TestADefaultVolumeKeepsItsMarkAtRestart(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 0, func(cfg *Config) {
		cfg.DefaultVolumes = []Mount{{Name: "first", Path: "/first"}}
	})
	before, err := e.eng.Volume(ctx, "boxfork-vol-first")
	if err != nil {
		t.Fatal(err)
	}
	before.Labels = maps.Clone(before.Labels)
	cfg := e.cfg
	cfg.DefaultVolumes = append(slices.Clone(cfg.DefaultVolumes), Mount{Name: "second", Path: "/second"})
	m, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if m.Mark() == "" || m.Mark() != e.m.Mark() {
		t.Fatalf("the mark after a restart: %q, before %q", m.Mark(), e.m.Mark())
	}
	after, err := e.eng.Volume(ctx, "boxfork-vol-first")
	if err != nil || after.Name != before.Name || !after.CreatedAt.Equal(before.CreatedAt) || !maps.Equal(after.Labels, before.Labels) {
		t.Fatalf("the existing default after a restart: %+v, %v; before %+v", after, err, before)
	}
	for _, name := range []string{"first", "second"} {
		v, err := e.eng.Volume(ctx, volumePrefix+name)
		if err != nil || v.Labels[LabelDaemon] != m.Mark() {
			t.Errorf("default %s after a restart: %+v, %v; want the mark %q", name, v, err, m.Mark())
		}
	}
	cfg.DefaultVolumes = nil
	m, err = New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		if err := m.DeleteVolume(ctx, name); err != nil {
			t.Fatalf("the owner deletes %s after removing its default setting: %v", name, err)
		}
	}
}

// An existing default is not taken over. Volumes of an earlier build keep
// their missing mark; a volume of another daemon keeps that daemon's mark.
func TestDefaultVolumesKeepExistingOwners(t *testing.T) {
	for _, tc := range []struct{ name, mark string }{{"legacy", ""}, {"foreign", "another-daemon"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := setup(t, 0, nil)
			labels := map[string]string{LabelManaged: "true", LabelVolume: "models"}
			if tc.mark != "" {
				labels[LabelDaemon] = tc.mark
			}
			e.eng.AddVolume("boxfork-vol-models", maps.Clone(labels))
			cfg := e.cfg
			cfg.DefaultVolumes = []Mount{{Name: "models", Path: "/models", ReadOnly: true}}
			m, err := New(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got := volumes(t, m); len(got) != 1 || got[0].Name != "models" || got[0].DefaultPath != "/models" {
				t.Fatalf("the existing default is listed as %+v", got)
			}
			sb := mustCreate(t, m, CreateRequest{})
			if !slices.Equal(sb.Volumes, cfg.DefaultVolumes) {
				t.Fatalf("the existing default is mounted as %+v, want %+v", sb.Volumes, cfg.DefaultVolumes)
			}
			if err := m.Kill(ctx, sb.ID); err != nil {
				t.Fatal(err)
			}
			v, err := e.eng.Volume(ctx, "boxfork-vol-models")
			if err != nil || !maps.Equal(v.Labels, labels) {
				t.Fatalf("the existing default has labels %v, %v; want %v", v.Labels, err, labels)
			}
			cfg.StatePath = filepath.Join(t.TempDir(), "state.json")
			cfg.DefaultVolumes = nil
			b, err := New(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			err = b.DeleteVolume(ctx, "models")
			if tc.mark == "" {
				if err != nil || slices.Contains(e.eng.VolumeNames(), "boxfork-vol-models") {
					t.Fatalf("B deletes the unmarked volume as before: %v", err)
				}
			} else {
				var foreign *ForeignError
				if !errors.As(err, &foreign) || !slices.Contains(e.eng.VolumeNames(), "boxfork-vol-models") {
					t.Fatalf("B deletes a volume with another mark: %v", err)
				}
			}
		})
	}
}

// A daemon that sees the mark of another daemon on a container or a volume
// of its engine says so once in its log, and removes nothing.
func TestASecondDaemonIsNamedOnceInTheLog(t *testing.T) {
	a := setup(t, 0, nil)
	s := mustCreate(t, a.m, CreateRequest{Timeout: dur(time.Hour)})
	pathB := filepath.Join(t.TempDir(), "state.json")
	b, logged := beside(t, a, pathB)
	if n := strings.Count(logged.String(), "a second boxfork daemon uses this Docker"); n != 1 || !strings.Contains(logged.String(), "their_marks="+a.m.Mark()) {
		t.Fatalf("%d warnings in the log of B:\n%s", n, logged)
	}
	if out := say(t, a.m, s.ID, "echo here"); out != "here" {
		t.Fatalf("the sandbox of A said %q", out)
	}
	// A volume of B is enough for A to see it.
	mustVolume(t, b, "of-b")
	if err := a.m.Kill(context.Background(), s.ID); err != nil {
		t.Fatal(err)
	}
	_, logged = beside(t, a, a.cfg.StatePath)
	if !strings.Contains(logged.String(), "their_marks="+b.Mark()) {
		t.Fatalf("the log of A:\n%s", logged)
	}
	// One daemon alone says nothing of it.
	e := setup(t, 0, nil)
	mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	_, logged = beside(t, e, e.cfg.StatePath)
	if strings.Contains(logged.String(), "second boxfork daemon") {
		t.Fatalf("one daemon alone warned:\n%s", logged)
	}
}

// What must not change: a state file that is gone, and three starts after
// it. Each container of a sandbox stays: the start leaves the containers
// that it has no record of.
func TestALostStateFileRemovesNoContainerAtThreeStarts(t *testing.T) {
	e := setup(t, 0, nil)
	for range 3 {
		mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	}
	before := containerIDs(e)
	if err := os.Rename(e.cfg.StatePath, e.cfg.StatePath+".lost"); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := New(context.Background(), e.cfg); err != nil {
			t.Fatal(err)
		}
		if got := containerIDs(e); !slices.Equal(got, before) {
			t.Fatalf("start %d without the state file: containers %v, before %v", i+1, got, before)
		}
	}
}

// What must not change: a state file put back from a backup, and a start
// that fails. The state file is the same, and the next start has each
// sandbox. Nothing writes the state file before the records are loaded.
func TestAStartThatFailsLeavesTheStateFileAsItWas(t *testing.T) {
	ctx := context.Background()
	e := setup(t, 0, nil)
	s := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	backup, err := os.ReadFile(e.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	if err := os.WriteFile(e.cfg.StatePath, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what string
		set  func(cfg *Config)
	}{
		{"a default volume whose name the engine has for another volume", func(cfg *Config) {
			cfg.DefaultVolumes = []Mount{{Name: "taken", Path: "/t"}}
			e.eng.AddVolume("boxfork-vol-taken", nil)
		}},
		{"the engine cannot list the containers", func(cfg *Config) { e.eng.SetFail("List", errors.New("engine down")) }},
	} {
		cfg := e.cfg
		c.set(&cfg)
		before := sha256.Sum256(backup)
		if _, err := New(ctx, cfg); err == nil {
			t.Fatalf("%s: the start did not fail", c.what)
		}
		after, err := os.ReadFile(e.cfg.StatePath)
		if err != nil || sha256.Sum256(after) != before {
			t.Fatalf("%s: the start that failed changed the state file", c.what)
		}
		e.eng.SetFail("List", nil)
	}
	m, err := New(ctx, e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if out := say(t, m, s.ID, "echo here"); out != "here" {
		t.Fatalf("the sandbox of the backup said %q", out)
	}
	// The rule itself: a save before the load is refused.
	m2 := &Manager{cfg: Config{StatePath: e.cfg.StatePath}, boxes: map[string]*record{}}
	if err := m2.save(); !errors.Is(err, errSaveBeforeLoad) {
		t.Fatalf("a save before the load: %v", err)
	}
}

// One daemon for one data folder: a second one on it does not start.
func TestASecondDaemonOnOneDataFolderDoesNotStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	first, err := LockFolder(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockFolder(path); !errors.Is(err, ErrLocked) || !strings.Contains(err.Error(), "--data-dir") {
		t.Fatalf("a second daemon on the data folder: %v", err)
	}
	first.Close()
	again, err := LockFolder(path)
	if err != nil {
		t.Fatalf("after the first daemon stopped: %v", err)
	}
	again.Close()
}
