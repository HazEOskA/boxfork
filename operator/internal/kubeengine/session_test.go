package kubeengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/streaming/pkg/httpstream"

	"boxfork/internal/api"
	"boxfork/internal/client"
	"boxfork/internal/engine"
	"boxfork/internal/guest"
	"boxfork/internal/sandbox"
	"boxfork/operator/api/v1alpha1"
)

// guestMainMark turns this test binary into the helper, as a sandbox runs
// it: the session command and the bridge are processes of their own.
const guestMainMark = "BOXFORK_TEST_GUEST_MAIN"

func init() {
	if os.Getenv(guestMainMark) != "" {
		os.Exit(guest.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
}

// helperCmd is the helper's command args, as an exec of a sandbox runs it.
func helperCmd(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), guestMainMark+"=1")
	return cmd
}

// theHelper stands in for the exec of the API server. A command runs the
// helper's own code in this process, as the test engine of the daemon
// does. A session runs the helper's session command as a process of this
// machine, and that runs the program of the session. What a test checks is
// thus what the helper and the engine say to each other.
//
// Like the exec of Kubernetes, it drops what it still carries when the
// helper ends: the bytes that the engine has not read yet.
type theHelper struct {
	// old answers as a helper of a build before the session command.
	old bool
	// refuse is what a session gets in place of its exec: a server that does
	// not take the WebSocket, for one.
	refuse error
	// cutAfter cuts the exec of a session once the helper wrote that many
	// bytes, as client-go cuts a WebSocket whose heartbeat did not come.
	cutAfter int

	mu    sync.Mutex
	argv  [][]string // the command line of each session's exec
	specs []guest.SessionSpec
}

// exitOf is what client-go gives for a process that ended with code.
func exitOf(code int) error {
	if code == 0 {
		return nil
	}
	return utilexec.CodeExitError{Err: fmt.Errorf("command terminated with exit code %d", code), Code: code}
}

func (h *theHelper) Stream(ctx context.Context, namespace, pod, container string, argv []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(argv) == 0 || argv[0] != guest.Path {
		return fmt.Errorf("an exec of %q, which is not the helper", argv)
	}
	return exitOf(guest.Main(argv[1:], stdin, stdout, stderr))
}

// errCut is what client-go gives when it ends a WebSocket whose heartbeat
// did not come in time.
var errCut = errors.New("error reading from error stream: next reader: read tcp 10.244.0.5:51234->10.96.0.1:443: i/o timeout")

func (h *theHelper) Session(ctx context.Context, namespace, pod, container string, argv []string, s SessionIO) error {
	h.mu.Lock()
	h.argv = append(h.argv, argv)
	h.mu.Unlock()
	if h.refuse != nil {
		return h.refuse
	}
	if !slices.Equal(argv, []string{guest.Path, "session"}) {
		return fmt.Errorf("an exec of %q, which is not the helper's session command", argv)
	}
	if h.old {
		fmt.Fprintf(s.Stderr, "guest: %s %q\n", guest.UnknownCommand, "session")
		return exitOf(2)
	}
	cmd := helperCmd("session")
	cmd.Stderr = s.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout = outW
	if err := cmd.Start(); err != nil {
		return err
	}
	outW.Close()
	// Not waited for: an exec ends with its process, whatever its input
	// still holds.
	go func() {
		io.Copy(in, &specTap{r: s.Stdin, spec: func(spec guest.SessionSpec) {
			h.mu.Lock()
			h.specs = append(h.specs, spec)
			h.mu.Unlock()
		}})
		in.Close()
	}()
	var out io.Writer = s.Stdout
	cut := make(chan struct{})
	if h.cutAfter > 0 {
		out = &cutter{w: s.Stdout, left: h.cutAfter, cut: cut}
	}
	go io.Copy(out, outR)
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		// What the engine has not read yet is lost with the process.
		outR.Close()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exitOf(exit.ExitCode())
		}
		return err
	case <-cut:
		cmd.Process.Kill()
		<-ended
		outR.Close()
		return errCut
	case <-ctx.Done():
		cmd.Process.Kill()
		<-ended
		outR.Close()
		return ctx.Err()
	}
}

