package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"boxfork/internal/sandbox"
)

// The test engine's session is a scripted program: it echoes what is typed
// and ends on the line "exit <code>". So a run whose input is that line
// shows what a person sees at the end of a program: the output, the status
// and the lines that say where the work is.

// The first run of an image and a setup line does the setup, keeps the
// result as a snapshot of its own, starts the program, and gives the
// program's status.
func TestRunDoesTheSetupAndKeepsItAsASnapshot(t *testing.T) {
	c := newCLI(t)
	o := c.runWith("exit 7\n", "run", "--no-copy", "--image", "python:3.12",
		"--setup", "echo installed-here", "--", "the-program")
	if o.status != 7 {
		t.Fatalf("status %d, want the program's 7\nstdout: %q\nstderr: %q", o.status, o.stdout, o.stderr)
	}
	// The output of the setup is progress, so it goes to the error output:
	// the output of the command belongs to the program that ran.
	if !strings.Contains(o.stderr, "installed-here") {
		t.Errorf("the output of the setup did not reach the person; stderr: %q", o.stderr)
	}
	if strings.Contains(o.stdout, "installed-here") {
		t.Errorf("the output of the setup is in the output of the command; stdout: %q", o.stdout)
	}
	// One sandbox, from the image, and it is kept.
	list := c.d.Manager.List()
	if len(list) != 1 || list[0].Image != "python:3.12" {
		t.Fatalf("sandboxes after a run: %+v", list)
	}
	id := list[0].ID
	if !strings.Contains(o.stderr, id) {
		t.Errorf("the end did not name the sandbox that is kept; stderr: %q", o.stderr)
	}
	// One snapshot, marked as the cache of this setup, and the mark is not a
	// name that a person gives.
	snaps := c.d.Manager.ListSnapshots()
	if len(snaps) != 1 {
		t.Fatalf("snapshots after a run: %+v", snaps)
	}
	if got := snaps[0].Metadata["boxfork.run.setup"]; got == "" {
		t.Errorf("the snapshot has no mark of the setup: %v", snaps[0].Metadata)
	}
	if got := snaps[0].Metadata["boxfork.run.recipe"]; got != "" {
		t.Errorf("a run without a recipe named one: %q", got)
	}
}

// The second run of the same image and setup line creates its sandbox from
// the snapshot that the first run kept, and does no setup.
func TestRunUsesTheSnapshotOfTheSetupAgain(t *testing.T) {
	c := newCLI(t)
	args := []string{"run", "--no-copy", "--image", "python:3.12", "--setup", "echo installed-here", "--", "the-program"}
	first := c.runWith("exit 0\n", args...)
	if first.status != 0 {
		t.Fatalf("the first run: %+v", first)
	}
	second := c.runWith("exit 0\n", args...)
	if second.status != 0 {
		t.Fatalf("the second run: %+v", second)
	}
	if strings.Contains(second.stderr, "installed-here") {
		t.Errorf("the second run did the setup again; stderr: %q", second.stderr)
	}
	if snaps := c.d.Manager.ListSnapshots(); len(snaps) != 1 {
		t.Errorf("the second run made a second cache: %+v", snaps)
	}
	list := c.d.Manager.List()
	if len(list) != 2 {
		t.Fatalf("sandboxes after two runs: %+v", list)
	}
	snap := c.d.Manager.ListSnapshots()[0].ID
	for _, sb := range list {
		if sb.Snapshot != snap && sb.ID == list[1].ID {
			t.Errorf("the second run did not start from the cache: %+v", sb)
		}
	}
}

// --fresh ignores the cache and keeps a new one.
func TestRunFreshDoesTheSetupAgain(t *testing.T) {
	c := newCLI(t)
	args := []string{"run", "--no-copy", "--image", "python:3.12", "--setup", "echo installed-here", "--", "the-program"}
	if o := c.runWith("exit 0\n", args...); o.status != 0 {
		t.Fatalf("the first run: %+v", o)
	}
	o := c.runWith("exit 0\n", append([]string{"run", "--fresh"}, args[1:]...)...)
	if o.status != 0 {
		t.Fatalf("the run with --fresh: %+v", o)
	}
	if !strings.Contains(o.stderr, "installed-here") {
		t.Errorf("--fresh did not do the setup again; stderr: %q", o.stderr)
	}
	if snaps := c.d.Manager.ListSnapshots(); len(snaps) != 2 {
		t.Errorf("--fresh kept no new cache: %+v", snaps)
	}
}

