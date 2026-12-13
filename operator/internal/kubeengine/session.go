package kubeengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"

	"boxfork/internal/engine"
	"boxfork/internal/guest"
	"boxfork/operator/api/v1alpha1"
)

// A session is a terminal of a person or a port bridge: one exec that lasts
// as long as its client needs it. On Kubernetes it is one exec of the API
// server over a WebSocket, and that exec runs the helper's session command
// (internal/guest/session.go). The command takes the program, its
// environment and its folder from its input, because the exec has neither of
// the last two, and then becomes the program. The mark of the session is in
// that environment, so the hangup of the daemon finds what the session left.
//
// The WebSocket and not SPDY. Over SPDY, the end of a stream whose program
// does not read its input never returns: client-go's close waits for a
// write that the full connection never takes. Each session that a client
// leaves that way would keep a goroutine and a connection to the API server
// for good. Over a WebSocket the same end returns at once. A server that
// cannot take the exec over a WebSocket gives no session at all.

// minSessionMinor is the first minor version of Kubernetes 1 whose API
// server takes an exec over a WebSocket and passes on the end of its input:
// the feature gate TranslateStreamCloseWebsocketRequests is on by default
// from 1.30.
const minSessionMinor = 30

// noWebSocket says why a cluster gives no session.
const noWebSocket = "a session on Kubernetes needs an API server that takes the exec over a WebSocket (protocol v5.channel.k8s.io), which Kubernetes 1.30 and later do; this cluster refused it, so a sandbox here has no terminal and no bridge to a port; run commands with exec instead"

// sessionOpen bounds the start of a session: the exec, and the two lines of
// the helper. The engine's own start of a process is much shorter; this is
// the bound for a sandbox that does not answer at all.
const sessionOpen = 30 * time.Second

// maxHandshake bounds what the engine reads before each line of the helper.
// What answers runs inside the sandbox, so the engine reads no more than
// this on its word.
const maxHandshake = 4 << 10

// SessionIO is what a session's exec carries.
type SessionIO struct {
	Stdin io.Reader
	// Stdout and Stderr get what the process writes. A terminal joins the
	// two, so Stderr is nil with one.
	Stdout, Stderr io.Writer
	// TTY gives the process a terminal, and Sizes the sizes of it, the first
	// one at once.
	TTY   bool
	Sizes remotecommand.TerminalSizeQueue
}

// Session runs a process for a session over the WebSocket of the exec API,
// and returns when the process has ended or ctx has. It does not fall back
// to SPDY; a server that cannot take the WebSocket gives an error that
// wraps engine.ErrUnsupported.
func (r RemoteExec) Session(ctx context.Context, namespace, pod, container string, argv []string, s SessionIO) error {
	req := r.REST.Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: container, Command: argv, Stdin: true, Stdout: true, Stderr: !s.TTY, TTY: s.TTY}, scheme.ParameterCodec)
	ws, err := remotecommand.NewWebSocketExecutor(r.Config, "GET", req.URL().String())
	if err != nil {
		return err
	}
	opts := remotecommand.StreamOptions{Stdin: s.Stdin, Stdout: s.Stdout, Tty: s.TTY, TerminalSizeQueue: s.Sizes}
	if !s.TTY {
		opts.Stderr = s.Stderr
	}
	err = ws.StreamWithContext(ctx, opts)
	if refusedWebSocket(err) {
		return fmt.Errorf("%w: %s (%v)", engine.ErrUnsupported, noWebSocket, err)
	}
	return err
}

// refusedWebSocket says whether err is a server, or a proxy before it, that
// does not take the exec over a WebSocket. A refusal of the API server with
// a status of its own, such as a policy that forbids the exec, is not that:
// the server took the WebSocket and said no.
func refusedWebSocket(err error) bool {
	if httpstream.IsHTTPSProxyError(err) {
		return true
	}
	var failed *httpstream.UpgradeFailureError
	if !errors.As(err, &failed) {
		return false
	}
	var status apierrors.APIStatus
	return !errors.As(failed.Cause, &status)
}

// NoSessions says why this cluster holds no session, or nothing where it
// may. The manager asks before it touches the sandbox, so a suspended
// sandbox is not woken only to be refused. The version of the API server
// is what it knows beforehand; a proxy that refuses the WebSocket is found
// at the first session.
func (e *Engine) NoSessions() string {
	if minor, ok := kubeMinor(e.cfg.ServerVersion); ok && minor < minSessionMinor {
		return fmt.Sprintf("a session on Kubernetes needs version 1.%d or later, where the API server takes the exec over a WebSocket; this cluster runs %s, so a sandbox here has no terminal and no bridge to a port; run commands with exec instead", minSessionMinor, e.cfg.ServerVersion)
	}
	return ""
}