// specTap passes the input of a session on and reads the spec in it.
type specTap struct {
	r    io.Reader
	buf  bytes.Buffer
	done bool
	spec func(guest.SessionSpec)
}

func (t *specTap) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if !t.done && n > 0 {
		t.buf.Write(p[:n])
		if typ, b, ferr := guest.ReadFrame(bytes.NewReader(t.buf.Bytes())); ferr == nil {
			t.done = true
			var spec guest.SessionSpec
			if typ == guest.FrameSpec && json.Unmarshal(b, &spec) == nil {
				t.spec(spec)
			}
		}
	}
	return n, err
}

// cutter passes bytes on until left runs out, and then says that the exec
// is cut.
type cutter struct {
	w    io.Writer
	left int
	cut  chan struct{}
	once sync.Once
}

func (c *cutter) Write(p []byte) (int, error) {
	if len(p) <= c.left {
		c.left -= len(p)
		return c.w.Write(p)
	}
	if c.left > 0 {
		c.w.Write(p[:c.left])
		c.left = 0
	}
	c.once.Do(func() { close(c.cut) })
	return 0, io.ErrClosedPipe
}

// onKubernetes serves the daemon's API on the engine of Kubernetes, with one
// Sandbox made as kubectl makes one and taken in by the manager.
func onKubernetes(t *testing.T, h *theHelper) (*client.Client, *bed, string) {
	t.Helper()
	b := newBed(t, nil)
	b.e.cfg.Exec = h
	b.e.cfg.ServerVersion = "v1.37.0"
	sb := &v1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: ns},
		Spec:       v1alpha1.SandboxSpec{Image: "python:3.12"},
	}
	if err := b.c.Create(ctx, sb); err != nil {
		t.Fatal(err)
	}
	mgr, err := sandbox.New(ctx, sandbox.Config{
		Engine:    b.e,
		Helper:    func(string) ([]byte, error) { return []byte("helper"), nil },
		StatePath: filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := b.e.Found(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if added, _ := mgr.Adopt(ctx, found); !slices.Equal(added, []string{"demo"}) {
		t.Fatalf("the manager took in %q, want the Sandbox made with kubectl", added)
	}
	ts := httptest.NewServer((&api.Server{Manager: mgr, Key: "k"}).Handler())
	t.Cleanup(ts.Close)
	c, err := client.New(ts.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	return c, b, "demo"
}

// serve answers each connection on a port of this machine with what speak
// does, and gives the port.
func serve(t *testing.T, speak func(net.Conn)) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { speak(c); c.Close() }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// A port bridge on Kubernetes is the helper's bridge command, started by
// the session command with the mark of the bridge, and it carries the bytes
// of the port both ways with the end of the client's input. The mark is in
// the spec on the input of the exec and not on its command line, which the
// API server is sent.
func TestAPortBridgeOnKubernetesCarriesTheBytesOfThePort(t *testing.T) {
	h := &theHelper{}
	c, _, id := onKubernetes(t, h)
	port := serve(t, func(conn net.Conn) {
		got, _ := io.ReadAll(conn)
		fmt.Fprintf(conn, "the port read %q", got)
	})
	br, err := c.Bridge(ctx, id, port)
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	io.WriteString(br, "a request")
	if err := br.EndInput(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("the bridge ended with %v and not with the end of the port's stream", err)
	}
	if want := `the port read "a request"`; string(got) != want {
		t.Fatalf("the client read %q, want %q", got, want)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.specs) != 1 {
		t.Fatalf("%d sessions, want 1", len(h.specs))
	}
	spec := h.specs[0]
	if want := []string{guest.Path, "bridge", fmt.Sprint(port)}; !slices.Equal(spec.Argv, want) {
		t.Fatalf("the session ran %q, want %q", spec.Argv, want)
	}
	if !strings.HasPrefix(spec.Env[sandbox.SessionEnv], "port_") {
		t.Fatalf("the bridge has no mark of its own: %v", spec.Env)
	}
	if want := []string{guest.Path, "session"}; !slices.Equal(h.argv[0], want) {
		t.Fatalf("the exec's command line is %q, want %q and nothing of the client's", h.argv[0], want)
	}
}

// A port that nothing listens on is the bridge's own answer, before the
// upgrade, as on a daemon.
func TestAPortBridgeOnKubernetesToAPortWithNothingOnItIsRefused(t *testing.T) {
	c, _, id := onKubernetes(t, &theHelper{})
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	_, err := c.Bridge(ctx, id, port)
	var e *client.Error
	if !errors.As(err, &e) || e.Status != http.StatusBadGateway || e.Code != sandbox.CodePortClosed {
		t.Fatalf("a bridge to a port with nothing on it gave %v, want 502 %s", err, sandbox.CodePortClosed)
	}
}

// An exec that client-go cuts, as it does when the daemon's reader waited
// for its client for longer than the heartbeat of the WebSocket allows,
// reaches the client as a cut and never as the end of the port's stream:
// what the client has is not the whole answer.
func TestABridgeWhoseExecIsCutReachesTheClientAsACut(t *testing.T) {
	h := &theHelper{cutAfter: 64 << 10}
	c, _, id := onKubernetes(t, h)
	port := serve(t, func(conn net.Conn) {
		conn.Write(make([]byte, 1<<20))
	})
	br, err := c.Bridge(ctx, id, port)
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	got, err := io.ReadAll(br)
	if !errors.Is(err, client.ErrBridgeCut) {
		t.Fatalf("after %d bytes the bridge ended with %v, want a cut", len(got), err)
	}
	if len(got) >= 1<<20 {
		t.Fatalf("the client read all %d bytes of a cut bridge", len(got))
	}
}

// A reader that pauses after the program ended gets each byte that the
// program wrote and the end of the stream, as on Docker: the exec of
// Kubernetes drops what it still carries when its process ends, so the
// helper ends only after the engine read the status of the program. A
// small output is all on its way when the program ends; a large one is
// still with the program. A port bridge is such a program as well.
func TestAReaderThatPausesAfterTheEndGetsTheWholeOutput(t *testing.T) {
	_, b, id := onKubernetes(t, &theHelper{})
	for _, size := range []int{48 << 10, 2 << 20} {
		port := serve(t, func(conn net.Conn) {
			io.Copy(io.Discard, conn)
			conn.Write(pattern(size))
		})
		for _, argv := range [][]string{
			{"sh", "-c", fmt.Sprintf("head -c %d /dev/zero | tr '\\0' 'x'; exit 5", size)},
			{guest.Path, "bridge", fmt.Sprint(port)},
		} {
			st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: argv})
			if err != nil {
				t.Fatal(err)
			}
			st.EndInput()
			var got bytes.Buffer
			buf := make([]byte, 1024)
			n, _, err := st.Next(buf)
			if err != nil {
				t.Fatal(err)
			}
			got.Write(buf[:n])
			time.Sleep(time.Second)
			for {
				n, _, err := st.Next(buf)
				got.Write(buf[:n])
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("%q, %d bytes: after %d bytes the session ended with %v, want its end", argv[0], size, got.Len(), err)
				}
			}
			code, err := st.Wait(ctx)
			st.Close()
			want, wantCode := bytes.Repeat([]byte("x"), size), 5
			if argv[0] == guest.Path {
				want, wantCode = append([]byte(guest.BridgeOK+"\n"), pattern(size)...), 0
			}
			if !bytes.Equal(got.Bytes(), want) || err != nil || code != wantCode {
				t.Fatalf("%q, %d bytes: the reader got %d bytes and the status %d %v, want all and %d", argv[0], size, got.Len(), code, err, wantCode)
			}
		}
	}
}

