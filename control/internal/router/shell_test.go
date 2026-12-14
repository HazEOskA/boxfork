package router_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"boxfork/control/internal/router"
	"boxfork/internal/apitest"
	"boxfork/internal/client"
	"boxfork/internal/join"
)

// shown reads what the terminal shows until it holds want, and fails the
// test if the session ends first or nothing comes in time.
func shown(t *testing.T, sh *client.Shell, want string) string {
	t.Helper()
	type piece struct {
		p   []byte
		err error
	}
	got := ""
	for !strings.Contains(got, want) {
		ch := make(chan piece, 1)
		go func() {
			p, _, err := sh.Next()
			ch <- piece{p, err}
		}()
		select {
		case pc := <-ch:
			if pc.err != nil {
				t.Fatalf("the session ended while waiting for %q (%q): %v", want, got, pc.err)
			}
			got += string(pc.p)
		case <-time.After(wait):
			t.Fatalf("no %q in %v: %q", want, wait, got)
		}
	}
	return got
}

// ending reads what is left of a session and gives how it ended.
func ending(t *testing.T, sh *client.Shell) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() {
		for {
			if _, _, err := sh.Next(); err != nil {
				ch <- err
				return
			}
		}
	}()
	select {
	case err := <-ch:
		return err
	case <-time.After(wait):
		t.Fatalf("the session did not end in %v", wait)
		return nil
	}
}

// A terminal session through the control service is a session of the
// daemon: what is typed reaches the program, a resize reaches it, and the
// exit code of the program is the last thing the client gets.
func TestATerminalSessionGoesThroughTheControlService(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})

	sh, err := ctl.api.Shell(bg, id, client.ShellOptions{Cols: 100, Rows: 40})
	if err != nil {
		t.Fatalf("a terminal session through the control service: %v", err)
	}
	defer sh.Close()
	if s, _ := ctl.sessions(t, "a"); s != 1 {
		t.Fatalf("the cluster shows %d sessions while one is open", s)
	}
	sh.Write([]byte("size\n"))
	shown(t, sh, "100x40")
	if err := sh.Resize(120, 50); err != nil {
		t.Fatal(err)
	}
	shown(t, sh, "resized 120x50")
	sh.Write([]byte("exit 3\n"))
	if err := ending(t, sh); !errors.Is(err, io.EOF) {
		t.Fatalf("the end of the session: %v", err)
	}
	if code, ok := sh.ExitCode(); !ok || code != 3 {
		t.Fatalf("the exit code: %d %v", code, ok)
	}
	sh.Close()
	ctl.settled(t, "a")
	noSession(t, a)
}

// A session that the sandbox ended says so through the control service,
// in the daemon's own words, and never with an exit code.
func TestATerminalSessionThatTheSandboxEndedSaysWhy(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})
	sh, err := ctl.api.Shell(bg, id, client.ShellOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Close()
	sh.Write([]byte("size\n"))
	shown(t, sh, "80x24")
	ctl.do(t, "DELETE", "/v1/sandboxes/"+id, nil)
	err = ending(t, sh)
	if !errors.Is(err, client.ErrShellCutShort) || !strings.Contains(err.Error(), "killed or reached its timeout") {
		t.Fatalf("a session of a killed sandbox ended with %v", err)
	}
	if _, ok := sh.ExitCode(); ok {
		t.Fatal("a cut session has an exit code")
	}
	sh.Close()
	ctl.settled(t, "a")
	noSession(t, a)
}

// cutter stands between daemons and the control service, on the way of
// their tunnels, and can cut them all with a reset: the join connections
// alone break, and both processes stay.
type cutter struct {
	ln    net.Listener
	to    string
	mu    sync.Mutex
	conns []net.Conn
}

func newCutter(t *testing.T, to string) *cutter {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &cutter{ln: ln, to: to}
	t.Cleanup(func() { ln.Close(); c.cut() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			if err != nil {
				in.Close()
				continue
			}
			c.mu.Lock()
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			// An end passes on as an end; a cut of this side passes
			// nothing on, and cut resets the other side.
			go func() {
				if _, err := io.Copy(out, in); err == nil {
					out.(*net.TCPConn).CloseWrite()
				}
			}()
			go func() {
				if _, err := io.Copy(in, out); err == nil {
					in.(*net.TCPConn).CloseWrite()
				}
			}()
		}
	}()
	return c
}

// cut resets each connection that passed so far.
func (c *cutter) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.conns {
		conn.(*net.TCPConn).SetLinger(0)
	}
	for _, conn := range c.conns {
		conn.Close()
	}
	c.conns = nil
}

// A tunnel that the system ended because the cluster gave no answer in its
// time gives the client of a terminal session a reason that says a timeout,
// names the cluster and no address, and does not say that the sandbox went:
// the cluster, and the sandbox in it, may still run.
func TestATunnelThatTimedOutIsSaidAsATimeout(t *testing.T) {
	timedOut := &net.OpError{Op: "read", Net: "tcp", Source: &net.TCPAddr{IP: net.IPv4(10, 0, 3, 17), Port: 7080},
		Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}
	got := router.TunnelCut("a", timedOut)
	if !strings.Contains(got, "timed out") || !strings.Contains(got, "cluster a") {
		t.Fatalf("the reason of a tunnel that timed out: %q", got)
	}
	if strings.Contains(got, "10.0.3.17") || strings.Contains(got, "killed") {
		t.Fatalf("the reason of a tunnel that timed out names an address or blames the sandbox: %q", got)
	}
	if other := router.TunnelCut("a", errors.New("read: connection reset by peer")); strings.Contains(other, "timed out") {
		t.Fatalf("the reason of a tunnel that was reset says a timeout: %q", other)
	}
}

