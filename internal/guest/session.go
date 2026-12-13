package guest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// A session on Kubernetes is one exec of the API server, and that exec has
// no environment and no working directory of its own: it runs a command in
// the container as the container is. A session needs both. Its program must
// carry the mark that the hangup finds it by, a terminal needs TERM, and a
// client can ask for variables and a directory of its own.
//
// So the exec runs this command, and the command takes them from its input
// before it becomes the program: argv, the environment and the directory
// come as one frame, and then the command replaces itself with the program.
// From there the exec is the program's own, with its terminal, its signals
// and its exit status, as an exec of Docker is.
//
// They come on the input and not on the command line, because the command
// line of an exec is part of the request to the API server, and an audit log
// or a proxy keeps that request. A variable of a client can be a secret. A
// command of a client goes the same way, in the frame of `guest run`.
//
// The command answers two lines. The first, SessionReady, says that it
// reads the frame now. With a terminal, it writes that line only once it
// has turned the echo of the terminal off: a frame that the terminal echoed
// would be on the screen of the person. The second, SessionStart, says that
// the terminal is as the program expects it again and that the program
// starts next. The daemon sends nothing of its client before that line, so
// no key of the person reaches a terminal without its echo.

// The two lines of the session command, in this order.
const (
	SessionReady = "BOXFORK-SESSION-READY"
	SessionStart = "BOXFORK-SESSION-START"
)

// SessionSpec is the program of a session and what it starts with.
type SessionSpec struct {
	Argv []string          `json:"argv"`
	Env  map[string]string `json:"env,omitempty"`
	Cwd  string            `json:"cwd,omitempty"`
}

// sizeWait bounds the wait for the size of a terminal. The daemon sends the
// size as soon as the exec runs, and it arrives after the process starts: a
// program that asks for its size at once gets none. A shell asks at once, so
// the command waits for it here, before the program starts.
const sizeWait = time.Second

// SessionHandshake is the helper's half of the start of a session. It
// answers SessionReady, reads the spec, and answers SessionStart once the
// terminal, if in is one, is back as it was. The caller then starts the
// program.
func SessionHandshake(in io.Reader, out io.Writer) (SessionSpec, error) {
	var spec SessionSpec
	term := terminalOf(in)
	if term != nil {
		if err := term.raw(); err != nil {
			return spec, fmt.Errorf("the terminal cannot stop its echo: %w", err)
		}
		// A handshake that fails gives the terminal back as well.
		defer term.restore()
	}
	if _, err := io.WriteString(out, SessionReady+"\n"); err != nil {
		return spec, err
	}
	typ, p, err := ReadFrame(in)
	if err != nil {
		return spec, fmt.Errorf("reading the session's spec: %w", err)
	}
	if typ != FrameSpec {
		return spec, fmt.Errorf("expected a spec frame, got type 0x%02x", typ)
	}
	if err := json.Unmarshal(p, &spec); err != nil {
		return spec, fmt.Errorf("decoding the session's spec: %w", err)
	}
	if len(spec.Argv) == 0 || spec.Argv[0] == "" {
		return spec, errors.New("the session's spec names no program")
	}
	if term != nil {
		// Before the program starts: the echo and the line discipline come
		// back now, and the size is what the program reads first.
		if err := term.restore(); err != nil {
			return spec, fmt.Errorf("the terminal cannot take its echo back: %w", err)
		}
		deadline := time.Now().Add(sizeWait)
		for !term.sized() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if _, err := io.WriteString(out, SessionStart+"\n"); err != nil {
		return spec, err
	}
	return spec, nil
}

// runSession implements `guest session`: the handshake, and then the
// program. With a terminal the program takes the place of this process.
// Without one this process stays as its parent: see superviseSession.
func runSession(in io.Reader, out, errOut io.Writer) int {
	tty := terminalOf(in) != nil
	spec, err := SessionHandshake(in, out)
	if err != nil {
		fmt.Fprintf(errOut, "guest session: %v\n", err)
		return 2
	}
	path, env, code := prepareSession(spec, errOut)
	if code != 0 {
		return code
	}
	if tty {
		return execSession(path, spec, env, errOut)
	}
	return superviseSession(path, spec, env, in, out, errOut)
}

// prepareSession moves to the folder of the spec, gives this process the
// environment of the spec, and finds the program on the PATH of that
// environment, as a shell finds it. The process carries the mark of the
// session with that, so the hangup ends it too. A failure gives the status
// a shell gives: 127 for a program that is not there, and 126 for one that
// cannot run or a folder that is not there.
func prepareSession(spec SessionSpec, errOut io.Writer) (path string, env []string, code int) {
	if spec.Cwd != "" {
		if err := os.Chdir(spec.Cwd); err != nil {
			fmt.Fprintf(errOut, "guest session: %v\n", err)
			return "", nil, 126
		}
	}
	env = mergeEnv(os.Environ(), spec.Env)
	os.Clearenv()
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		os.Setenv(k, v)
	}
	path, err := exec.LookPath(spec.Argv[0])
	if err != nil {
		fmt.Fprintf(errOut, "guest session: %v\n", err)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", nil, 127
		}
		return "", nil, 126
	}
	return path, env, 0
}