// pattern is n bytes that are not all the same.
func pattern(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(i*7 + 13)
	}
	return p
}

// A terminal session on Kubernetes runs the program of the client with its
// environment, its folder and the mark of the session, and it has the two
// outputs apart, the end of the input, and the exit status of the program.
func TestATerminalSessionOnKubernetesRunsTheProgramOfTheClient(t *testing.T) {
	h := &theHelper{}
	c, _, id := onKubernetes(t, h)
	dir := t.TempDir()
	sh, err := c.Shell(ctx, id, client.ShellOptions{
		Argv: []string{"sh", "-c", `printf '%s|%s|%s|' "$BOXFORK_SESSION" "$GREETING" "$(pwd -P)"; cat; echo to-the-error-output >&2; exit 3`},
		Env:  map[string]string{"GREETING": "hello"},
		Cwd:  dir,
		TTY:  boolp(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Close()
	sh.Write([]byte("typed"))
	sh.EndInput()
	var out, errOut strings.Builder
	for {
		p, stderr, err := sh.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("the session ended with %v; output so far %q", err, out.String())
		}
		if stderr {
			errOut.Write(p)
		} else {
			out.Write(p)
		}
	}
	code, ok := sh.ExitCode()
	if !ok || code != 3 {
		t.Fatalf("exit %d %v, want 3", code, ok)
	}
	real, _ := filepath.EvalSymlinks(dir)
	parts := strings.Split(out.String(), "|")
	if len(parts) != 4 || !strings.HasPrefix(parts[0], "term_") || parts[1] != "hello" || parts[2] != real || parts[3] != "typed" {
		t.Fatalf("the program wrote %q", out.String())
	}
	if strings.TrimSpace(errOut.String()) != "to-the-error-output" {
		t.Fatalf("the error output is %q", errOut.String())
	}
}

func boolp(b bool) *bool { return &b }

// A session on a terminal gives the terminal its size at once, and each
// resize after that. The terminal is the helper's: the exec has none.
func TestASessionOnATerminalGetsItsSizeAndEachResize(t *testing.T) {
	h := &theHelper{}
	_, b, id := onKubernetes(t, h)
	st, err := b.e.ExecTTY(ctx, id, engine.ExecSpec{Argv: []string{"sh", "-c", "stty size; read line; stty size; echo got $line"}}, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var shown strings.Builder
	buf := make([]byte, 256)
	for !strings.Contains(shown.String(), "30 100\r\n") {
		n, err := st.Stdout.Read(buf)
		shown.Write(buf[:n])
		if err != nil {
			t.Fatalf("the terminal showed %q, %v, and not its first size", shown.String(), err)
		}
	}
	if err := st.Resize(ctx, 120, 40); err != nil {
		t.Fatal(err)
	}
	io.WriteString(st.Stdin, "it\n")
	rest, err := io.ReadAll(st.Stdout)
	if err != nil || !strings.Contains(string(rest), "40 120\r\ngot it\r\n") {
		t.Fatalf("after the resize the terminal showed %q, %v", rest, err)
	}
	if code, err := st.Wait(ctx); err != nil || code != 0 {
		t.Fatalf("wait: %d %v", code, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.specs) != 1 || h.specs[0].Term == nil || *h.specs[0].Term != (guest.TermSize{Cols: 100, Rows: 30}) {
		t.Fatalf("the spec asked for the terminal %+v", h.specs)
	}
}

// A sandbox whose pod has the helper of a build before the session command
// has no session; the answer says to make it again, as a port bridge to an
// older sandbox does on a daemon.
func TestASandboxWithAnOlderHelperHasNoSessionOnKubernetes(t *testing.T) {
	c, _, id := onKubernetes(t, &theHelper{old: true})
	_, err := c.Bridge(ctx, id, 8000)
	var e *client.Error
	if !errors.As(err, &e) || e.Status != http.StatusConflict || e.Code != sandbox.CodeHelperTooOld || !strings.Contains(e.Message, "Create the sandbox again") {
		t.Fatalf("a bridge gave %v, want 409 %s that says to make the sandbox again", err, sandbox.CodeHelperTooOld)
	}
	_, err = c.Shell(ctx, id, client.ShellOptions{TTY: boolp(true)})
	if !errors.As(err, &e) || e.Status != http.StatusConflict || e.Code != sandbox.CodeHelperTooOld {
		t.Fatalf("a terminal session gave %v, want 409 %s", err, sandbox.CodeHelperTooOld)
	}
}

// A cluster whose API server does not take the exec over a WebSocket has no
// session: an older version is known before the sandbox is touched, and a
// refusal of the WebSocket at the exec says the same. Neither falls back to
// SPDY.
func TestAClusterWithoutTheWebSocketExecHasNoSession(t *testing.T) {
	b := newBed(t, nil)
	for v, holds := range map[string]bool{"v1.29.3-eks-1234": false, "v1.30.0": true, "v1.37.0": true, "": true} {
		b.e.cfg.ServerVersion = v
		if why := b.e.NoSessions(); (why == "") != holds {
			t.Fatalf("Kubernetes %q: NoSessions says %q", v, why)
		}
	}

	h := &theHelper{refuse: fmt.Errorf("%w: %s", engine.ErrUnsupported, noWebSocket)}
	c, _, id := onKubernetes(t, h)
	_, err := c.Bridge(ctx, id, 8000)
	var e *client.Error
	if !errors.As(err, &e) || e.Status != http.StatusNotImplemented || e.Code != "unsupported" || !strings.Contains(e.Message, "1.30") {
		t.Fatalf("a bridge gave %v, want 501 unsupported that names Kubernetes 1.30", err)
	}

	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "demo", errors.New("denied by a policy"))
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&httpstream.UpgradeFailureError{Cause: errors.New("websocket: bad handshake (400 Bad Request)")}, true},
		{&httpstream.UpgradeFailureError{Cause: errors.New(`invalid protocol, expected one of ["v5.channel.k8s.io"], got ""`)}, true},
		{&httpstream.UpgradeFailureError{Cause: forbidden}, false},
		{errCut, false},
		{nil, false},
	} {
		if got := refusedWebSocket(c.err); got != c.want {
			t.Fatalf("refusedWebSocket(%v) = %v", c.err, got)
		}
	}
}

// A move that holds the pod of a session cuts the session: the reader gets
// the reason and not the end of the stream.
func TestAMoveCutsASession(t *testing.T) {
	_, b, id := onKubernetes(t, &theHelper{})
	var pod corev1.Pod
	if err := b.c.Get(ctx, types.NamespacedName{Namespace: ns, Name: id}, &pod); err != nil {
		t.Fatal(err)
	}
	pod.UID = "uid-pod"
	if err := b.c.Update(ctx, &pod); err != nil {
		t.Fatal(err)
	}
	st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sleep", "30"}})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	read := make(chan error, 1)
	go func() {
		_, _, err := st.Next(make([]byte, 64))
		read <- err
	}()
	b.setStatus(id, func(s *v1alpha1.SandboxStatus) {
		s.Move = &v1alpha1.SandboxMove{Step: v1alpha1.MoveSaving, From: "node-1", Pod: id, PodUID: "uid-pod"}
	})
	select {
	case err := <-read:
		if err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "moves to another node") {
			t.Fatalf("the session ended with %v, want the move", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a move did not cut the session")
	}
	if _, err := st.Wait(ctx); err == nil {
		t.Fatal("a session that a move cut has an exit status")
	}
}

// denial is what client-go gives for an exec that the chart's admission
// policy refuses, as the API server of Kubernetes 1.37 words it.
func denial(pod string) error {
	return fmt.Errorf(`unable to upgrade connection: pods %q is forbidden: ValidatingAdmissionPolicy 'boxfork-bf-exec' with binding 'boxfork-bf-exec' denied request: the API service of boxfork runs processes only in the pods of its sandboxes, and %s is not one`, pod, pod)
}

// The admission policy sees the pod of a new sandbox some time after the
// operator lists it. A command and a session that the policy refuses in
// that time run once it lets them; one that it keeps refusing gets the
// refusal.
func TestAnExecWaitsForThePolicyToSeeANewPod(t *testing.T) {
	var mu sync.Mutex
	refusals := 3
	b := newBed(t, func(_ context.Context, pod string, _ []string, _ io.Reader, stdout, _ io.Writer) error {
		mu.Lock()
		defer mu.Unlock()
		if refusals > 0 {
			refusals--
			return denial(pod)
		}
		io.WriteString(stdout, "ran")
		return nil
	})
	id, err := b.e.Create(ctx, spec("boxfork-sbx_abc"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.e.Exec(ctx, id, engine.ExecSpec{Argv: []string{"true"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(s.Stdout)
	if err != nil || string(got) != "ran" {
		t.Fatalf("the command gave %q, %v after the policy let it run", got, err)
	}

	// A session too.
	h := &theHelper{}
	_, b2, sid := onKubernetes(t, h)
	refused := 2
	b2.e.cfg.Exec = sessionFunc(func(ctx context.Context, pod string, s SessionIO) error {
		mu.Lock()
		if refused > 0 {
			refused--
			mu.Unlock()
			return denial(pod)
		}
		mu.Unlock()
		return h.Session(ctx, ns, pod, v1alpha1.ContainerName, []string{guest.Path, "session"}, s)
	})
	st, err := b2.e.ExecPipes(ctx, sid, engine.ExecSpec{Argv: []string{"echo", "a session"}})
	if err != nil {
		t.Fatalf("the session after the policy let it: %v", err)
	}
	st.Close()

	// A refusal that does not end is the answer, after the bound.
	b2.e.cfg.ExecPolicyLag = 300 * time.Millisecond
	b2.e.cfg.Exec = sessionFunc(func(_ context.Context, pod string, _ SessionIO) error { return denial(pod) })
	start := time.Now()
	_, err = b2.e.ExecPipes(ctx, sid, engine.ExecSpec{Argv: []string{"true"}})
	if err == nil || !strings.Contains(err.Error(), "ValidatingAdmissionPolicy") {
		t.Fatalf("a session that the policy keeps refusing gave %v", err)
	}
	if took := time.Since(start); took < 300*time.Millisecond || took > 5*time.Second {
		t.Fatalf("the refusal came after %v, want after the bound of 300ms", took)
	}
}

// sessionFunc stands in for the exec of a session alone.
type sessionFunc func(ctx context.Context, pod string, s SessionIO) error

func (f sessionFunc) Stream(context.Context, string, string, string, []string, io.Reader, io.Writer, io.Writer) error {
	return errors.New("this test runs no command")
}

func (f sessionFunc) Session(ctx context.Context, _, pod, _ string, _ []string, s SessionIO) error {
	return f(ctx, pod, s)
}

// What answers a session runs in the sandbox, so the engine reads no more
// of it than the bound before the helper's line: a helper that answers a
// mebibyte with no line end gets a refusal at once, and the engine holds
// no more than the bound of it.
func TestAHelperThatAnswersNoLineIsReadNoFurtherThanTheBound(t *testing.T) {
	_, b, id := onKubernetes(t, &theHelper{})
	var sent atomic.Int64
	b.e.cfg.Exec = sessionFunc(func(ctx context.Context, _ string, s SessionIO) error {
		go func() {
			chunk := bytes.Repeat([]byte("a"), 1024)
			for range 1024 {
				if _, err := s.Stdout.Write(chunk); err != nil {
					return
				}
				sent.Add(int64(len(chunk)))
			}
		}()
		<-ctx.Done()
		return ctx.Err()
	})
	start := time.Now()
	_, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"true"}})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("more than %d bytes and no line", maxHandshake)) {
		t.Fatalf("a helper that answered no line gave %v, want the bound", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the refusal came after %v", took)
	}
	if got := sent.Load(); got > 2*maxHandshake {
		t.Fatalf("the engine read %d bytes of the helper's answer, more than the bound of %d", got, maxHandshake)
	}
}

// A sandbox that ended on its own, as one that its pids limit ended, cuts
// its sessions after a short grace, where the exec does not end by itself:
// a client then sees a cut and not a bridge that hangs.
func TestASandboxThatEndedCutsItsSessions(t *testing.T) {
	_, b, id := onKubernetes(t, &theHelper{})
	b.e.cfg.GoneGrace = 300 * time.Millisecond
	st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sleep", "30"}})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	read := make(chan error, 1)
	go func() {
		_, _, err := st.Next(make([]byte, 64))
		read <- err
	}()
	b.setStatus(id, func(s *v1alpha1.SandboxStatus) {
		s.Phase = v1alpha1.PhaseFailed
		s.Message = "the sandbox's process ended"
	})
	start := time.Now()
	select {
	case err := <-read:
		if err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "ended on its own") || !strings.Contains(err.Error(), "the sandbox's process ended") {
			t.Fatalf("the session ended with %v, want a cut that says that the sandbox ended", err)
		}
		if took := time.Since(start); took < 250*time.Millisecond {
			t.Fatalf("the cut came after %v, before the grace", took)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a sandbox that ended did not cut its session")
	}
}

// A refusal of the policy that lasts says why. A pod that the operator
// left off its full list is at a limit, and the client gets that limit; a
// pod that the operator did not list is one that the operator does not
// run for.
func TestALastingRefusalOfThePolicySaysWhy(t *testing.T) {
	_, b, id := onKubernetes(t, &theHelper{})
	b.e.cfg.ExecPolicyLag = 100 * time.Millisecond
	b.e.cfg.ExecList = "bf-sandbox-pods"
	b.e.cfg.Exec = sessionFunc(func(_ context.Context, pod string, _ SessionIO) error { return denial(pod) })
	set := &v1alpha1.SandboxPodSet{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "bf-sandbox-pods"},
		Spec: v1alpha1.SandboxPodSetSpec{Pods: map[string]string{"another-pod": ""}}}
	if err := b.c.Create(ctx, set); err != nil {
		t.Fatal(err)
	}
	_, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"true"}})
	if err == nil || errors.Is(err, engine.ErrNoRoom) || !strings.Contains(err.Error(), "Check that the operator runs") {
		t.Fatalf("a pod that the operator did not list gave %v", err)
	}

	set.Annotations = map[string]string{v1alpha1.PodsLeftOut: "7"}
	if err := b.c.Update(ctx, set); err != nil {
		t.Fatal(err)
	}
	_, err = b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"true"}})
	if !errors.Is(err, engine.ErrNoRoom) || !strings.Contains(err.Error(), "is full") || !strings.Contains(err.Error(), "7 pods") {
		t.Fatalf("a pod that the full list left out gave %v, want the limit", err)
	}
}

