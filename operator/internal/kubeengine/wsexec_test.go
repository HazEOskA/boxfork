package kubeengine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream/wsstream"
	"k8s.io/apimachinery/pkg/util/remotecommand"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"boxfork/internal/engine"
	"boxfork/internal/guest"
)

// fakeAPIServer stands in for the API server of Kubernetes: it takes the exec
// of a pod over the WebSocket of client-go, as the API server does, and runs
// the helper as a process of this machine. The engine reaches it through a
// proxy that counts the connections that are open, so a test sees what the
// engine leaves open.
type fakeAPIServer struct {
	srv   *httptest.Server
	proxy net.Listener
	// tunnels is the number of connections of the engine that are open.
	tunnels atomic.Int64
}

func newFakeAPIServer(t *testing.T) *fakeAPIServer {
	t.Helper()
	a := &fakeAPIServer{}
	a.srv = httptest.NewServer(http.HandlerFunc(a.exec))
	t.Cleanup(a.srv.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a.proxy = ln
	t.Cleanup(func() { ln.Close() })
	go a.serveProxy()
	return a
}

// exec runs the command of the exec with the streams of its WebSocket. When
// the input ends, the client went away: the process gets a moment, and is
// then ended, as the hangup of the daemon ends what a session left.
func (a *fakeAPIServer) exec(w http.ResponseWriter, req *http.Request) {
	argv := req.URL.Query()["command"]
	conn := wsstream.NewConn(map[string]wsstream.ChannelProtocolConfig{
		remotecommand.StreamProtocolV5Name: {Binary: true, Channels: []wsstream.ChannelType{
			wsstream.ReadChannel, wsstream.WriteChannel, wsstream.WriteChannel, wsstream.WriteChannel, wsstream.ReadChannel,
		}},
	})
	conn.SetIdleTimeout(4 * time.Hour)
	_, streams, err := conn.Open(w, req)
	if err != nil {
		return
	}
	defer conn.Close()
	streams[remotecommand.StreamStdOut].Write([]byte{})
	if len(argv) == 0 {
		return
	}
	cmd := helperCmd(argv[1:]...)
	cmd.Stdout, cmd.Stderr = streams[remotecommand.StreamStdOut], streams[remotecommand.StreamStdErr]
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	inputEnded := make(chan struct{})
	go func() {
		io.Copy(in, streams[remotecommand.StreamStdIn])
		in.Close()
		close(inputEnded)
	}()
	select {
	case err = <-ended:
	case <-inputEnded:
		select {
		case err = <-ended:
		case <-time.After(200 * time.Millisecond):
			cmd.Process.Kill()
			err = <-ended
		}
	}
	status := metav1.Status{Status: metav1.StatusSuccess}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		status = metav1.Status{Status: metav1.StatusFailure, Reason: remotecommand.NonZeroExitCodeReason,
			Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{{Type: remotecommand.ExitCodeCauseType, Message: strings.TrimSpace(strings.TrimPrefix(exit.String(), "exit status "))}}}}
	}
	p, _ := json.Marshal(status)
	streams[remotecommand.StreamErr].Write(p)
}

// serveProxy is an HTTP proxy for the WebSocket of the engine, one tunnel
// for each connection, which it counts while it is open.
func (a *fakeAPIServer) serveProxy() {
	for {
		c, err := a.proxy.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			br := bufio.NewReader(c)
			req, err := http.ReadRequest(br)
			if err != nil || req.Method != http.MethodConnect {
				return
			}
			up, err := net.Dial("tcp", req.Host)
			if err != nil {
				return
			}
			defer up.Close()
			a.tunnels.Add(1)
			defer a.tunnels.Add(-1)
			io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			done := make(chan struct{}, 2)
			go func() { io.Copy(up, br); done <- struct{}{} }()
			go func() { io.Copy(c, up); done <- struct{}{} }()
			// The engine closing its end is what is counted.
			<-done
		}()
	}
}

// remoteExec is the engine's exec against this server, through the proxy.
func (a *fakeAPIServer) remoteExec(t *testing.T) RemoteExec {
	t.Helper()
	proxy, _ := url.Parse("http://" + a.proxy.Addr().String())
	cfg := &rest.Config{Host: a.srv.URL, Proxy: http.ProxyURL(proxy)}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return RemoteExec{Config: cfg, REST: cs.CoreV1().RESTClient()}
}

// sessionGoroutines lists the goroutines of client-go's WebSocket and of
// the engine's sessions.
func sessionGoroutines() []string {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	var found []string
	for _, g := range strings.Split(string(buf), "\n\n") {
		for _, mark := range []string{"client-go/tools/remotecommand", "gorilla/websocket", "kubeengine.(*sessionStream)", "kubeengine.(*Engine).watchMove", "kubeengine.(*Engine).session"} {
			if strings.Contains(g, mark) {
				found = append(found, g)
				break
			}
		}
	}
	return found
}

