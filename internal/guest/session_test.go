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
	"strings"
	"testing"
	"time"
)

// sessionChildMark turns this test binary into the helper. The session
// command replaces its own process with the program, so it is tested as a
// process of its own and not in the process of the tests.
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

// line reads one line and drops the carriage return that a terminal puts
// before its newline.
func line(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	s, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("reading a line: %q, %v", s, err)
	}
	return strings.TrimRight(s, "\r\n")
}

// The program of a session gets the environment and the folder of its spec,
// which arrive on the input and not on the command line. After the second
// line the stream is the program's own: its input with an end, its two
// outputs, and its exit status.
func TestASessionStartsItsProgramWithTheSpecOfItsInput(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Fatal("this test needs sh, which every machine of the tests has")
	}
	dir := t.TempDir()
	cmd := sessionCmd(t)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(outR)
	if got := line(t, out); got != SessionReady {
		t.Fatalf("the first line is %q, want %q", got, SessionReady)
	}
	in.Write(specFrame(t, SessionSpec{
		Argv: []string{"sh", "-c", `printf '%s|%s|' "$BOXFORK_SESSION" "$(pwd -P)"; cat; echo; echo the-error-output >&2; exit 7`},
		Env:  map[string]string{"BOXFORK_SESSION": "term_abc"},
		Cwd:  dir,
	}))
	if got := line(t, out); got != SessionStart {
		t.Fatalf("the second line is %q, want %q", got, SessionStart)
	}
	io.WriteString(in, "what the client sent")
	// The end of the input reaches the program, which still answers.
	in.Close()
	rest, _ := io.ReadAll(out)
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("the session ended with %v, want the program's status 7", err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if want := "term_abc|" + real + "|what the client sent\n"; string(rest) != want {
		t.Fatalf("the program wrote %q, want %q", rest, want)
	}
	if got := strings.TrimSpace(errOut.String()); got != "the-error-output" {
		t.Fatalf("the error output is %q", got)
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
			cmd := sessionCmd(t)
			cmd.Stdin = bytes.NewReader(specFrame(t, c.spec))
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errOut
			err := cmd.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != c.code {
				t.Fatalf("ended with %v, want %d", err, c.code)
			}
			if want := SessionReady + "\n" + SessionStart + "\n"; out.String() != want {
				t.Fatalf("the output is %q, want the two lines only", out.String())
			}
			if !strings.Contains(errOut.String(), c.says) {
				t.Fatalf("the error output %q does not name %q", errOut.String(), c.says)
			}
		})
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

// A session without a terminal ends when its program ends, also while a
// job that the program left in the background holds the two outputs: the
// exec of Kubernetes ends only when the last writer of its output closes
// it, and that job can run for an hour. The job runs on, as on Docker.
func TestASessionEndsWithItsProgramAndNotWithItsBackgroundJob(t *testing.T) {
	cmd := sessionCmd(t)
	cmd.Stdin = bytes.NewReader(specFrame(t, SessionSpec{Argv: []string{"sh", "-c", "sleep 30 & echo started; exit 4"}}))
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 4 {
			t.Fatalf("the session ended with %v, want the program's status 4", err)
		}
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the session waited for the job that its program left in the background")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the session ended after %v", took)
	}
	if want := SessionReady + "\n" + SessionStart + "\nstarted\n"; out.String() != want {
		t.Fatalf("the output is %q, want %q", out.String(), want)
	}
}

// A reader that takes its time gets the whole output and the status of the
// program, also when the program ended long before: the end of the program
// does not cut what its outputs still hold. Only an output that sits idle
// once the program ended, as one that a job in the background holds, is
// let go.
func TestASessionKeepsTheOutputThatItsReaderHasNotTakenYet(t *testing.T) {
	cmd := sessionCmd(t)
	// Less than the pipes on the way hold, so the program ends while its
	// output still waits for the reader.
	const size = 128 << 10
	cmd.Stdin = bytes.NewReader(specFrame(t, SessionSpec{Argv: []string{"sh", "-c", "head -c 131072 /dev/zero; exit 3"}}))
	outR, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(outR)
	line(t, out)
	line(t, out)
	// The program writes its output and ends while nobody reads.
	time.Sleep(2 * time.Second)
	got, _ := io.ReadAll(out)
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("the session ended with %v, want the program's status 3", err)
	}
	if len(got) != size {
		t.Fatalf("the reader got %d bytes of the program's %d", len(got), size)
	}
}
