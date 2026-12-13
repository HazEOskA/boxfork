package guest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// sessionChildMark turns this test binary into the helper. The session
// command runs its program as a process of its own, and it is tested as a
// process of its own too, not in the process of the tests.
const sessionChildMark = "BOXFORK_TEST_SESSION_CHILD"

func init() {
	if os.Getenv(sessionChildMark) != "" {
		os.Exit(Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
}

// sessionCmd is the helper's session command, as an exec runs it.
func sessionCmd(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "session")
	cmd.Env = append(os.Environ(), sessionChildMark+"=1")
	return cmd
}

// specFrame is the frame that the daemon sends after the first line.
func specFrame(t *testing.T, spec SessionSpec) []byte {
	t.Helper()
	p, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteFrame(&b, FrameSpec, p); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// line reads one line.
func line(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	s, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("reading a line: %q, %v", s, err)
	}
	return strings.TrimRight(s, "\r\n")
}

// daemonEnd is the daemon's side of one session command.
type daemonEnd struct {
	t      *testing.T
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	errOut bytes.Buffer
	ended  chan error
	wait   sync.Once
}

// waiting starts the one wait for the command.
func (d *daemonEnd) waiting() <-chan error {
	d.wait.Do(func() { go func() { d.ended <- d.cmd.Wait() }() })
	return d.ended
}

// startSession starts the session command and takes it through the two
// lines with spec.
func startSession(t *testing.T, spec SessionSpec) *daemonEnd {
	t.Helper()
	d := &daemonEnd{t: t, cmd: sessionCmd(t), ended: make(chan error, 1)}
	in, err := d.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, err := d.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	d.in, d.out = in, bufio.NewReader(outR)
	d.cmd.Stderr = &d.errOut
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.cmd.Process.Kill() })
	if got := line(t, d.out); got != SessionReady {
		t.Fatalf("the first line is %q, want %q", got, SessionReady)
	}
	if _, err := in.Write(specFrame(t, spec)); err != nil {
		t.Fatal(err)
	}
	if got := line(t, d.out); got != SessionStart {
		t.Fatalf("the second line is %q, want %q", got, SessionStart)
	}
	return d
}

func (d *daemonEnd) send(typ byte, p []byte) {
	d.t.Helper()
	if err := WriteFrame(d.in, typ, p); err != nil {
		d.t.Fatal(err)
	}
}

// untilExit reads frames to the exit frame: what the program wrote to each
// output, and its status.
func (d *daemonEnd) untilExit() (stdout, stderr string, code int) {
	d.t.Helper()
	var out, errOut bytes.Buffer
	for {
		typ, p, err := ReadFrame(d.out)
		if err != nil {
			d.t.Fatalf("reading a frame after %q and %q: %v (the command said %q)", out.String(), errOut.String(), err, d.errOut.String())
		}
		switch typ {
		case FrameStdout:
			out.Write(p)
		case FrameStderr:
			errOut.Write(p)
		case FrameExit:
			var x Exit
			if err := json.Unmarshal(p, &x); err != nil {
				d.t.Fatal(err)
			}
			return out.String(), errOut.String(), x.ExitCode
		default:
			d.t.Fatalf("a frame of type 0x%02x", typ)
		}
	}
}

// shown reads output frames until what they carry holds want.
func (d *daemonEnd) shown(want string) string {
	d.t.Helper()
	var out bytes.Buffer
	for !strings.Contains(out.String(), want) {
		typ, p, err := ReadFrame(d.out)
		if err != nil || (typ != FrameStdout && typ != FrameStderr) {
			d.t.Fatalf("waiting for %q after %q: a frame of type 0x%02x, %v", want, out.String(), typ, err)
		}
		out.Write(p)
	}
	return out.String()
}

// waitEnd waits for the command to end, within limit.
func (d *daemonEnd) waitEnd(limit time.Duration) error {
	d.t.Helper()
	select {
	case err := <-d.waiting():
		return err
	case <-time.After(limit):
		d.t.Fatalf("the session command did not end within %v", limit)
		return nil
	}
}

