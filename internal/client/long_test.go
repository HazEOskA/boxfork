package client_test

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"boxfork/internal/apitest"
	"boxfork/internal/client"
)

// behindProxy starts a daemon whose streams carry an empty line each beat,
// behind a proxy that ends a connection when the daemon sends it nothing for
// idle, as nginx does with proxy_read_timeout. With gateway set, the proxy
// first answers 504 to a request that got no byte of its answer, as nginx
// does. It returns a client through the proxy and the count of the commands
// that reached the daemon.
func behindProxy(t *testing.T, beat, idle time.Duration, gateway bool) (*client.Client, *atomic.Int32) {
	t.Helper()
	d, err := apitest.New(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	d.Server.StreamBeat = beat
	execs := new(atomic.Int32)
	api := d.Server.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/exec") {
			execs.Add(1)
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	t.Cleanup(d.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			down, err := ln.Accept()
			if err != nil {
				return
			}
			go proxy(down, ts.Listener.Addr().String(), idle, gateway)
		}
	}()
	c, err := client.New("http://"+ln.Addr().String(), apitest.Key)
	if err != nil {
		t.Fatal(err)
	}
	return c, execs
}

// proxy carries one connection to the daemon, and ends it once the daemon
// sends nothing for idle.
func proxy(down net.Conn, to string, idle time.Duration, gateway bool) {
	defer down.Close()
	up, err := net.Dial("tcp", to)
	if err != nil {
		return
	}
	defer up.Close()
	// answered is false from each byte of a request until the first byte
	// of its answer.
	var answered atomic.Bool
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := down.Read(buf)
			if n > 0 {
				answered.Store(false)
				if _, err := up.Write(buf[:n]); err != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	buf := make([]byte, 32<<10)
	for {
		up.SetReadDeadline(time.Now().Add(idle))
		n, err := up.Read(buf)
		if n > 0 {
			answered.Store(true)
			if _, err := down.Write(buf[:n]); err != nil {
				return
			}
		}
		if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			if gateway && !answered.Load() {
				io.WriteString(down, "HTTP/1.1 504 Gateway Time-out\r\nContent-Type: text/html\r\nContent-Length: 22\r\nConnection: close\r\n\r\n<h1>504 Time-out</h1>\r\n")
			}
			return
		}
	}
}

// A command that prints nothing for longer than a proxy keeps an idle
// connection runs to its end when its output is streamed: the empty line of
// each beat keeps the connection busy.
func TestAStreamedSilentCommandOutlivesAProxyThatEndsIdleConnections(t *testing.T) {
	c, execs := behindProxy(t, 100*time.Millisecond, 500*time.Millisecond, false)
	sb, err := c.Create(ctx, client.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	exit, err := c.ExecStream(ctx, sb.ID, client.ExecOptions{Cmd: "sleep 1.5; echo done"}, func(ev client.Event) {
		if ev.Type == "stdout" {
			out.Write(ev.Data)
		}
	})
	if err != nil || exit.ExitCode == nil || *exit.ExitCode != 0 || out.String() != "done\n" {
		t.Fatalf("a streamed command silent for 1.5 s behind a proxy that ends a connection idle for 0.5 s: %+v, %q, %v", exit, out.String(), err)
	}
	if n := execs.Load(); n != 1 {
		t.Fatalf("the command reached the daemon %d times, want 1", n)
	}
}

// Where the proxy ends the connection all the same, the caller learns that
// something between the client and the daemon ended it, and the command was
// not sent again.
func TestACommandThatAProxyCutsSaysWhatCutIt(t *testing.T) {
	c, execs := behindProxy(t, time.Hour, 500*time.Millisecond, false)
	sb, err := c.Create(ctx, client.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ExecStream(ctx, sb.ID, client.ExecOptions{Cmd: "sleep 1.5"}, nil)
	if !errors.Is(err, client.ErrCutShort) || !strings.Contains(err.Error(), "proxy") || !strings.Contains(err.Error(), "stops a command") {
		t.Fatalf("a streamed command that a proxy cut: %v, want ErrCutShort that names a proxy and says that the command stops", err)
	}
	_, err = c.Exec(ctx, sb.ID, client.ExecOptions{Cmd: "sleep 1.5"})
	if err == nil || !strings.Contains(err.Error(), "was lost before the answer came") || !strings.Contains(err.Error(), "proxy") ||
		!strings.Contains(err.Error(), "not sent again") || strings.Contains(err.Error(), "could not be reached") {
		t.Fatalf("a command that a proxy cut before its answer: %v, want an error that the connection was lost, that names a proxy and says that it was not sent again", err)
	}
	if n := execs.Load(); n != 2 {
		t.Fatalf("the two commands reached the daemon %d times, want 2", n)
	}
}

// The 504 of a proxy that waited too long is not taken for the answer of the
// daemon.
func TestTheGatewayTimeoutOfAProxyIsNotTakenForTheDaemon(t *testing.T) {
	c, _ := behindProxy(t, time.Hour, 500*time.Millisecond, true)
	sb, err := c.Create(ctx, client.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Exec(ctx, sb.ID, client.ExecOptions{Cmd: "sleep 1.5"})
	var e *client.Error
	if !errors.As(err, &e) || e.Status != http.StatusGatewayTimeout || !strings.Contains(e.Message, "did not come from the boxfork daemon") || !strings.Contains(e.Message, "proxy") {
		t.Fatalf("a 504 of a proxy: %v, want an error that says that a proxy and not the daemon gave it", err)
	}
}
