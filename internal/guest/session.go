package guest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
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
// So the exec runs this command, and the command takes them from its input:
// argv, the environment, the directory and the size of a terminal come as
// one frame. They come on the input and not on the command line, because the
// command line of an exec is part of the request to the API server, and an
// audit log or a proxy keeps that request. A variable of a client can be a
// secret. A command of a client goes the same way, in the frame of `guest
// run`.
//
// The command answers two lines. The first, SessionReady, says that it
// reads the frame now: a helper of an earlier build answers that it does
// not know the command instead. The second, SessionStart, says that the
// program starts next.
//
// From there the two sides talk in the frames of `guest run`, and not in
// the bytes of the program. The reason is the end of an exec of Kubernetes:
// when its process ends, the API server drops what it still carries for a
// reader that is slow. Its stream to the node has one queue for each kind
// of frame, and the end of the process ends the queues of the output while
// they still hold bytes. A client that paused for a few seconds after the
// program ended then got a cut, or bytes less than the program wrote. So
// this command ends only after the daemon says that it has read the frame
// of the exit, and by then each byte before that frame has left the exec.
//
// In frames, the daemon sends the program's input (FrameStdin), its end
// (FrameStdinEOF), the size of its terminal (FrameResize), and at last that
// it read the exit (FrameExitRead). The command sends the program's two
// outputs (FrameStdout, FrameStderr) and its status (FrameExit). The exec
// itself has no terminal: a program that asks for one gets a terminal of
// this command, and its bytes go in frames as well. So the end of the
// input, the size of a terminal and the status of the program do not
// depend on what the exec of the cluster passes on.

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
	// Term gives the program a terminal of this size. Without it the
	// program has two outputs and an input that can end.
	Term *TermSize `json:"term,omitempty"`
}

// TermSize is the size of a terminal, in characters. It is also the payload
// of FrameResize.
type TermSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// SessionHandshake is the helper's half of the start of a session. It
// answers SessionReady, reads the spec, and answers SessionStart. The caller
// then starts the program.
func SessionHandshake(in io.Reader, out io.Writer) (SessionSpec, error) {
	var spec SessionSpec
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
	if t := spec.Term; t != nil && (t.Cols == 0 || t.Rows == 0) {
		return spec, fmt.Errorf("the session's spec asks for a terminal of %dx%d, which has no room", t.Cols, t.Rows)
	}
	if _, err := io.WriteString(out, SessionStart+"\n"); err != nil {
		return spec, err
	}
	return spec, nil
}

// runSession implements `guest session`: the handshake, and then the
// program in frames.
func runSession(in io.Reader, out, errOut io.Writer) int {
	spec, err := SessionHandshake(in, out)
	if err != nil {
		fmt.Fprintf(errOut, "guest session: %v\n", err)
		return 2
	}
	cmd, code, err := prepareSession(spec)
	if err != nil {
		return failSession(in, out, code, err)
	}
	return ServeSession(in, out, spec, cmd)
}

// prepareSession moves to the folder of the spec, gives this process the
// environment of the spec, and makes the program's command: the program on
// the PATH of that environment, as a shell finds it, or this helper itself
// for a command of its own. A failure gives the status a shell gives: 127
// for a program that is not there, and 126 for one that cannot run or a
// folder that is not there.
func prepareSession(spec SessionSpec) (*exec.Cmd, int, error) {
	if spec.Cwd != "" {
		if err := os.Chdir(spec.Cwd); err != nil {
			return nil, 126, err
		}
	}
	env := mergeEnv(os.Environ(), spec.Env)
	os.Clearenv()
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		os.Setenv(k, v)
	}
	var path string
	if spec.Argv[0] == Path {
		// A port bridge is this helper again. It runs from where this
		// process runs, which is Path in a sandbox.
		self, err := os.Executable()
		if err != nil {
			return nil, 126, err
		}
		path = self
	} else {
		p, err := exec.LookPath(spec.Argv[0])
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
				return nil, 127, err
			}
			return nil, 126, err
		}
		path = p
	}
	cmd := exec.Command(path, spec.Argv[1:]...)
	cmd.Args[0] = spec.Argv[0]
	cmd.Env = env
	return cmd, 0, nil
}

// failSession ends a session whose program did not start: it says why on
// the error output, gives the status, and waits for the daemon as at the
// end of a program.
func failSession(in io.Reader, out io.Writer, code int, err error) int {
	l := newSessionLink(in, out)
	l.out(FrameStderr).Write([]byte("guest session: " + err.Error() + "\n"))
	return l.end(code, l.relay(nil))
}