var kubeVersion = regexp.MustCompile(`^v?1\.(\d+)`)

// kubeMinor reads the minor version of Kubernetes 1 from a version such as
// "v1.37.0" or "v1.29.3-eks-1234".
func kubeMinor(v string) (int, bool) {
	m := kubeVersion.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// ExecTTY starts a session's program on a terminal of cols by rows.
func (e *Engine) ExecTTY(ctx context.Context, id string, spec engine.ExecSpec, cols, rows uint16) (*engine.ExecStream, error) {
	return e.session(ctx, id, spec, true, cols, rows)
}

// ExecPipes starts a session's program without a terminal: a port bridge,
// or a terminal session of a client whose own input is a pipe.
func (e *Engine) ExecPipes(ctx context.Context, id string, spec engine.ExecSpec) (*engine.ExecStream, error) {
	return e.session(ctx, id, spec, false, 0, 0)
}

func (e *Engine) session(ctx context.Context, id string, spec engine.ExecSpec, tty bool, cols, rows uint16) (*engine.ExecStream, error) {
	if why := e.NoSessions(); why != "" {
		return nil, fmt.Errorf("%w: %s", engine.ErrUnsupported, why)
	}
	if spec.User != "" && spec.User != "0" && spec.User != "root" {
		return nil, unsupported("a session as user " + spec.User)
	}
	if len(spec.Argv) == 0 {
		return nil, fmt.Errorf("%w: a session needs a program", engine.ErrInvalid)
	}
	sb, p, err := e.runningPod(ctx, id)
	if err != nil {
		return nil, err
	}
	frame, err := sessionFrame(spec)
	if err != nil {
		return nil, err
	}

	s := newSessionStream()
	inR, inW := io.Pipe()
	sio := SessionIO{Stdin: inR, Stdout: s.writer(false), TTY: tty}
	var sizes *sizeQueue
	if tty {
		sizes = newSizeQueue(cols, rows, s.done)
		sio.Sizes = sizes
	} else {
		sio.Stderr = s.writer(true)
	}
	// The process outlives ctx, as the engine's contract has it, and ends
	// when the stream is closed.
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	go e.watchMove(sctx, sb, p, func(err error) {
		s.cut(err)
		cancel()
	})
	go func() {
		err := e.admitted(sctx, p.Name, func() error {
			return e.cfg.Exec.Session(sctx, e.cfg.Namespace, p.Name, v1alpha1.ContainerName, []string{guest.Path, "session"}, sio)
		})
		s.end(err)
		inR.CloseWithError(io.ErrClosedPipe)
		cancel()
	}()
	closeStream := func() {
		inW.Close()
		s.close()
		time.AfterFunc(e.cfg.CloseGrace, cancel)
	}

	octx, ocancel := context.WithTimeout(ctx, sessionOpen)
	defer ocancel()
	if err := s.handshake(octx, inW, frame); err != nil {
		closeStream()
		return nil, err
	}

	stream := &engine.ExecStream{
		Stdin:  inW,
		Stderr: s.stderrSeen,
		Wait:   s.wait,
		Closer: closer(func() error { closeStream(); return nil }),
	}
	if tty {
		stream.Stdout = readerFunc(func(p []byte) (int, error) {
			n, _, err := s.next(p)
			return n, err
		})
		stream.Resize = sizes.resize
	} else {
		stream.Next = s.next
		stream.EndInput = inW.Close
	}
	return stream, nil
}

// sessionFrame is the spec of a session as the helper reads it.
func sessionFrame(spec engine.ExecSpec) ([]byte, error) {
	env := make(map[string]string, len(spec.Env))
	for _, kv := range spec.Env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%w: %q is not NAME=value", engine.ErrInvalid, kv)
		}
		env[k] = v
	}
	p, err := json.Marshal(guest.SessionSpec{Argv: spec.Argv, Env: env, Cwd: spec.WorkingDir})
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := guest.WriteFrame(&b, guest.FrameSpec, p); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// sessionStream carries what the process of a session writes to the one
// reader of the daemon. A writer hands its bytes over only as the reader
// takes them: a client that reads nothing stops the reading of the exec,
// and the program waits, as it does on Docker. Nothing is kept in between.
//
// The cost is a limit of the exec of client-go: a reader of the WebSocket
// that has to wait for this one for more than about 61 seconds misses the
// heartbeat of the connection, and client-go ends the exec. The reader of
// the daemon then gets an error and not the end of the stream, so its
// client sees a cut and never an answer with bytes missing.
type sessionStream struct {
	reqs chan readReq
	// done is closed once the exec ended; err and code say how.
	done chan struct{}
	err  error
	code int
	// stop is closed when the daemon closes the session: it frees a writer
	// that waits for a reader that is gone.
	stop     chan struct{}
	stopOnce sync.Once
	endOnce  sync.Once

	mu       sync.Mutex
	cutErr   error
	pending  []byte // what the handshake read past the helper's last line
	stderrIn bytes.Buffer
}

