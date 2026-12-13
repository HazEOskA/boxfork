package kubeengine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"

	"boxfork/internal/engine"
	"boxfork/internal/guest"
	"boxfork/operator/api/v1alpha1"
)

// A session is a terminal of a person or a port bridge: one exec that lasts
// as long as its client needs it. On Kubernetes it is one exec of the API
// server over a WebSocket, and that exec runs the helper's session command
// (internal/guest/session.go). The command takes the program, its
// environment, its folder and the size of its terminal from its input,
// because the exec has none of them, and runs the program. The mark of the
// session is in that environment, so the hangup of the daemon finds what
// the session left.
//
// After the start, the engine and the command talk in frames: the bytes of
// the program, the end of its input, the size of its terminal, and its
// status. The command ends only once the engine has read the status, as
// the exec of Kubernetes loses what it still carries when its process
// ends; see the top of session.go of the helper.
//
// The WebSocket and not SPDY. Over SPDY, the end of a stream whose program
// does not read its input never returns: client-go's close waits for a
// write that the full connection never takes. Each session that a client
// leaves that way would keep a goroutine and a connection to the API server
// for good. Over a WebSocket the same end returns at once. A server that
// cannot take the exec over a WebSocket gives no session at all.

// minSessionMinor is the first minor version of Kubernetes 1 whose API
// server takes an exec over a WebSocket: the feature gate
// TranslateStreamCloseWebsocketRequests is on by default from 1.30.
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

// DefaultSessionStall is the longest the bytes of a session wait in either
// direction before the engine cuts the session: output that its client does
// not take, or input that its program does not take. The bound is client-go's.
// Its WebSocket sends a heartbeat each 5 seconds and ends the exec when no
// answer comes in 61 seconds, or when one of its own writes waits for 60
// seconds; while bytes wait, neither the heartbeat nor its answer moves. An
// exec that client-go ends that way keeps a goroutine of its heartbeat, a
// connection to the API server and the memory of both for as long as the API
// service runs. So the engine ends the session first, with time to spare,
// and its close ends each of them.
const DefaultSessionStall = 45 * time.Second

// DefaultSessionBeat is how often the engine sends the helper of a session
// a frame at the latest: FrameBeat where nothing else goes. A helper that
// gets no frame for four beats, while it waits for one, takes the engine for
// gone, ends each process of its session and then itself. So an API service
// that was killed leaves no session in a pod for longer than that, and an
// idle session that the API service holds stays open for hours.
const DefaultSessionBeat = 15 * time.Second

// SessionIO is what a session's exec carries.
type SessionIO struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Session runs a process for a session over the WebSocket of the exec API,
// and returns when the process has ended or ctx has. It does not fall back
// to SPDY; a server that cannot take the WebSocket gives an error that
// wraps engine.ErrUnsupported.
func (r RemoteExec) Session(ctx context.Context, namespace, pod, container string, argv []string, s SessionIO) error {
	req := r.REST.Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: container, Command: argv, Stdin: true, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	ws, err := remotecommand.NewWebSocketExecutor(r.Config, "GET", req.URL().String())
	if err != nil {
		return err
	}
	err = ws.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: s.Stdin, Stdout: s.Stdout, Stderr: s.Stderr})
	if refusedWebSocket(err) {
		return fmt.Errorf("%w: %s (%v)", engine.ErrUnsupported, noWebSocket, err)
	}
	return err
}

// refusedWebSocket says whether err is a server, or a proxy before it, that
// does not take the exec over a WebSocket. A refusal of the API server with
// a status of its own, such as a policy that forbids the exec, is not that:
// the server took the WebSocket and said no. The one status that is a
// refusal of the WebSocket is "Upgrade request required": a proxy that drops
// the upgrade passes a plain request, and the API server answers that.
//
// The error is of the package httpstream of k8s.io/streaming, which client-go
// uses from 0.35. The type of the same name in k8s.io/apimachinery is
// another type, and no error of client-go is of it.
func refusedWebSocket(err error) bool {
	if httpstream.IsHTTPSProxyError(err) {
		return true
	}
	var failed *httpstream.UpgradeFailureError
	if !errors.As(err, &failed) {
		return false
	}
	var status apierrors.APIStatus
	if !errors.As(failed.Cause, &status) {
		return true
	}
	s := status.Status()
	return s.Code == http.StatusBadRequest && strings.Contains(s.Message, "Upgrade request required")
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
	return e.session(ctx, id, spec, &guest.TermSize{Cols: cols, Rows: rows})
}