// stillRuns says that the command has not ended after a while.
func (d *daemonEnd) stillRuns(after time.Duration) {
	d.t.Helper()
	select {
	case err := <-d.waiting():
		d.t.Fatalf("the session command ended (%v) before the daemon read the exit: what the exec still carries would be lost", err)
	case <-time.After(after):
	}
}

// statusOf is the exit status of a command that ended.
func statusOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("the command ended with %v", err)
	}
	return exit.ExitCode()
}

// The program of a session gets the environment and the folder of its spec,
// which arrive on the input and not on the command line. After the second
// line the two sides talk in frames: the input with its end, the two
// outputs, and the status. The command ends only after the daemon says that
// it read the status: until then the exec may still carry the bytes before
// it.
func TestASessionStartsItsProgramWithTheSpecOfItsInput(t *testing.T) {
	dir := t.TempDir()
	d := startSession(t, SessionSpec{
		Argv: []string{"sh", "-c", `printf '%s|%s|' "$BOXFORK_SESSION" "$(pwd -P)"; cat; echo; echo the-error-output >&2; exit 7`},
		Env:  map[string]string{"BOXFORK_SESSION": "term_abc"},
		Cwd:  dir,
	})
	d.send(FrameStdin, []byte("what the client "))
	d.send(FrameStdin, []byte("sent"))
	// The end of the input reaches the program, which still answers.
	d.send(FrameStdinEOF, nil)
	out, errOut, code := d.untilExit()
	real, _ := filepath.EvalSymlinks(dir)
	if want := "term_abc|" + real + "|what the client sent\n"; out != want {
		t.Fatalf("the program wrote %q, want %q", out, want)
	}
	if errOut != "the-error-output\n" {
		t.Fatalf("the error output is %q", errOut)
	}
	if code != 7 {
		t.Fatalf("the status is %d, want the program's 7", code)
	}
	d.stillRuns(500 * time.Millisecond)
	d.send(FrameExitRead, nil)
	if got := statusOf(t, d.waitEnd(5*time.Second)); got != 7 {
		t.Fatalf("the command ended with %d", got)
	}
}

// A daemon that goes away after the status, as one whose client left, ends
// the command as well: nobody reads what it would wait for.
func TestASessionEndsWhenTheDaemonGoesAway(t *testing.T) {
	d := startSession(t, SessionSpec{Argv: []string{"sh", "-c", "exit 5"}})
	if _, _, code := d.untilExit(); code != 5 {
		t.Fatalf("the status is %d", code)
	}
	d.stillRuns(300 * time.Millisecond)
	d.in.Close()
	if got := statusOf(t, d.waitEnd(5*time.Second)); got != 5 {
		t.Fatalf("the command ended with %d", got)
	}
}

// A daemon that goes away while the program runs ends its input, as the
// end of the input of an exec does, and the program with the hangup: no
// client can read what it writes. A program that ends at the end of its
// input ends either way.
func TestASessionWhoseDaemonGoesAwayEndsTheInputOfItsProgram(t *testing.T) {
	d := startSession(t, SessionSpec{Argv: []string{"sh", "-c", "cat; echo input-ended"}})
	d.send(FrameStdin, []byte("a\n"))
	d.in.Close()
	if got := statusOf(t, d.waitEnd(5*time.Second)); got != 0 && got != 128+int(syscall.SIGHUP) {
		t.Fatalf("the command ended with %d, want the end of the input or the hangup", got)
	}
}

