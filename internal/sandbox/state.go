package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// stateFile is what is kept on disk. It holds no environment variables or
// other values a sandbox was given: those may be secrets.
type stateFile struct {
	Version int `json:"version"`
	// Daemon is the mark this daemon puts on its containers (LabelDaemon),
	// and Folder the data folder that the mark belongs to (folderID). A
	// state file of 0.4.1 or earlier has neither, and one of the first build
	// with a mark has no Folder. CopiedFrom is the mark of the folder that
	// this one is a copy of, if it is one.
	Daemon     string        `json:"daemon,omitempty"`
	Folder     string        `json:"folder,omitempty"`
	CopiedFrom string        `json:"copied_from,omitempty"`
	Sandboxes  []*record     `json:"sandboxes"`
	Snapshots  []*snapRecord `json:"snapshots,omitempty"`
	Pools      []*poolRecord `json:"pools,omitempty"`
	// Discarded are snapshot ids whose files must not stay on the engine:
	// snapshots that failed, or were being taken when the daemon stopped
	// (the zero time). They are named here before the engine is asked to
	// save anything, so files can never exist that nothing knows about.
	Discarded map[string]time.Time `json:"discarded,omitempty"`
}

func loadState(path string) (stateFile, error) {
	var st stateFile
	if path == "" {
		return st, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("the state file %s is damaged: %w", path, err)
	}
	return st, nil
}

// Mark gives the mark of the daemon whose state file is at path: the label
// boxfork.daemon of each container it makes. It settles the mark first, as
// settleMark has it, and writes the state file if the mark or its folder
// changed. A daemon reads it before its first container, the trial one of
// Detect, so that a start removes that container too if it is left over.
// copiedFrom is the mark it replaced because the state file is a copy made
// in another folder; it is empty when nothing was replaced now.
func Mark(path string) (mark, copiedFrom string, err error) {
	st, err := loadState(path)
	if err != nil {
		return "", "", err
	}
	copiedFrom, changed, err := settleMark(&st, path)
	if err != nil || !changed {
		return st.Daemon, copiedFrom, err
	}
	if st.Version == 0 {
		st.Version = 1
	}
	return st.Daemon, copiedFrom, writeState(path, st)
}

// settleMark gives the state file at path a mark of the data folder it is
// in. A file with no mark gets a new one. A file whose mark was made in
// another folder is a copy: it gets a new mark, and the old one goes to
// CopiedFrom, because the daemon of that folder still puts the old one on
// its containers. A file of the first build with a mark has no folder yet,
// and keeps its mark. changed is whether st changed.
func settleMark(st *stateFile, path string) (copiedFrom string, changed bool, err error) {
	here := ""
	if path != "" {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", false, err
		}
		here = folderID(dir)
	}
	switch {
	case st.Daemon == "":
		st.Daemon, st.Folder = randID(""), here
		return "", true, nil
	case here == "" || st.Folder == here:
		return "", false, nil
	case st.Folder == "":
		st.Folder = here
		return "", true, nil
	}
	copiedFrom = st.Daemon
	st.Daemon, st.Folder, st.CopiedFrom = randID(""), here, copiedFrom
	return copiedFrom, true, nil
}

// save writes the state file. The caller holds m.mu.
func (m *Manager) save() error {
	path := m.cfg.StatePath
	if path == "" {
		return nil
	}
	if !m.loaded {
		// A save before New has loaded the records would write a state file
		// without them, and the next start would remove their containers.
		return errSaveBeforeLoad
	}
	st := stateFile{Version: 1, Daemon: m.daemon, Folder: m.folder, CopiedFrom: m.copiedFrom, Sandboxes: make([]*record, 0, len(m.boxes))}
	for _, rec := range m.boxes {
		st.Sandboxes = append(st.Sandboxes, rec)
	}
	sort.Slice(st.Sandboxes, func(i, j int) bool { return st.Sandboxes[i].ID < st.Sandboxes[j].ID })
	for _, snap := range m.snaps {
		st.Snapshots = append(st.Snapshots, snap)
	}
	sort.Slice(st.Snapshots, func(i, j int) bool { return st.Snapshots[i].ID < st.Snapshots[j].ID })
	for _, pool := range m.pools {
		st.Pools = append(st.Pools, pool)
	}
	sort.Slice(st.Pools, func(i, j int) bool { return st.Pools[i].ID < st.Pools[j].ID })
	st.Discarded = m.trash
	return writeState(path, st)
}

// writeState writes a state file whole, or leaves the one before.
func writeState(path string, st stateFile) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Write beside the file and rename: a crash leaves the old state or the
	// new one, never half of either.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	// On disk before the rename, or a power cut could leave an empty file
	// under the real name.
	serr := tmp.Sync()
	cerr := tmp.Close()
	if werr != nil || serr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, serr, cerr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// ErrLocked reports a lock that another process holds.
var ErrLocked = errors.New("another process holds the lock")

// lockFile is the file of the lock of a data folder.
const lockFile = "daemon.lock"

// LockFolder takes the lock of the data folder of the state file at path,
// for as long as the daemon runs: keep the file that it returns open. Two
// daemons on one data folder have one mark, and each removes the containers
// of the other at its start; so the second one does not start.
func LockFolder(path string) (*os.File, error) {
	f, err := Lock(filepath.Join(filepath.Dir(path), lockFile))
	if errors.Is(err, ErrLocked) {
		return nil, fmt.Errorf("another daemon uses the data directory %s: two daemons on one data directory remove the sandboxes of each other, so this one does not start. Give each daemon a data directory of its own (--data-dir): %w", filepath.Dir(path), ErrLocked)
	}
	return f, err
}

// errSaveBeforeLoad refuses a write of the state file before New has
// loaded its records.
var errSaveBeforeLoad = errors.New("the state file is not written before the daemon has loaded its records")