// ExecPipes starts a session's program without a terminal: a port bridge,
// or a terminal session of a client whose own input is a pipe.
func (e *Engine) ExecPipes(ctx context.Context, id string, spec engine.ExecSpec) (*engine.ExecStream, error) {
	return e.session(ctx, id, spec, nil)
}

func (e *Engine) session(ctx context.Context, id string, spec engine.ExecSpec, term *guest.TermSize) (*engine.ExecStream, error) {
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
	frame, err := sessionFrame(spec, term, e.cfg.SessionBeat)
	if err != nil {
		return nil, err
	}

	s := newSessionStream()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s.fw = guest.NewFrameWriter(inW)
	sio := SessionIO{Stdin: sentInput{r: inR, since: &s.sending}, Stdout: heldOutput{w: outW, since: &s.holding}, Stderr: s.stderrSink()}
	// The process outlives ctx, as the engine's contract has it, and ends
	// when the stream is closed.
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cut := func(err error) {
		s.cut(err)
		cancel()
	}
	go e.watchMove(sctx, sb, p, cut)
	go s.watch(sctx, e.cfg.SessionStall, cut)
	go func() {
		err := e.admitted(sctx, p.Name, func() error {
			return e.cfg.Exec.Session(sctx, e.cfg.Namespace, p.Name, v1alpha1.ContainerName, []string{guest.Path, "session"}, sio)
		})
		s.execEnded(err)
		// The reader of the output has all of it, and the input goes
		// nowhere now.
		outW.Close()
		inR.CloseWithError(io.ErrClosedPipe)
		cancel()
	}()
	// A close ends the exec, and not its input first. client-go writes the
	// end of the input with the deadline of its last write of input, 60
	// seconds after it; that write then times out, and its heartbeat goes
	// on for as long as the API service runs. The helper sees the end of
	// its input when the exec ends, and it closes the input of the program
	// then.
	closeStream := func() {
		s.close()
		time.AfterFunc(e.cfg.CloseGrace, cancel)
	}

	started := make(chan error, 1)
	go s.run(outR, inW, frame, started)
	octx, ocancel := context.WithTimeout(ctx, sessionOpen)
	defer ocancel()
	select {
	case err := <-started:
		if err != nil {
			closeStream()
			return nil, err
		}
	case <-octx.Done():
		closeStream()
		err := fmt.Errorf("the sandbox's helper did not start the session: %w", octx.Err())
		if s.specSent.Load() {
			err = fmt.Errorf("%w: %v", engine.ErrSessionStarted, err)
		}
		return nil, err
	}

	go s.beat(sctx, e.cfg.SessionBeat)

	stream := &engine.ExecStream{
		Stdin:  writerFunc(s.input),
		Stderr: s.stderrSeen,
		Wait:   s.wait,
		Closer: closer(func() error { closeStream(); return nil }),
	}
	if term != nil {
		stream.Stdout = readerFunc(func(p []byte) (int, error) {
			n, _, err := s.next(p)
			return n, err
		})
		stream.Resize = s.resize
	} else {
		stream.Next = s.next
		stream.EndInput = func() error { return s.fw.Write(guest.FrameStdinEOF, nil) }
	}
	return stream, nil
}

// sessionFrame is the spec of a session as the helper reads it.
func sessionFrame(spec engine.ExecSpec, term *guest.TermSize, beat time.Duration) ([]byte, error) {
	env := make(map[string]string, len(spec.Env))
	for _, kv := range spec.Env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%w: %q is not NAME=value", engine.ErrInvalid, kv)
		}
		env[k] = v
	}
	if term != nil && (term.Cols == 0 || term.Rows == 0) {
		return nil, fmt.Errorf("%w: a terminal of %dx%d has no room", engine.ErrInvalid, term.Cols, term.Rows)
	}
	p, err := json.Marshal(guest.SessionSpec{Argv: spec.Argv, Env: env, Cwd: spec.WorkingDir, Term: term, BeatMS: beat.Milliseconds()})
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