// A program that cannot start ends the session with the status a shell
// gives, and says why on the error output.
func TestASessionThatCannotStartItsProgramSaysWhy(t *testing.T) {
	for _, c := range []struct {
		name string
		spec SessionSpec
		code int
		says string
	}{
		{"a program that is not there", SessionSpec{Argv: []string{"boxfork-no-such-program"}}, 127, "boxfork-no-such-program"},
		{"a folder that is not there", SessionSpec{Argv: []string{"sh"}, Cwd: "/boxfork/no/such/folder"}, 126, "/boxfork/no/such/folder"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := startSession(t, c.spec)
			out, errOut, code := d.untilExit()
			if code != c.code {
				t.Fatalf("the status is %d, want %d", code, c.code)
			}
			if out != "" || !strings.Contains(errOut, c.says) {
				t.Fatalf("the outputs are %q and %q, want the error output to name %q", out, errOut, c.says)
			}
			d.send(FrameExitRead, nil)
			if got := statusOf(t, d.waitEnd(5*time.Second)); got != c.code {
				t.Fatalf("the command ended with %d", got)
			}
		})
	}
}

// A port bridge is the helper itself. The session runs the helper that
// runs it, whatever the PATH of the sandbox holds.
func TestASessionRunsTheHelperForACommandOfItsOwn(t *testing.T) {
	d := startSession(t, SessionSpec{Argv: []string{Path, "version"}, Env: map[string]string{"PATH": "/boxfork/no/such/folder"}})
	out, errOut, code := d.untilExit()
	if code != 0 || out != Version+"\n" {
		t.Fatalf("the helper answered %q and %q with %d, want its version", out, errOut, code)
	}
}

// What is not a spec, and an input that ends before the spec, end the
// command before any program starts, and it answers no second line.
func TestASessionRefusesWhatIsNotASpec(t *testing.T) {
	var other bytes.Buffer
	WriteFrame(&other, FrameStdin, []byte("ls"))
	for _, c := range []struct {
		name string
		in   []byte
		says string
	}{
		{"a frame of another type", other.Bytes(), "spec frame"},
		{"a spec with no program", specFrame(t, SessionSpec{Env: map[string]string{"A": "b"}}), "no program"},
		{"a terminal with no room", specFrame(t, SessionSpec{Argv: []string{"sh"}, Term: &TermSize{Cols: 80}}), "no room"},
		{"an input that ends before the spec", []byte{FrameSpec, 0, 0}, "spec"},
		{"no input at all", nil, "spec"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Main([]string{"session"}, bytes.NewReader(c.in), &out, &errOut)
			if code != 2 || !strings.Contains(errOut.String(), c.says) {
				t.Fatalf("ended with %d and %q", code, errOut.String())
			}
			if out.String() != SessionReady+"\n" {
				t.Fatalf("the output is %q, want the first line only", out.String())
			}
		})
	}
}