// nothingLeft says that no goroutine and no connection of a session is
// left, within the time that client-go's heartbeat takes to see a closed
// connection.
func (a *fakeAPIServer) nothingLeft(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		left := sessionGoroutines()
		open := a.tunnels.Load()
		if len(left) == 0 && open == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the end of the session %d connections to the API server are open and %d goroutines are left:\n%s", open, len(left), strings.Join(left, "\n\n"))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Each end of a session leaves nothing in the API service: no goroutine of
// the session or of client-go's WebSocket, and no connection to the API
// server. client-go leaves the goroutine of its heartbeat and the
// connection for good where one of its writes waited past its deadline, so
// the engine cuts a session whose bytes wait first.
func TestEachEndOfASessionLeavesNothingInTheAPIService(t *testing.T) {
	a := newFakeAPIServer(t)
	_, b, id := onKubernetes(t, &theHelper{})
	b.e.cfg.Exec = a.remoteExec(t)
	b.e.cfg.SessionStall = 500 * time.Millisecond
	b.e.cfg.CloseGrace = 200 * time.Millisecond
	b.e.cfg.GoneGrace = 200 * time.Millisecond
	if left := sessionGoroutines(); len(left) > 0 {
		t.Fatalf("goroutines of a session before the first one:\n%s", strings.Join(left, "\n\n"))
	}
	readAll := func(st *engine.ExecStream) (string, error) {
		var out strings.Builder
		buf := make([]byte, 32<<10)
		for {
			n, _, err := st.Next(buf)
			out.Write(buf[:n])
			if err != nil {
				return out.String(), err
			}
		}
	}

	t.Run("a clean end", func(t *testing.T) {
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sh", "-c", "echo hello; exit 3"}})
		if err != nil {
			t.Fatal(err)
		}
		out, err := readAll(st)
		if out != "hello\n" || !errors.Is(err, io.EOF) {
			t.Fatalf("the session gave %q and %v", out, err)
		}
		if code, err := st.Wait(ctx); code != 3 || err != nil {
			t.Fatalf("wait: %d %v", code, err)
		}
		st.Close()
		a.nothingLeft(t)
	})

	t.Run("a client that takes nothing", func(t *testing.T) {
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"head", "-c", "67108864", "/dev/zero"}})
		if err != nil {
			t.Fatal(err)
		}
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		start := time.Now()
		_, err = st.Wait(wctx)
		if err == nil || !strings.Contains(err.Error(), "left its output waiting") {
			t.Fatalf("a session whose client took nothing ended with %v, want a cut at the limit", err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Fatalf("the cut came after %v, want at the limit of 500ms", took)
		}
		if _, err := readAll(st); errors.Is(err, io.EOF) {
			t.Fatal("the reader of a session that was cut got the end of the stream")
		}
		st.Close()
		a.nothingLeft(t)
	})

	// A client that takes a byte at a time keeps client-go waiting for a
	// piece as long as one that takes nothing: the heartbeat of client-go
	// waits all that time.
	t.Run("a client that takes a byte at a time", func(t *testing.T) {
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"head", "-c", "67108864", "/dev/zero"}})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		var err2 error
		for time.Since(start) < 5*time.Second {
			if _, _, err2 = st.Next(make([]byte, 1)); err2 != nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err2 == nil || !strings.Contains(err2.Error(), "left its output waiting") {
			t.Fatalf("a client that takes a byte each 20 ms ended with %v, want a cut at the limit", err2)
		}
		st.Close()
		a.nothingLeft(t)
	})

	t.Run("a program that takes no input", func(t *testing.T) {
		// It reads in the end, so the server that it holds up sees the
		// connection that the engine closed: a proxy sees no close while
		// the server it writes to reads nothing.
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sh", "-c", "sleep 2; exec cat >/dev/null"}})
		if err != nil {
			t.Fatal(err)
		}
		wrote := make(chan error, 1)
		go func() {
			_, err := st.Stdin.Write(make([]byte, 64<<20))
			wrote <- err
		}()
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := st.Wait(wctx); err == nil || !strings.Contains(err.Error(), "took none of its input") {
			t.Fatalf("a session whose program took no input ended with %v, want a cut at the limit", err)
		}
		st.Close()
		if err := <-wrote; err == nil {
			t.Fatal("the input of a session that was cut went in")
		}
		a.nothingLeft(t)
	})

	t.Run("a client that goes away", func(t *testing.T) {
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sh", "-c", "head -c 8388608 /dev/zero; sleep 30"}})
		if err != nil {
			t.Fatal(err)
		}
		st.Next(make([]byte, 1024))
		st.Close()
		a.nothingLeft(t)
	})

	// client-go writes the end of the input of an exec with the deadline of
	// its last write of input, 60 seconds after it: an end of the input
	// after that times out, and the heartbeat of client-go goes on for good.
	// A session, and the connection for commands of a sandbox, which closes
	// after a minute without a command, are such execs.
	t.Run("a session and a command that end after a minute without input", func(t *testing.T) {
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sleep", "120"}})
		if err != nil {
			t.Fatal(err)
		}
		cmd, err := b.e.Exec(ctx, id, engine.ExecSpec{Argv: []string{guest.Path, "serve"}})
		if err != nil {
			t.Fatal(err)
		}
		hello := make([]byte, 64)
		if _, err := cmd.Stdout.Read(hello); err != nil {
			t.Fatal(err)
		}
		// One frame of input, which serve takes and drops.
		if err := guest.WriteMux(cmd.Stdin, guest.FrameSignal, 9, []byte("TERM")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(62 * time.Second)
		st.Close()
		cmd.Close()
		a.nothingLeft(t)
	})

	t.Run("a sandbox that is removed", func(t *testing.T) {
		st, err := b.e.ExecPipes(ctx, id, engine.ExecSpec{Argv: []string{"sleep", "30"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := b.c.Delete(ctx, b.sandbox(id)); err != nil {
			t.Fatal(err)
		}
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := st.Wait(wctx); err == nil || !strings.Contains(err.Error(), "removed") {
			t.Fatalf("a session whose sandbox was removed ended with %v, want a cut that says so", err)
		}
		st.Close()
		a.nothingLeft(t)
	})
}

// A proxy in front of the API server that does not pass the WebSocket of
// the exec gives no session, and the API answers 501 unsupported for it: the
// real exec of client-go against what such proxies answer. A proxy that
// drops the upgrade passes a plain GET, and the API server answers that GET
// with its own refusal, "Upgrade request required", as kube-apiserver 1.37
// did on kind. A refusal of the API server itself, such as the exec policy,
// is not that.
func TestAProxyThatRefusesTheWebSocketGivesNoSession(t *testing.T) {
	// status is the body of a refusal of the API server itself.
	status := func(code int, reason, msg string) string {
		p, _ := json.Marshal(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: metav1.StatusFailure, Message: msg, Reason: metav1.StatusReason(reason), Code: int32(code)})
		return string(p)
	}
	for _, c := range []struct {
		name        string
		code        int
		contentType string
		body        string
		refused     bool
	}{
		{"a proxy that drops the upgrade", http.StatusBadRequest, "application/json", status(400, "BadRequest", "Upgrade request required"), true},
		{"a proxy that forbids a WebSocket with a page of its own", http.StatusForbidden, "text/html", "<html><body>WebSockets are not allowed</body></html>", true},
		{"a proxy that answers the exec with a page", http.StatusOK, "text/html", "<html><body>hello</body></html>", true},
		{"a gateway that has no route for it", http.StatusBadGateway, "text/plain", "bad gateway", true},
		{"the exec policy of the API server", http.StatusForbidden, "application/json", status(403, "Forbidden", "pods \"demo\" is forbidden: ValidatingAdmissionPolicy denied request"), false},
		{"a pod that is gone", http.StatusNotFound, "application/json", status(404, "NotFound", "pods \"demo\" not found"), false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", c.contentType)
			w.WriteHeader(c.code)
			io.WriteString(w, c.body)
		}))
		cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		r := RemoteExec{Config: &rest.Config{Host: srv.URL}, REST: cs.CoreV1().RESTClient()}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = r.Session(ctx, "boxfork", "demo", "sandbox", []string{"/.boxfork/guest", "session"}, SessionIO{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard})
		cancel()
		srv.Close()
		if got := errors.Is(err, engine.ErrUnsupported); got != c.refused {
			t.Errorf("%s: the exec gave %v; a refusal of the WebSocket: %v, want %v", c.name, err, got, c.refused)
		}
	}
}

// A command falls back to SPDY where the WebSocket of the exec is refused,
// as kubectl does: a cluster before 1.30, or a proxy that does not pass a
// WebSocket. The real exec of client-go asks with a GET for the WebSocket,
// and then with a POST that upgrades to SPDY.
func TestACommandFallsBackToSPDYWhereTheWebSocketIsRefused(t *testing.T) {
	var spdy atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasPrefix(req.Header.Get("Upgrade"), "SPDY/") {
			spdy.Store(true)
		}
		// A proxy that passes neither: its own page.
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<html><body>not allowed</body></html>")
	}))
	defer srv.Close()
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	r := RemoteExec{Config: &rest.Config{Host: srv.URL}, REST: cs.CoreV1().RESTClient()}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = r.Stream(ctx, "boxfork", "demo", "sandbox", []string{"true"}, strings.NewReader(""), io.Discard, io.Discard)
	if err == nil {
		t.Fatal("a command through a proxy that refuses both ran")
	}
	if !spdy.Load() {
		t.Fatalf("the command gave %v without a try over SPDY", err)
	}
}