// The join connection alone breaks: both the daemon and the control
// service run on. The client of a bridge reads a reset, the client of a
// terminal session is told why, and the daemon ends what each session ran
// in the sandbox.
func TestAJoinConnectionThatBreaksCutsItsSessions(t *testing.T) {
	ctl := startControl(t, t.TempDir(), "", options{})
	cut := newCutter(t, ctl.addr)
	d, err := apitest.New(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() {
		done <- join.Serve(ctx, join.Config{Control: &url.URL{Scheme: "http", Host: cut.ln.Addr().String()}, Token: "tok-a", Cluster: "a",
			Log: slog.New(slog.DiscardHandler)}, d.Server.TrustedHandler())
	}()
	t.Cleanup(func() { cancel(); <-done })
	ctl.waitJoined(t, "a")
	a := &backend{Daemon: d}
	id := ctl.create(t, map[string]any{})
	part := servePort(t, func(c net.Conn) {
		c.Write([]byte("part of an answer"))
		io.Copy(io.Discard, c)
		c.Close()
	})

	b := ctl.rawBridge(t, id, part)
	if _, err := io.ReadFull(b.br, make([]byte, len("part of an answer"))); err != nil {
		t.Fatal(err)
	}
	sh, err := ctl.api.Shell(bg, id, client.ShellOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Close()
	sh.Write([]byte("size\n"))
	shown(t, sh, "80x24")

	cut.cut()
	if _, err := b.end(t); !isReset(err) {
		t.Fatalf("the client of the bridge read %v, want a reset", err)
	}
	err = ending(t, sh)
	if !errors.Is(err, client.ErrShellCutShort) || !strings.Contains(err.Error(), "between the control service and the cluster a") {
		t.Fatalf("the session ended with %v", err)
	}
	// The reason names the cluster and no address of a machine on the way.
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "tcp ") {
		t.Fatalf("the reason of the cut names an address: %v", err)
	}
	sh.Close()
	noSession(t, a)
	deadline := time.Now().Add(wait)
	for {
		if s, _ := ctl.sessions(t, "a"); s == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the control service still carries a session")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A control service that is killed says nothing, and the system closes its
// connections. The client of a bridge still reads a reset and not the end
// of the program's stream, the client of a session a session without an
// exit code, and the daemon a client that is gone: it ends the helper of a
// bridge whose program waits for more input, which it keeps for a client
// that only ended its input.
func TestAControlServiceThatIsKilledIsACutOnEachSide(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})
	over := make(chan struct{})
	t.Cleanup(func() { close(over) })
	waits := servePort(t, func(c net.Conn) {
		defer c.Close()
		c.Write([]byte("part"))
		// It answers nothing more, and keeps its side open.
		io.Copy(io.Discard, c)
		<-over
	})
	b := ctl.rawBridge(t, id, waits)
	if _, err := io.ReadFull(b.br, make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	sh, err := ctl.api.Shell(bg, id, client.ShellOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Close()
	sh.Write([]byte("size\n"))
	shown(t, sh, "80x24")

	ctl.rt.DieAsAProcess()
	if _, err := b.end(t); !isReset(err) {
		t.Fatalf("the client of the bridge read %v, want a reset", err)
	}
	if err := ending(t, sh); !errors.Is(err, client.ErrShellCutShort) {
		t.Fatalf("the session ended with %v", err)
	}
	noSession(t, a)
}

// A control service that stops ends its sessions as a daemon that stops
// ends its own: the client of a terminal session is told why, the client
// of a bridge reads a reset, the daemon ends what they ran, and no new
// session opens.
func TestAControlServiceThatStopsEndsItsSessions(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})
	port := echoPort(t)
	b := ctl.rawBridge(t, id, port)
	b.conn.Write([]byte("ping"))
	if _, err := io.ReadFull(b.br, make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	sh, err := ctl.api.Shell(bg, id, client.ShellOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Close()
	sh.Write([]byte("size\n"))
	shown(t, sh, "80x24")

	start := time.Now()
	ctx, cancel := context.WithTimeout(bg, 10*time.Second)
	defer cancel()
	ctl.rt.Close(ctx)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("Close took %v", took)
	}
	err = ending(t, sh)
	if !errors.Is(err, client.ErrShellCutShort) || !strings.Contains(err.Error(), "the control service stopped") {
		t.Fatalf("the session ended with %v", err)
	}
	if _, err := b.end(t); !isReset(err) {
		t.Fatalf("the client of the bridge read %v, want a reset", err)
	}
	noSession(t, a)
	var apiErr *client.Error
	if _, err := ctl.api.Bridge(bg, id, port); !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable || apiErr.Code != "control_stopping" {
		t.Fatalf("a bridge while the control service stops: %v", err)
	}
}