// ServeSession runs cmd as the program of a session, after the handshake,
// and carries it in frames over in and out: see the top of this file. It
// returns the program's status once the daemon has read it or has gone
// away. A program that a signal ended has the status a shell gives it,
// 128 and the number of the signal.
func ServeSession(in io.Reader, out io.Writer, spec SessionSpec, cmd *exec.Cmd) int {
	l := newSessionLink(in, out)
	prog, err := startProgram(cmd, spec.Term)
	if err != nil {
		code := 126
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			code = 127
		}
		return failSession(in, out, code, fmt.Errorf("%s: %w", spec.Argv[0], err))
	}
	input := l.relay(prog)
	pumps := make([]*pump, len(prog.outs))
	for i, o := range prog.outs {
		pumps[i] = newPump(o.r, l.out(o.typ))
	}
	err = cmd.Wait()
	for _, p := range pumps {
		p.finish()
	}
	prog.close()
	var exit *exec.ExitError
	code := 0
	switch {
	case err == nil:
	case errors.As(err, &exit):
		code = exit.ExitCode()
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			code = 128 + int(ws.Signal())
		}
	default:
		l.out(FrameStderr).Write([]byte("guest session: " + spec.Argv[0] + ": " + err.Error() + "\n"))
		code = 126
	}
	return l.end(code, input)
}

// sessionLink is the helper's side of the frames of a session.
type sessionLink struct {
	in io.Reader
	fw *FrameWriter
}

func newSessionLink(in io.Reader, out io.Writer) *sessionLink {
	return &sessionLink{in: in, fw: NewFrameWriter(out)}
}

// out is one output of the program, as frames of typ.
func (l *sessionLink) out(typ byte) io.Writer {
	return frameSink{fw: l.fw, typ: typ}
}

// relay passes the daemon's frames to the program until the daemon has
// read the exit or has gone away, and then closes the channel it returns.
// Input for a program that ended, or that is not there, is dropped. An
// input that ends without its frame is a daemon that went away: the
// program's input ends, as the input of an exec ends.
func (l *sessionLink) relay(prog *sessionProg) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			typ, p, err := ReadFrame(l.in)
			if err != nil {
				prog.endInput()
				return
			}
			switch typ {
			case FrameStdin:
				prog.write(p)
			case FrameStdinEOF:
				prog.endInput()
			case FrameResize:
				var size TermSize
				if json.Unmarshal(p, &size) == nil {
					prog.resize(size)
				}
			case FrameExitRead:
				return
			}
		}
	}()
	return done
}

// end sends the status and waits for the relay to end: the daemon read the
// status, or went away.
func (l *sessionLink) end(code int, input <-chan struct{}) int {
	p, _ := json.Marshal(Exit{ExitCode: code})
	if l.fw.Write(FrameExit, p) == nil {
		<-input
	}
	return code
}

// frameSink writes what it gets as frames of one type.
type frameSink struct {
	fw  *FrameWriter
	typ byte
}

func (s frameSink) Write(p []byte) (int, error) {
	if err := s.fw.Write(s.typ, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// program is the process of a session and its ends: the input that the
// helper writes, and the outputs that it reads.
type sessionProg struct {
	in   *os.File
	outs []output
	// term is the terminal of the program, which is in as well; nil
	// without one.
	term *os.File

	endOnce sync.Once
}

type output struct {
	r   *os.File
	typ byte
}

// startProgram starts cmd with pipes, or with a terminal of size.
func startProgram(cmd *exec.Cmd, size *TermSize) (*sessionProg, error) {
	if size != nil {
		master, slave, err := openTerminal(*size)
		if err != nil {
			return nil, fmt.Errorf("no terminal for the program: %w", err)
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
		cmd.SysProcAttr = terminalAttr()
		err = cmd.Start()
		slave.Close()
		if err != nil {
			master.Close()
			return nil, err
		}
		// A terminal joins the two outputs.
		return &sessionProg{in: master, term: master, outs: []output{{master, FrameStdout}}}, nil
	}
	var files []*os.File
	pipe := func() (r, w *os.File, err error) {
		r, w, err = os.Pipe()
		files = append(files, r, w)
		return r, w, err
	}
	closeAll := func() {
		for _, f := range files {
			f.Close()
		}
	}
	inR, inW, err := pipe()
	if err != nil {
		closeAll()
		return nil, err
	}
	outR, outW, err := pipe()
	if err != nil {
		closeAll()
		return nil, err
	}
	errR, errW, err := pipe()
	if err != nil {
		closeAll()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	if err := cmd.Start(); err != nil {
		closeAll()
		return nil, err
	}
	inR.Close()
	outW.Close()
	errW.Close()
	return &sessionProg{in: inW, outs: []output{{outR, FrameStdout}, {errR, FrameStderr}}}, nil
}

// write gives the program input. A program that ended takes none, and
// that is no error of the session.
func (p *sessionProg) write(b []byte) {
	if p != nil {
		p.in.Write(b)
	}
}

// endInput ends the input of a program without a terminal. A terminal has
// no end of its input: that is a character.
func (p *sessionProg) endInput() {
	if p != nil && p.term == nil {
		p.endOnce.Do(func() { p.in.Close() })
	}
}

func (p *sessionProg) resize(size TermSize) {
	if p != nil && p.term != nil {
		resizeTerminal(p.term, size)
	}
}

// close lets go of the program's input once it ended. A write of the relay
// that waits on it ends with that.
func (p *sessionProg) close() { p.in.Close() }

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
// then lets go of it. The exec of Kubernetes ends only when the last
// process that holds its output closes it, and a job that the program left
// in the background holds the output of the program: a session waits for
// the program, not for that job. An output that still holds bytes for a
// reader that is slow is not idle: what the program wrote all reaches the
// reader.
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