// execSession replaces this process with the program. The program then has
// the terminal of the exec as its own, with its signals and its status. It
// returns only when that cannot be done.
func execSession(path string, spec SessionSpec, env []string, errOut io.Writer) int {
	err := syscall.Exec(path, spec.Argv, env)
	fmt.Fprintf(errOut, "guest session: %s: %v\n", spec.Argv[0], err)
	if errors.Is(err, os.ErrNotExist) {
		return 127
	}
	return 126
}

// superviseSession runs the program as a child, with this process's input,
// and copies its two outputs to this process's own. Once the program ends,
// this process ends with its status as soon as each output is done: at its
// end, or once it sat idle for drainGrace, as with a job that the program
// left in the background. An output that still holds bytes for a reader
// that is slow is not idle: what the program wrote all reaches the reader.
//
// The reason is the exec of Kubernetes: its stream ends only when the last
// process that holds its output closes it. A job that the program leaves in
// the background holds it, so a session that this process left to the
// program would stay open for as long as that job runs. A terminal has no
// such end to wait for, so a session on one does not need this.
func superviseSession(path string, spec SessionSpec, env []string, in io.Reader, out, errOut io.Writer) int {
	cmd := exec.Command(path, spec.Argv[1:]...)
	cmd.Args[0] = spec.Argv[0]
	cmd.Env = env
	cmd.Stdin = in
	outR, outW, err := os.Pipe()
	if err != nil {
		fmt.Fprintf(errOut, "guest session: %v\n", err)
		return 126
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		fmt.Fprintf(errOut, "guest session: %v\n", err)
		return 126
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(errOut, "guest session: %s: %v\n", spec.Argv[0], err)
		return 126
	}
	outW.Close()
	errW.Close()
	pumps := []*pump{newPump(outR, out), newPump(errR, errOut)}
	err = cmd.Wait()
	for _, p := range pumps {
		p.finish()
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return exit.ExitCode()
	default:
		fmt.Fprintf(errOut, "guest session: %s: %v\n", spec.Argv[0], err)
		return 126
	}
}

// pump copies one output of the program of a session.
type pump struct {
	r    *os.File
	done chan struct{}
	// idleSince is when the pump last began to wait in a read, in
	// nanoseconds of the clock; 0 while it moves bytes. A read waits only
	// on an empty pipe.
	idleSince atomic.Int64
}

func newPump(r *os.File, w io.Writer) *pump {
	p := &pump{r: r, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		buf := make([]byte, 32<<10)
		for {
			p.idleSince.Store(time.Now().UnixNano())
			n, err := r.Read(buf)
			p.idleSince.Store(0)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return p
}

// finish waits for the output to end, or to sit idle for drainGrace, and
// then lets go of it.
func (p *pump) finish() {
	tick := time.NewTicker(drainGrace / 6)
	defer tick.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-tick.C:
		}
		if since := p.idleSince.Load(); since != 0 && time.Since(time.Unix(0, since)) >= drainGrace {
			p.r.Close()
			<-p.done
			return
		}
	}
}