// forged is the exec of a session whose program writes a frame of its own
// to the output of its helper, as a program in the sandbox can: a header
// that says n bytes, and then only some of them.
func forged(n uint32, some int) sessionFunc {
	return func(ctx context.Context, _ string, s SessionIO) error {
		if _, err := guest.SessionHandshake(s.Stdin, s.Stdout); err != nil {
			return err
		}
		// A helper takes its input all the time, the beats of the engine
		// too. Only the frame of the program is what waits here.
		go io.Copy(io.Discard, s.Stdin)
		hdr := []byte{guest.FrameStdout, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
		go func() {
			s.Stdout.Write(hdr)
			s.Stdout.Write(make([]byte, some))
		}()
		<-ctx.Done()
		return ctx.Err()
	}
}

// The engine takes no frame from a helper larger than a helper sends: a
// program that forges the header of a frame of 4 MiB gets a cut at once,
// and not 4 MiB of the memory of the API service. A frame that stays
// unfinished is a cut after the limit of the bytes of a session.
func TestTheEngineTakesNoFrameLargerThanAHelperSends(t *testing.T) {
	_, b, id := onKubernetes(t, &theHelper{})
	b.e.cfg.SessionStall = 500 * time.Millisecond
	for _, c := range []struct {
		name string
		n    uint32
		some int
		says string
	}{
		{"a header of 4 MiB", 4 << 20, 4194000, "more than the"},
		{"a frame that stays unfinished", 1000, 10, "unfinished"},
	} {
		b.e.cfg.Exec = forged(c.n, c.some)
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"true"}})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, _, err = st.Next(make([]byte, 64))
		st.Close()
		if err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), c.says) {
			t.Fatalf("%s gave %v, want a cut that says %q", c.name, err, c.says)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Fatalf("%s was cut after %v", c.name, took)
		}
	}
}

// The engine sends its beat to the helper, which ends a session whose
// engine fell silent for four beats: a session that writes nothing for
// longer than that stays open and ends with its program.
func TestTheEngineKeepsAnIdleSessionWithItsBeats(t *testing.T) {
	h := &theHelper{}
	_, b, id := onKubernetes(t, h)
	b.e.cfg.SessionBeat = 200 * time.Millisecond
	st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sh", "-c", "sleep 3; echo alive"}})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var out strings.Builder
	buf := make([]byte, 64)
	for {
		n, _, err := st.Next(buf)
		out.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("an idle session ended with %v after %q", err, out.String())
		}
	}
	if code, err := st.Wait(ctx); out.String() != "alive\n" || code != 0 || err != nil {
		t.Fatalf("an idle session gave %q, %d, %v", out.String(), code, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.specs) != 1 || h.specs[0].BeatMS != 200 {
		t.Fatalf("the spec told the helper of beats %+v", h.specs)
	}
}