// sessionStream carries what the program of a session writes to the one
// reader of the daemon. A frame of output is handed over only as the reader
// takes it: a client that reads nothing stops the reading of the exec, and
// the program waits, as it does on Docker. Nothing is kept in between. The
// end of the stream is the program's status frame, and nothing else: an
// exec that ends without it is a cut, and the reader gets an error and not
// the end of the stream, so its client never sees an answer with bytes
// missing as a whole one.
type sessionStream struct {
	// fw writes frames to the helper, on the input of the exec.
	fw *guest.FrameWriter

	reqs chan readReq
	// done is closed once the stream ended; err and code say how.
	done chan struct{}
	err  error
	code int
	// stop is closed when the daemon closes the session: it frees a writer
	// that waits for a reader that is gone.
	stop     chan struct{}
	stopOnce sync.Once
	endOnce  sync.Once
	// cutCh is closed by a cut, which frees a frame that waits for the
	// reader.
	cutCh   chan struct{}
	cutOnce sync.Once

	specSent atomic.Bool
	// holding is when client-go began to wait for the engine to take a
	// piece of output, and sending when client-go began to send a piece of
	// input that the exec has not taken, in nanoseconds of the clock; 0
	// when it waits for neither. While client-go waits, its connection is
	// not read, and its heartbeat does not move. inFrame is when the
	// engine began to read a frame that is not whole yet.
	holding, sending, inFrame atomic.Int64

	mu       sync.Mutex
	cutErr   error
	execErr  error
	execDone bool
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
	return &sessionStream{
		reqs:  make(chan readReq),
		done:  make(chan struct{}),
		stop:  make(chan struct{}),
		cutCh: make(chan struct{}),
	}
}

// errSessionClosed is what a reader gets once the daemon closed the session.
var errSessionClosed = errors.New("the session was closed")

// run reads what the helper writes: its two lines, with the spec in
// between, and then its frames, until the stream ends. Where it stops
// before the end of the exec, client-go reads the rest and drops it.
func (s *sessionStream) run(out io.Reader, in io.Writer, frame []byte, started chan<- error) {
	br := bufio.NewReaderSize(out, maxHandshake)
	if err := s.handshake(br, in, frame); err != nil {
		started <- err
		return
	}
	started <- nil
	for {
		typ, p, err := s.readFrame(br)
		if err != nil {
			s.end(s.lost(err), 0)
			return
		}
		switch typ {
		case guest.FrameStdout, guest.FrameStderr:
			if !s.deliver(p, typ == guest.FrameStderr) {
				// The daemon closed the session, or a cut ended it.
				s.end(s.lost(errSessionClosed), 0)
				return
			}
		case guest.FrameExit:
			var x guest.Exit
			if err := json.Unmarshal(p, &x); err != nil {
				s.end(fmt.Errorf("the sandbox's helper sent a status that cannot be read: %w", err), 0)
				return
			}
			s.end(nil, x.ExitCode)
			// The helper ends now; until this frame it kept the exec, so
			// that nothing that the exec carried before the status was lost.
			go s.fw.Write(guest.FrameExitRead, nil)
			return
		default:
			s.end(fmt.Errorf("the sandbox's helper sent a frame of type 0x%02x, which a session does not have", typ), 0)
			return
		}
	}
}