// A setup that fails stops the run, and nothing of it is kept: no cache
// that would make the next run start from a sandbox where the program is
// not installed, and no sandbox.
func TestRunKeepsNothingWhenTheSetupFails(t *testing.T) {
	c := newCLI(t)
	o := c.run("run", "--no-copy", "--image", "python:3.12", "--setup", "echo no-space >&2; exit 9", "--", "the-program")
	if o.status != 1 {
		t.Fatalf("status %d, want 1\nstdout: %q\nstderr: %q", o.status, o.stdout, o.stderr)
	}
	if !strings.Contains(o.stderr, "no-space") {
		t.Errorf("the error output of the setup did not reach the person: %q", o.stderr)
	}
	if !strings.Contains(o.stderr, "9") {
		t.Errorf("the message does not give the status of the setup: %q", o.stderr)
	}
	if snaps := c.d.Manager.ListSnapshots(); len(snaps) != 0 {
		t.Errorf("a failed setup was kept as a cache: %+v", snaps)
	}
	if list := c.d.Manager.List(); len(list) != 0 {
		t.Errorf("a failed setup left a sandbox: %+v", list)
	}
}

// An image with no setup line needs no cache at all: the image is the
// cache.
func TestRunWithoutASetupKeepsNoSnapshot(t *testing.T) {
	c := newCLI(t)
	o := c.runWith("exit 0\n", "run", "--no-copy", "--image", "python:3.12", "--", "the-program")
	if o.status != 0 {
		t.Fatalf("a run without a setup: %+v", o)
	}
	if snaps := c.d.Manager.ListSnapshots(); len(snaps) != 0 {
		t.Errorf("a run without a setup kept a snapshot: %+v", snaps)
	}
	if list := c.d.Manager.List(); len(list) != 1 || list[0].Image != "python:3.12" {
		t.Fatalf("sandboxes: %+v", list)
	}
}

// The tests below are of a daemon of the process isolation mode. A sandbox
// there is a folder and a user of its own, and it runs the programs of the
// container the daemon runs in. They use the stub, whose sandboxes report
// that mode and a folder as their workdir: the test daemon has the paths of
// this machine, and a run must write nothing outside the folder of its
// sandbox.

// processStub is the stub as a daemon of the process isolation mode.
func processStub(t *testing.T, set func(*stub)) (*cli, *stub) {
	t.Helper()
	return newStub(t, func(s *stub) {
		s.process = true
		if set != nil {
			set(s)
		}
	})
}

// A recipe runs against such a daemon: the sandbox has the one image of the
// mode, nothing is installed and no snapshot is kept, the project goes to
// work in the folder of the sandbox, the program starts there, and the end
// prints the command that gets the work from there.
func TestRunInTheProcessModePutsTheProjectInTheFolderOfTheSandbox(t *testing.T) {
	c, s := processStub(t, nil)
	o := c.run("run", "--dir", project(t), "claude")
	if o.status != 0 {
		t.Fatalf("a run of a recipe against a daemon of the process isolation mode: %+v", o)
	}
	var made struct {
		Image string `json:"image"`
	}
	if err := json.Unmarshal([]byte(s.body("/v1/sandboxes")), &made); err != nil {
		t.Fatal(err)
	}
	if made.Image != sandbox.ProcessImage {
		t.Errorf("the sandbox was asked for the image %q, want %q, the one image of the mode", made.Image, sandbox.ProcessImage)
	}
	if got := s.setups(); len(got) != 0 {
		t.Errorf("a run ran a setup line in the sandbox, and such a sandbox installs nothing as root: %q", got)
	}
	if got := s.snaps(); len(got) != 0 {
		t.Errorf("a run with no setup kept a snapshot: %q", got)
	}
	if got := s.looked(); !reflect.DeepEqual(got, []string{"claude"}) {
		t.Errorf("the run looked for %q on the PATH of the sandbox, want the program of the recipe", got)
	}
	work := stubFolder("sbx_stub0") + "/work"
	paths := s.paths()
	sort.Strings(paths)
	want := []string{work + "/.hidden", work + "/main.py", work + "/pkg/lib.py", work + "/run.sh"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("the files went to %v, want %v", paths, want)
	}
	var session struct {
		Cwd  string   `json:"cwd"`
		Argv []string `json:"argv"`
	}
	if err := json.Unmarshal([]byte(s.body("/shell")), &session); err != nil {
		t.Fatal(err)
	}
	if session.Cwd != work || !reflect.DeepEqual(session.Argv, []string{"claude"}) {
		t.Errorf("the session starts %v in %q, want claude in %q", session.Argv, session.Cwd, work)
	}
	if !strings.Contains(o.stderr, "boxfork cp sbx_stub0:"+work+" work-sbx_stub0") {
		t.Errorf("the end does not print the command that gets the work from %s: %q", work, o.stderr)
	}
}