type readReq struct {
	p    []byte
	resp chan readResp
}

type readResp struct {
	n      int
	stderr bool
}

func newSessionStream() *sessionStream {
	return &sessionStream{reqs: make(chan readReq), done: make(chan struct{}), stop: make(chan struct{})}
}

// errSessionClosed is what a writer gets once the daemon closed the session.
var errSessionClosed = errors.New("the session was closed")

// writer is the output of the exec, or its error output.
func (s *sessionStream) writer(stderr bool) io.Writer {
	return writerFunc(func(p []byte) (int, error) {
		written := 0
		for written < len(p) {
			select {
			case req := <-s.reqs:
				n := copy(req.p, p[written:])
				written += n
				req.resp <- readResp{n: n, stderr: stderr}
			case <-s.stop:
				return written, errSessionClosed
			case <-s.done:
				// A cut: client-go returns before its copies end, and
				// nothing reads what this one holds.
				return written, errSessionClosed
			}
		}
		return written, nil
	})
}

// next gives the next piece of what the process wrote, and whether it went
// to the error output. It ends with io.EOF once the process ended, and with
// the error of the exec where the exec did not end with its process.
func (s *sessionStream) next(p []byte) (int, bool, error) {
	s.mu.Lock()
	if len(s.pending) > 0 {
		n := copy(p, s.pending)
		s.pending = s.pending[n:]
		s.mu.Unlock()
		return n, false, nil
	}
	s.mu.Unlock()
	req := readReq{p: p, resp: make(chan readResp, 1)}
	select {
	case s.reqs <- req:
		r := <-req.resp
		return r.n, r.stderr, nil
	case <-s.done:
		return 0, false, s.ended()
	case <-s.stop:
		select {
		case <-s.done:
			// Ended before the daemon closed it: how it ended is the answer.
			return 0, false, s.ended()
		default:
			return 0, false, errSessionClosed
		}
	}
}

// ended is the end of the stream once the exec ended.
func (s *sessionStream) ended() error {
	if s.err != nil {
		return s.err
	}
	return io.EOF
}

// end records how the exec ended. A process that ended, with any status, is
// the end of the stream; anything else is a cut: the error of the exec, or
// what cut it, such as a move of the sandbox.
func (s *sessionStream) end(err error) {
	s.endOnce.Do(func() {
		var exited utilexec.ExitError
		switch {
		case err == nil:
		case errors.As(err, &exited):
			s.code = exited.ExitStatus()
			err = nil
		}
		s.mu.Lock()
		if s.cutErr != nil {
			err = s.cutErr
		}
		s.mu.Unlock()
		s.err = err
		close(s.done)
	})
}

// cut says why the exec is cut, before the cut ends it.
func (s *sessionStream) cut(err error) {
	s.mu.Lock()
	if s.cutErr == nil {
		s.cutErr = err
	}
	s.mu.Unlock()
}

// close frees a writer that waits for a reader that is gone.
func (s *sessionStream) close() { s.stopOnce.Do(func() { close(s.stop) }) }