// A helper that cannot write its first line has nobody to read the spec
// from: it ends at once.
func TestASessionWithItsOutputClosedEnds(t *testing.T) {
	inR, _ := io.Pipe()
	outR, outW := io.Pipe()
	outR.Close()
	done := make(chan int, 1)
	go func() { done <- Main([]string{"session"}, inR, outW, io.Discard) }()
	select {
	case code := <-done:
		if code != 2 {
			t.Fatalf("ended with %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session waited for a spec that nobody can send")
	}
}

func TestMainNamesTheSessionCommandInItsUsage(t *testing.T) {
	var errOut bytes.Buffer
	if code := Main(nil, strings.NewReader(""), io.Discard, &errOut); code != 2 || !strings.Contains(errOut.String(), "| session |") {
		t.Fatalf("usage: %d %q", code, errOut.String())
	}
}

// A session ends when its program ends, also while a job that the program
// left in the background holds the two outputs: the exec of Kubernetes
// ends only when the last writer of its output closes it, and that job can
// run for an hour. The job runs on, as on Docker.
func TestASessionEndsWithItsProgramAndNotWithItsBackgroundJob(t *testing.T) {
	start := time.Now()
	d := startSession(t, SessionSpec{Argv: []string{"sh", "-c", "sleep 30 & echo started; exit 4"}})
	out, _, code := d.untilExit()
	if code != 4 || out != "started\n" {
		t.Fatalf("the session ended with %q and %d, want the program's output and status 4", out, code)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the session ended after %v", took)
	}
}

// A reader that takes its time gets the whole output and the status of the
// program, also when the program ended long before: the end of the program
// does not cut what its outputs still hold. Only an output that sits idle
// once the program ended, as one that a job in the background holds, is
// let go.
func TestASessionKeepsTheOutputThatItsReaderHasNotTakenYet(t *testing.T) {
	// Less than the pipes on the way hold, so the program ends while its
	// output still waits for the reader.
	const size = 128 << 10
	d := startSession(t, SessionSpec{Argv: []string{"sh", "-c", "head -c 131072 /dev/zero; exit 3"}})
	// The program writes its output and ends while nobody reads.
	time.Sleep(2 * time.Second)
	out, _, code := d.untilExit()
	if code != 3 || len(out) != size {
		t.Fatalf("the reader got %d bytes of the program's %d and status %d, want 3", len(out), size, code)
	}
}

// pidIn waits for a program to write its pid to path.
func pidIn(t *testing.T, path string) int {
	t.Helper()
	for i := 0; i < 100; i++ {
		if b, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no pid in %s", path)
	return 0
}

// gone says whether the process pid has ended, within limit.
func gone(pid int, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// The end of the input without FrameExitRead is an engine that went away,
// such as an API service that was killed. The helper then ends its program
// and itself within the bound, also while it waits on a write of output
// that nobody takes: nothing would ever end them.
func TestASessionWhoseEngineWentAwayEndsWithinTheBound(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	d := startSession(t, SessionSpec{Argv: []string{"sh", "-c", "echo $$ >" + pidFile + "; exec seq 1 100000000"}})
	pid := pidIn(t, pidFile)
	// The output fills the pipe of the helper, and nobody reads it.
	time.Sleep(500 * time.Millisecond)
	d.in.Close()
	d.waitEnd(sessionEndWait + 2*time.Second)
	if !gone(pid, time.Second) {
		t.Fatal("the program of the session runs on after its helper ended")
	}
}

// An engine that sends no frame for four of its beats, while the helper
// waits for one, is gone too, as one whose process ended without a close
// of its connection. Beats keep a session that does nothing open.
func TestASessionWhoseEngineFellSilentEnds(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	d := startSession(t, SessionSpec{Argv: []string{"sh", "-c", "echo $$ >" + pidFile + "; exec sleep 60"}, BeatMS: 500})
	pid := pidIn(t, pidFile)
	beats := time.NewTicker(300 * time.Millisecond)
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); <-beats.C {
		d.send(FrameBeat, nil)
	}
	beats.Stop()
	if gone(pid, 10*time.Millisecond) {
		t.Fatal("a session with its beats ended")
	}
	d.stillRuns(500 * time.Millisecond)
	d.waitEnd(2*time.Second + time.Second + sessionEndWait + time.Second)
	if !gone(pid, time.Second) {
		t.Fatal("the program of the session runs on after its helper ended")
	}
}

// A helper that waits for its program to take input does not wait for the
// engine: the beats are behind that input, and the session is alive.
func TestASessionWhoseProgramTakesItsInputLateIsNotEnded(t *testing.T) {
	d := startSession(t, SessionSpec{Argv: []string{"sh", "-c", "sleep 4; cat >/dev/null; echo took-it"}, BeatMS: 500})
	go func() {
		WriteFrame(d.in, FrameStdin, make([]byte, 512<<10))
		WriteFrame(d.in, FrameStdinEOF, nil)
		for i := 0; i < 30; i++ {
			if WriteFrame(d.in, FrameBeat, nil) != nil {
				return
			}
			time.Sleep(300 * time.Millisecond)
		}
	}()
	out, _, code := d.untilExit()
	if code != 0 || out != "took-it\n" {
		t.Fatalf("the session ended with %q and %d, want the program's output and 0", out, code)
	}
}