// readFrame reads one frame of the helper. What answers runs in the
// sandbox, so the engine takes no frame larger than a helper sends: a
// program in the sandbox can write to the output of its helper, and a frame
// of megabytes held for each of many sessions would fill the memory of the
// API service. A larger one is a cut at once, and watch cuts a frame that
// stays unfinished.
func (s *sessionStream) readFrame(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:1]); err != nil {
		return 0, nil, err
	}
	s.inFrame.Store(time.Now().UnixNano())
	defer s.inFrame.Store(0)
	if _, err := io.ReadFull(r, hdr[1:]); err != nil {
		return 0, nil, io.ErrUnexpectedEOF
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > guest.MaxSessionFrame {
		return 0, nil, fmt.Errorf("the sandbox's helper sent a frame of %d bytes, more than the %d of a frame of a session", n, guest.MaxSessionFrame)
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return hdr[0], p, nil
}

// beat sends FrameBeat each period, so that the helper knows that the
// engine is there: see DefaultSessionBeat. It ends with the session.
func (s *sessionStream) beat(ctx context.Context, period time.Duration) {
	if period <= 0 {
		return
	}
	tick := time.NewTicker(period)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-s.stop:
			return
		case <-tick.C:
			s.fw.Write(guest.FrameBeat, nil)
		}
	}
}

// lost says why the stream ended before the status of the program: the
// cut, the error of the exec, or the end of the exec without the status.
func (s *sessionStream) lost(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.cutErr != nil:
		return s.cutErr
	case s.execErr != nil:
		return s.execErr
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return engine.Said{Text: "the exec of the session ended before the status of its program: the program, or the sandbox, was ended from outside the session"}
	}
	return err
}

// deliver hands one frame of output to the reader, and reports false where
// the session was closed or cut first.
func (s *sessionStream) deliver(p []byte, stderr bool) bool {
	for len(p) > 0 {
		select {
		case req := <-s.reqs:
			n := copy(req.p, p)
			p = p[n:]
			req.resp <- readResp{n: n, stderr: stderr}
		case <-s.stop:
			return false
		case <-s.cutCh:
			return false
		}
	}
	return true
}

// next gives the next piece of what the program wrote, and whether it went
// to the error output. It ends with io.EOF once the program ended and the
// reader has each byte that it wrote, and with the error of the session
// where the session ended in another way.
func (s *sessionStream) next(p []byte) (int, bool, error) {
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

// ended is the end of the stream once it ended.
func (s *sessionStream) ended() error {
	if s.err != nil {
		return s.err
	}
	return io.EOF
}

// end records how the stream ended: the status of the program, or an error.
func (s *sessionStream) end(err error, code int) {
	s.endOnce.Do(func() {
		s.err, s.code = err, code
		close(s.done)
	})
}

// execEnded records the end of the exec, which ends the stream once its
// output is read.
func (s *sessionStream) execEnded(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.execDone = true
	if err != nil && !errors.Is(err, context.Canceled) {
		s.execErr = err
	}
}

// cut says why the session is cut, before the cut ends it, and frees the
// frame that waits for the reader.
func (s *sessionStream) cut(err error) {
	s.mu.Lock()
	if s.cutErr == nil {
		s.cutErr = err
	}
	s.mu.Unlock()
	s.cutOnce.Do(func() { close(s.cutCh) })
}

// close frees a frame that waits for a reader that is gone.
func (s *sessionStream) close() { s.stopOnce.Do(func() { close(s.stop) }) }

// watch cuts the session once its bytes waited for limit in either
// direction: see DefaultSessionStall. It ends with the session.
func (s *sessionStream) watch(ctx context.Context, limit time.Duration, cut func(error)) {
	tick := time.NewTicker(max(limit/20, 10*time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-tick.C:
		}
		if since := s.holding.Load(); since != 0 && time.Since(time.Unix(0, since)) >= limit {
			cut(engine.Said{Text: fmt.Sprintf("the client of the session left its output waiting for %s, the longest that the bytes of a session on Kubernetes may wait", limit)})
			return
		}
		if since := s.inFrame.Load(); since != 0 && time.Since(time.Unix(0, since)) >= limit {
			cut(engine.Said{Text: fmt.Sprintf("the sandbox's helper left a frame unfinished for %s, the longest that the bytes of a session on Kubernetes may wait", limit)})
			return
		}
		if since := s.sending.Load(); since != 0 && time.Since(time.Unix(0, since)) >= limit {
			cut(engine.Said{Text: fmt.Sprintf("the program of the session took none of its input for %s, the longest that the bytes of a session on Kubernetes may wait", limit)})
			return
		}
	}
}

// heldOutput is the output of the exec as client-go writes it. A write
// waits until the engine took the piece, which it does as the reader of
// the daemon takes the frames; since says from when it waits. A reader that
// takes a little at a time takes a piece slowly, and client-go waits all
// that time.
type heldOutput struct {
	w     io.Writer
	since *atomic.Int64
}

func (o heldOutput) Write(p []byte) (int, error) {
	o.since.Store(time.Now().UnixNano())
	defer o.since.Store(0)
	return o.w.Write(p)
}

// sentInput is the input of the exec as client-go reads it. Between a read
// that gave client-go bytes and its next read, client-go sends those bytes;
// since says from when. With keep, since stays at the last read that gave
// bytes: when client-go last wrote input.
type sentInput struct {
	r     io.Reader
	since *atomic.Int64
	keep  bool
}

func (in sentInput) Read(p []byte) (int, error) {
	if !in.keep {
		in.since.Store(0)
	}
	n, err := in.r.Read(p)
	if n > 0 {
		in.since.Store(time.Now().UnixNano())
	}
	return n, err
}

// input sends bytes of the client to the program.
func (s *sessionStream) input(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		k := min(len(p), 32<<10)
		if err := s.fw.Write(guest.FrameStdin, p[:k]); err != nil {
			return n, err
		}
		n += k
		p = p[k:]
	}
	return n, nil
}