// A program that the container does not have stops the run before the
// project is copied. The message names the program and what to install,
// and nothing of the run is left.
func TestRunInTheProcessModeSaysWhichProgramIsMissing(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"a recipe", []string{"claude"}, []string{`"claude" is not on the PATH of the sandbox`, "install Claude Code in the container that the daemon runs in", "npm install -g @anthropic-ai/claude-code@latest"}},
		{"a program of its own", []string{"--image", sandbox.ProcessImage, "--", "the-tool", "--flag"}, []string{`"the-tool" is not on the PATH of the sandbox`, "install it in the container that the daemon runs in"}},
		// A shell finds its own command cd, and answers with the name and
		// not with a path; the session finds no program of that name.
		{"a command of the shell", []string{"--image", sandbox.ProcessImage, "--", "cd", "/"}, []string{`"cd" is not on the PATH of the sandbox`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s := processStub(t, func(s *stub) {
				s.missing = map[string]bool{"claude": true, "the-tool": true}
				s.own = map[string]bool{"cd": true}
			})
			o := c.run(append([]string{"run", "--dir", project(t)}, tc.args...)...)
			if o.status != 1 {
				t.Fatalf("status %d, want 1\nstdout: %q\nstderr: %q", o.status, o.stdout, o.stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(o.stderr, want) {
					t.Errorf("the message does not say %q: %q", want, o.stderr)
				}
			}
			if got := s.paths(); len(got) != 0 {
				t.Errorf("the project was copied for a program that is not there: %v", got)
			}
			for _, r := range s.all() {
				if strings.HasSuffix(r.path, "/shell") {
					t.Errorf("a session was opened for a program that is not there")
				}
			}
			if made, killed := s.ids(), s.kills(); len(made) != 1 || !reflect.DeepEqual(made, killed) {
				t.Errorf("the run made %v and removed %v: a run whose program never started leaves nothing", made, killed)
			}
		})
	}
}

// Two programs are looked up by the session and not before it: one of the
// project, which is not copied yet when the run looks, and any program of a
// run whose --env gives PATH, a value that goes into no other request.
func TestRunInTheProcessModeLeavesTwoLookUpsToTheSession(t *testing.T) {
	for name, args := range map[string][]string{
		"a program of the project": {"--image", sandbox.ProcessImage, "--", "./run.sh"},
		"a PATH of --env":          {"--env", "PATH=/opt/tools/bin", "--image", sandbox.ProcessImage, "--", "the-tool"},
	} {
		t.Run(name, func(t *testing.T) {
			c, s := processStub(t, func(s *stub) { s.missing = map[string]bool{"./run.sh": true, "the-tool": true} })
			o := c.run(append([]string{"run", "--dir", project(t)}, args...)...)
			if o.status != 0 {
				t.Fatalf("the run: %+v", o)
			}
			if got := s.looked(); len(got) != 0 {
				t.Errorf("the run looked for %q before the session", got)
			}
			if got := s.paths(); len(got) != 4 {
				t.Errorf("the project did not go in: %v", got)
			}
		})
	}
}

// The person is told one time, at the start of a run, that a sandbox of the
// process isolation mode shares the kernel. A run on another daemon does not
// say it.
func TestRunSaysOneTimeThatTheProcessModeSharesTheKernel(t *testing.T) {
	const said = "the sandbox shares the kernel of this container, so a run here is for your own code and an agent that you trust"
	c, _ := processStub(t, nil)
	o := c.run("run", "--no-copy", "claude")
	if o.status != 0 {
		t.Fatalf("the run: %+v", o)
	}
	if n := strings.Count(o.stderr, said); n != 1 {
		t.Errorf("the run said it %d times, want 1: %q", n, o.stderr)
	}
	if first, _, _ := strings.Cut(o.stderr, "\n"); !strings.Contains(first, said) {
		t.Errorf("it is not the first line of the run: %q", o.stderr)
	}
	c, _ = newStub(t, nil)
	o = c.run("run", "--no-copy", "--image", "python:3.12", "--", "the-program")
	if o.status != 0 || strings.Contains(o.stderr, "kernel") {
		t.Errorf("a run on a daemon of another mode said it, or failed: %+v", o)
	}
}