// wait gives the exit status of the process once the exec ended.
func (s *sessionStream) wait(ctx context.Context) (int, error) {
	select {
	case <-s.done:
		if s.err != nil {
			return 0, s.err
		}
		return s.code, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// stderrSeen is what the helper wrote to its error output while the session
// started.
func (s *sessionStream) stderrSeen() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(s.stderrIn.String())
}

// handshake waits for the helper's first line, sends the spec, and waits for
// the second line. What came after that line is the program's and the
// reader gets it first.
//
// A helper of an earlier build does not know the command: it says so and
// answers no line. That sandbox gets ErrHelperTooOld. A failure after the
// spec went out is ErrSessionStarted, as the program may run: the manager
// then ends it with the hangup.
func (s *sessionStream) handshake(ctx context.Context, in io.Writer, frame []byte) error {
	var out bytes.Buffer
	readLine := func(want string) error {
		buf := make([]byte, 512)
		for {
			if i := bytes.IndexByte(out.Bytes(), '\n'); i >= 0 {
				got := strings.TrimRight(string(out.Bytes()[:i]), "\r")
				rest := append([]byte(nil), out.Bytes()[i+1:]...)
				out.Reset()
				out.Write(rest)
				if got != want {
					// A helper of an earlier build on a terminal says that it
					// does not know the command on the one output there is.
					return s.notStarted(got, fmt.Errorf("the sandbox's helper answered %q, not %q", got, want))
				}
				return nil
			}
			if out.Len() > maxHandshake {
				return fmt.Errorf("the sandbox's helper answered more than %d bytes and no line", maxHandshake)
			}
			type piece struct {
				n      int
				stderr bool
				err    error
			}
			got := make(chan piece, 1)
			go func() {
				n, stderr, err := s.next(buf)
				got <- piece{n, stderr, err}
			}()
			var pc piece
			select {
			case pc = <-got:
			case <-ctx.Done():
				// The goroutine waits in next, and the close of the caller
				// frees it.
				return fmt.Errorf("the sandbox's helper did not start the session: %w", ctx.Err())
			}
			if pc.stderr {
				s.mu.Lock()
				if s.stderrIn.Len() < maxHandshake {
					s.stderrIn.Write(buf[:pc.n])
				}
				s.mu.Unlock()
			} else {
				out.Write(buf[:pc.n])
			}
			if pc.err != nil {
				return s.notStarted(out.String(), pc.err)
			}
		}
	}
	if err := readLine(guest.SessionReady); err != nil {
		return err
	}
	if _, err := in.Write(frame); err != nil {
		return fmt.Errorf("%w: the spec could not be sent: %v", engine.ErrSessionStarted, err)
	}
	if err := readLine(guest.SessionStart); err != nil {
		return fmt.Errorf("%w: %v", engine.ErrSessionStarted, err)
	}
	s.mu.Lock()
	s.pending = append([]byte(nil), out.Bytes()...)
	s.mu.Unlock()
	return nil
}

// notStarted says why the exec ended before the helper's line came.
func (s *sessionStream) notStarted(out string, err error) error {
	said := strings.TrimSpace(out + "\n" + s.stderrSeen())
	switch {
	case strings.Contains(said, guest.UnknownCommand):
		return fmt.Errorf("%w: it has no session command, which a session on Kubernetes needs. Create the sandbox again, or make it again from a snapshot of it, and it gets the helper of this build", engine.ErrHelperTooOld)
	case errors.Is(err, engine.ErrUnsupported):
		return err
	case errors.Is(err, io.EOF):
		err = errors.New("the exec ended")
	}
	if said != "" {
		return fmt.Errorf("the sandbox's helper did not start the session (%v); it wrote %q", err, said)
	}
	return fmt.Errorf("the sandbox's helper did not start the session: %w", err)
}

// sizeQueue gives client-go the sizes of a session's terminal: the first
// one at once, and each resize after it.
type sizeQueue struct {
	sizes chan remotecommand.TerminalSize
	done  <-chan struct{}
}

func newSizeQueue(cols, rows uint16, done <-chan struct{}) *sizeQueue {
	q := &sizeQueue{sizes: make(chan remotecommand.TerminalSize, 1), done: done}
	q.sizes <- remotecommand.TerminalSize{Width: cols, Height: rows}
	return q
}

// Next is for client-go. Nil ends its loop.
func (q *sizeQueue) Next() *remotecommand.TerminalSize {
	select {
	case s := <-q.sizes:
		return &s
	case <-q.done:
		return nil
	}
}

func (q *sizeQueue) resize(ctx context.Context, cols, rows uint16) error {
	select {
	case q.sizes <- remotecommand.TerminalSize{Width: cols, Height: rows}:
		return nil
	case <-q.done:
		return errors.New("the session has ended")
	case <-ctx.Done():
		return ctx.Err()
	}
}