// resize sets the size of the program's terminal.
func (s *sessionStream) resize(ctx context.Context, cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return fmt.Errorf("%w: a terminal of %dx%d has no room", engine.ErrInvalid, cols, rows)
	}
	select {
	case <-s.done:
		return errors.New("the session has ended")
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	p, err := json.Marshal(guest.TermSize{Cols: cols, Rows: rows})
	if err != nil {
		return err
	}
	return s.fw.Write(guest.FrameResize, p)
}

// wait gives the exit status of the program once the stream ended.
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

// stderrSink takes the error output of the exec. Only the helper writes
// there, and only to say why a session did not start; it keeps the start
// of that and never holds client-go up.
func (s *sessionStream) stderrSink() io.Writer {
	return writerFunc(func(p []byte) (int, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if room := maxHandshake - s.stderrIn.Len(); room > 0 {
			s.stderrIn.Write(p[:min(len(p), room)])
		}
		return len(p), nil
	})
}

// stderrSeen is what the helper wrote to its error output.
func (s *sessionStream) stderrSeen() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(s.stderrIn.String())
}

// handshake waits for the helper's first line, sends the spec, and waits for
// the second line.
//
// A helper of an earlier build does not know the command: it says so and
// answers no line. That sandbox gets ErrHelperTooOld. A failure after the
// spec went out is ErrSessionStarted, as the program may run: the manager
// then ends it with the hangup.
func (s *sessionStream) handshake(out *bufio.Reader, in io.Writer, frame []byte) error {
	if err := s.readLine(out, guest.SessionReady); err != nil {
		return err
	}
	s.specSent.Store(true)
	if _, err := in.Write(frame); err != nil {
		return fmt.Errorf("%w: the spec could not be sent: %v", engine.ErrSessionStarted, err)
	}
	if err := s.readLine(out, guest.SessionStart); err != nil {
		return fmt.Errorf("%w: %v", engine.ErrSessionStarted, err)
	}
	return nil
}

// readLine reads one line of the helper, of at most maxHandshake bytes.
func (s *sessionStream) readLine(out *bufio.Reader, want string) error {
	line, err := out.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return fmt.Errorf("the sandbox's helper answered more than %d bytes and no line", maxHandshake)
	}
	if err != nil {
		return s.notStarted(string(line), err)
	}
	if got := strings.TrimRight(string(line), "\r\n"); got != want {
		return s.notStarted(got, fmt.Errorf("the sandbox's helper answered %q, not %q", got, want))
	}
	return nil
}

// notStarted says why the exec ended before the helper's line came.
func (s *sessionStream) notStarted(out string, err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
		// What the exec ended with says more.
		s.mu.Lock()
		if s.execErr != nil {
			err = s.execErr
		}
		s.mu.Unlock()
	}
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