// A setup line of the person runs in such a sandbox, before the project is
// copied, and its result is the cache of the next run of the same line, as
// on a daemon with images.
func TestRunInTheProcessModeKeepsTheSetupAsTheCache(t *testing.T) {
	const line = "pip install --user the-tool"
	args := []string{"run", "--dir", project(t), "--image", sandbox.ProcessImage, "--setup", line, "--", "the-tool"}
	c, s := processStub(t, nil)
	if o := c.run(args...); o.status != 0 {
		t.Fatalf("the first run: %+v", o)
	}
	if got := s.setups(); !reflect.DeepEqual(got, []string{line}) {
		t.Errorf("the setups that ran: %q", got)
	}
	marks := s.marks()
	mark := cacheMark(sandbox.ProcessImage, line)
	if len(marks) != 1 || marks[0][cacheKey] != mark {
		t.Fatalf("the marks of the snapshots: %v, want one with %s", marks, mark)
	}
	snapshot, firstFile := -1, -1
	for i, r := range s.all() {
		switch {
		case strings.HasSuffix(r.path, "/snapshot") && snapshot < 0:
			snapshot = i
		case r.method == "PUT" && firstFile < 0:
			firstFile = i
		}
	}
	if snapshot < 0 || firstFile < 0 || snapshot > firstFile {
		t.Errorf("the snapshot (request %d) was not taken before the project went in (request %d)", snapshot, firstFile)
	}

	// The next run of the same line starts from that snapshot.
	c, s = processStub(t, func(s *stub) {
		s.have = []sandbox.Snapshot{{ID: "snap_cache", Metadata: map[string]string{cacheKey: mark}}}
	})
	if o := c.run(args...); o.status != 0 {
		t.Fatalf("the second run: %+v", o)
	}
	var made struct {
		Snapshot string `json:"snapshot"`
	}
	if err := json.Unmarshal([]byte(s.body("/v1/sandboxes")), &made); err != nil {
		t.Fatal(err)
	}
	if made.Snapshot != "snap_cache" {
		t.Errorf("the second run started from %q, want the cache snap_cache", made.Snapshot)
	}
	if got := s.setups(); len(got) != 0 {
		t.Errorf("the second run did the setup again: %q", got)
	}
}

// A daemon of the mode from an earlier build refuses a session in the copy
// of a project. The run then says to upgrade the daemon, and not that the
// address holds no session, which a terminal there disproves.
func TestRunInTheProcessModeNamesADaemonOfAnEarlierBuild(t *testing.T) {
	c, s := processStub(t, func(s *stub) { s.unsupported = true })
	o := c.run("run", "--dir", project(t), "claude")
	if o.status != 1 {
		t.Fatalf("status %d, want 1\nstdout: %q\nstderr: %q", o.status, o.stdout, o.stderr)
	}
	if !strings.Contains(o.stderr, "of an earlier build starts no program in the copy of a project; upgrade the daemon") || strings.Contains(o.stderr, "this address holds none") {
		t.Errorf("the refusal does not say to upgrade the daemon: %q", o.stderr)
	}
	if made, killed := s.ids(), s.kills(); len(made) != 1 || !reflect.DeepEqual(made, killed) {
		t.Errorf("the run made %v and removed %v: a run whose program never started leaves nothing", made, killed)
	}
}

// A file whose name holds a control character stays in the sandbox, so it
// is work that only the sandbox holds, and --rm does not remove it.
func TestRunKeepsTheSandboxWhereANameWithAControlCharacterStayed(t *testing.T) {
	c, s := newStub(t, func(s *stub) {
		s.work = map[string]string{"/work/kept.txt": "a\n", "/work/x\x1b]0;title\x07": "b\n"}
	})
	out := filepath.Join(t.TempDir(), "out")
	o := c.run("run", "--no-copy", "--out", out, "--rm", "--image", "python:3.12", "--", "the-program")
	if o.status != 0 {
		t.Fatalf("the run: %+v", o)
	}
	if got := s.kills(); len(got) != 0 {
		t.Errorf("--rm removed %v, and a file of the work was only in it", got)
	}
	if !strings.Contains(o.stderr, "1 entries did not come back") || strings.Contains(o.stderr, "\x1b]0;") {
		t.Errorf("the run does not say what stayed, escaped: %q", o.stderr)
	}
	if names := entriesOf(t, out); !reflect.DeepEqual(names, []string{"kept.txt"}) {
		t.Errorf("the work on the disk is %v, want kept.txt alone", names)
	}
}

// --out reads the work where it is in such a sandbox, and --rm then removes
// the sandbox, as on a daemon with images.
func TestRunInTheProcessModeBringsTheWorkOutOfTheFolder(t *testing.T) {
	work := stubFolder("sbx_stub0") + "/work"
	c, s := processStub(t, func(s *stub) { s.work = map[string]string{work + "/made-by-agent.txt": "agent was here\n"} })
	out := filepath.Join(t.TempDir(), "out")
	o := c.run("run", "--no-copy", "--out", out, "--rm", "claude")
	if o.status != 0 {
		t.Fatalf("the run: %+v", o)
	}
	got, err := os.ReadFile(filepath.Join(out, "made-by-agent.txt"))
	if err != nil || string(got) != "agent was here\n" {
		t.Errorf("the work did not come out of %s: %q, %v", work, got, err)
	}
	if killed := s.kills(); !reflect.DeepEqual(killed, []string{"sbx_stub0"}) {
		t.Errorf("--rm removed %v, want the sandbox of the run", killed)
	}
}
