package router_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"boxfork/control/internal/router"
	"boxfork/control/internal/store"
	"boxfork/internal/api"
	"boxfork/internal/apitest"
	"boxfork/internal/client"
	"boxfork/internal/join"
	"boxfork/internal/sandbox"
)

// wait bounds each read of a test, so that bytes that never come fail the
// test by name and do not time the package out.
const wait = 20 * time.Second

// servePort puts a program on a port of this machine. The helper of a
// sandbox of the test engine reaches it, because that engine runs the
// helper in this process. serve gets one connection and owns it.
func servePort(t *testing.T, serve func(net.Conn)) int {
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
			go serve(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// echoPort answers each connection with what it was sent, and closes it
// when the input of the connection ends.
func echoPort(t *testing.T) int {
	t.Helper()
	return servePort(t, func(c net.Conn) { io.Copy(c, c); c.Close() })
}

// floodPort sends without end on each connection, and reads what it is
// sent; ended is closed when the connection of the helper to it ends.
func floodPort(t *testing.T) (port int, ended <-chan struct{}) {
	t.Helper()
	done := make(chan struct{})
	var once sync.Once
	port = servePort(t, func(c net.Conn) {
		defer once.Do(func() { close(done) })
		defer c.Close()
		go io.Copy(io.Discard, c)
		chunk := make([]byte, 16<<10)
		for {
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	})
	return port, done
}

// rawBridge asks for a bridge with a plain socket, so a test says outright
// whether it closes the write side of it, closes it, or breaks it.
type rawBridge struct {
	conn *net.TCPConn
	br   *bufio.Reader
}

func (c *control) rawBridge(t *testing.T, id string, port int) *rawBridge {
	t.Helper()
	conn, err := net.Dial("tcp", c.addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "POST /v1/sandboxes/%s/ports/%d HTTP/1.1\r\nHost: control\r\nAuthorization: Bearer %s\r\n"+
		"Connection: Upgrade\r\nUpgrade: %s\r\nContent-Length: 0\r\n\r\n", id, port, controlKey, api.PortUpgrade)
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, &http.Request{Method: "POST"})
	if err != nil {
		t.Fatalf("a bridge to port %d of %s: %v", port, id, err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols || res.Header.Get("Upgrade") != api.PortUpgrade {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("a bridge to port %d of %s: %d %q: %s", port, id, res.StatusCode, res.Header.Get("Upgrade"), raw)
	}
	return &rawBridge{conn.(*net.TCPConn), br}
}

// end reads what the port sends until the connection ends, and gives that
// end: nil for an ordinary end of the stream, the failure otherwise.
func (b *rawBridge) end(t *testing.T) (int64, error) {
	t.Helper()
	type done struct {
		n   int64
		err error
	}
	ch := make(chan done, 1)
	go func() {
		n, err := io.Copy(io.Discard, b.br)
		ch <- done{n, err}
	}()
	select {
	case d := <-ch:
		return d.n, d.err
	case <-time.After(wait):
		t.Fatalf("the connection did not end in %v", wait)
		return 0, nil
	}
}

// readAll reads a bridge to its end, within the wait: a bridge that does
// not end fails the test, and does not time the package out.
func readAll(t *testing.T, b *client.Bridge) ([]byte, error) {
	t.Helper()
	type done struct {
		got []byte
		err error
	}
	ch := make(chan done, 1)
	go func() {
		got, err := io.ReadAll(b)
		ch <- done{got, err}
	}()
	select {
	case d := <-ch:
		return d.got, d.err
	case <-time.After(wait):
		b.Close()
		t.Fatalf("the bridge did not end in %v", wait)
		return nil, nil
	}
}

// isReset reports whether err is the reset of a connection.
func isReset(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "reset by peer") || strings.Contains(err.Error(), "connection was reset"))
}

// sessions reads the count of the sessions of a cluster and of its tunnels
// from GET /v1/clusters.
func (c *control) sessions(t *testing.T, cluster string) (sessions, tunnels int) {
	t.Helper()
	_, body := c.do(t, "GET", "/v1/clusters", nil)
	list, _ := body["clusters"].([]any)
	for _, raw := range list {
		cl := raw.(map[string]any)
		if cl["name"] == cluster {
			return int(cl["sessions"].(float64)), int(cl["tunnels"].(float64))
		}
	}
	t.Fatalf("no cluster %s in %v", cluster, body)
	return 0, 0
}

// settled waits until the cluster has no session and its idle tunnels
// only: nothing of a session is left in the control service.
func (c *control) settled(t *testing.T, cluster string) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		s, n := c.sessions(t, cluster)
		st := c.hub.State(cluster)
		if s == 0 && n == join.DefaultIdle && st.Idle == join.DefaultIdle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("cluster %s still has %d sessions and %d tunnels (%d idle)", cluster, s, n, st.Idle)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// noSession waits until the engine of the daemon has no helper of a port
// bridge and no program of a terminal session open.
func noSession(t *testing.T, b *backend) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for b.Engine.BridgesOpen() != 0 || b.Engine.TTYsOpen() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the daemon still has %d bridges and %d terminals open", b.Engine.BridgesOpen(), b.Engine.TTYsOpen())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A port bridge through the control service carries the bytes of the port
// in both directions, and its ends are those of a bridge on a daemon: the
// end of the client's input is the end of the program's input, the program
// can still answer, and the end of its stream is an ordinary end.
func TestAPortBridgeGoesThroughTheControlService(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})
	port := echoPort(t)

	b, err := ctl.api.Bridge(bg, id, port)
	if err != nil {
		t.Fatalf("a bridge through the control service: %v", err)
	}
	if s, _ := ctl.sessions(t, "a"); s != 1 {
		t.Fatalf("the cluster shows %d sessions while one is open", s)
	}
	if _, err := io.WriteString(b, "hello through the control service"); err != nil {
		t.Fatal(err)
	}
	if err := b.EndInput(); err != nil {
		t.Fatal(err)
	}
	got, err := readAll(t, b)
	if err != nil {
		t.Fatalf("the answer after the end of the input: %v", err)
	}
	if string(got) != "hello through the control service" {
		t.Fatalf("got %q", got)
	}
	b.Close()
	ctl.settled(t, "a")
	noSession(t, a)

	// One mebibyte each way, in pieces that cross the buffers of each leg.
	b, err = ctl.api.Bridge(bg, id, port)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("0123456789abcdef", 1<<16)
	go func() {
		io.WriteString(b, want)
		b.EndInput()
	}()
	got, err = readAll(t, b)
	if err != nil || string(got) != want {
		t.Fatalf("one mebibyte: %d bytes, %v", len(got), err)
	}
	b.Close()
	ctl.settled(t, "a")

	// A program that closes its side first: the client reads the end at
	// once, with its own input still open, and not after the linger in
	// which the daemon reads away what the client still sends.
	bye := servePort(t, func(c net.Conn) { io.WriteString(c, "bye"); c.Close() })
	b, err = ctl.api.Bridge(bg, id, bye)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got, err = readAll(t, b)
	if err != nil || string(got) != "bye" {
		t.Fatalf("a program that closes its side first: %q %v", got, err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the end of a program that closed its side took %v to reach the client", took)
	}
	b.Close()
	ctl.settled(t, "a")
}

// Each kind of end of a session leaves no goroutine and no connection
// behind: in the control service, and in the daemon of this process.
func TestNothingOfASessionIsLeftAfterItsEnd(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})
	echo := echoPort(t)
	flood, _ := floodPort(t)
	part := servePort(t, func(c net.Conn) {
		defer c.Close()
		c.Write([]byte("part"))
		io.Copy(io.Discard, c)
	})
	// One of each first, so that what the first session starts once, such
	// as a pool of the HTTP client, is in the count before.
	b, err := ctl.api.Bridge(bg, id, echo)
	if err != nil {
		t.Fatal(err)
	}
	b.EndInput()
	readAll(t, b)
	b.Close()
	ctl.settled(t, "a")
	noSession(t, a)
	time.Sleep(100 * time.Millisecond)
	before := runtime.NumGoroutine()

	for range 3 {
		// An ordinary end.
		b, err := ctl.api.Bridge(bg, id, echo)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(b, "x")
		b.EndInput()
		readAll(t, b)
		b.Close()
		// A client that goes away.
		rb := ctl.rawBridge(t, id, flood)
		io.ReadFull(rb.br, make([]byte, 1<<16))
		rb.conn.SetLinger(0)
		rb.conn.Close()
		// A refusal before the upgrade.
		ctl.api.Bridge(bg, id, 1)
		// A terminal session that ends with its program.
		sh, err := ctl.api.Shell(bg, id, client.ShellOptions{})
		if err != nil {
			t.Fatal(err)
		}
		sh.Write([]byte("exit 0\n"))
		ending(t, sh)
		sh.Close()
	}
	// A cut by the sandbox, of a bridge and of a session.
	victim := ctl.create(t, map[string]any{})
	gb, err := ctl.api.Bridge(bg, victim, part)
	if err != nil {
		t.Fatal(err)
	}
	io.ReadFull(gb, make([]byte, 4))
	sh, err := ctl.api.Shell(bg, victim, client.ShellOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctl.do(t, "DELETE", "/v1/sandboxes/"+victim, nil)
	io.Copy(io.Discard, gb)
	gb.Close()
	ending(t, sh)
	sh.Close()

	ctl.settled(t, "a")
	noSession(t, a)
	deadline := time.Now().Add(wait)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("%d goroutines before the sessions, %d after them:\n%s", before, runtime.NumGoroutine(), buf[:n])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A bridge that the sandbox ended is a reset through the control service,
// also while bytes are on their way in each direction: never an ordinary
// end of a short stream.
func TestABridgeThatTheSandboxEndedIsAResetThroughTheControlService(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})
	port, _ := floodPort(t)

	b := ctl.rawBridge(t, id, port)
	// Bytes go up as well, all the time.
	wrote := make(chan error, 1)
	go func() {
		chunk := make([]byte, 4<<10)
		for {
			if _, err := b.conn.Write(chunk); err != nil {
				wrote <- err
				return
			}
		}
	}()
	if _, err := io.ReadFull(b.br, make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if status, body := ctl.do(t, "DELETE", "/v1/sandboxes/"+id, nil); status != http.StatusNoContent {
		t.Fatalf("kill: %d %v", status, body)
	}
	// The system gives the reset to the first call after it. Where the
	// client's own write takes it, the read after it gets the end of the
	// stream, and the write's error is the reset: ECONNRESET, which a write
	// gets only from a reset of an open connection. After an ordinary end
	// the write goes on for the linger of the control service, and then
	// gets EPIPE. The clients of boxfork read this case by the state of the
	// connection (TestACutThatTheClientsWriteTakesIsACutThroughTheControlService).
	_, err := b.end(t)
	if err == nil {
		select {
		case err = <-wrote:
		case <-time.After(2 * time.Second):
		}
	}
	if !isReset(err) {
		t.Fatalf("the kill reached the client as %v, want a reset", err)
	}
	ctl.settled(t, "a")
	noSession(t, a)

	// The client of the SDK reads it as a cut, by name. This port sends a
	// part of an answer and then waits: on macOS a reset that comes while
	// the reader of a loopback connection takes bytes can be lost, and the
	// keep-alive of TCP finds the end 15 seconds later. Linux has no such
	// loss; the proofs on Linux kill under bytes in each direction.
	part := servePort(t, func(c net.Conn) {
		c.Write(make([]byte, 64<<10))
		io.Copy(io.Discard, c)
		c.Close()
	})
	id = ctl.create(t, map[string]any{})
	gb, err := ctl.api.Bridge(bg, id, part)
	if err != nil {
		t.Fatal(err)
	}
	defer gb.Close()
	if _, err := io.ReadFull(gb, make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	ctl.do(t, "DELETE", "/v1/sandboxes/"+id, nil)
	_, err = io.Copy(io.Discard, gb)
	if !errors.Is(err, client.ErrBridgeCut) {
		t.Fatalf("the Go client read %v, want ErrBridgeCut", err)
	}
}

// A reset of the tunnel that a write of the control service takes first is
// a cut all the same. The system gives the reset to the first call after
// it, and the reads after that get an ordinary end: here the client sends
// all the time, and reads only after the daemon reset the tunnel.
func TestAResetThatAWriteTakesFirstIsStillACut(t *testing.T) {
	ctl := startControl(t, t.TempDir(), "", options{})
	reset := make(chan struct{})
	serveAs(t, ctl, "c", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + api.PortUpgrade + "\r\nConnection: Upgrade\r\n\r\n")
		buf.Flush()
		// More than the buffers on the way hold, so that the control
		// service waits in a write to its client and reads nothing.
		go conn.Write(make([]byte, 64<<20))
		io.ReadFull(buf, make([]byte, 1<<20))
		api.Under(conn).(*net.TCPConn).SetLinger(0)
		api.Under(conn).Close()
		close(reset)
	}))
	ctl.store.Put(store.Sandbox, "sbx_resets", "c", time.Now())
	b := ctl.rawBridge(t, "sbx_resets", 8000)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		chunk := make([]byte, 16<<10)
		for {
			select {
			case <-reset:
				// The client stops before it reads: its own write must not
				// take the reset that it is to read.
				return
			default:
			}
			if _, err := b.conn.Write(chunk); err != nil {
				return
			}
		}
	}()
	select {
	case <-reset:
	case <-time.After(wait):
		t.Fatal("the daemon did not get the input of the client")
	}
	<-stopped
	time.Sleep(200 * time.Millisecond)
	if n, err := b.end(t); err == nil || !isReset(err) {
		t.Fatalf("after %d bytes the client read %v, want a reset", n, err)
	}
}

// The client's own write can take the reset that the control service passes
// on for a kill, and the read after it then gets an end of the stream. The
// Go client must read a cut all the same, over HTTP and over HTTPS: on
// Linux, without the state of the connection, it read a whole answer.
func TestACutThatTheClientsWriteTakesIsACutThroughTheControlService(t *testing.T) {
	ctl, _, _ := two(t, options{})
	secure := httptest.NewUnstartedServer(ctl.rt.Handler())
	secure.StartTLS()
	t.Cleanup(secure.Close)
	held := make(chan struct{})
	t.Cleanup(func() { close(held) })
	port := servePort(t, func(c net.Conn) {
		c.Write([]byte("hi"))
		go io.Copy(io.Discard, c)
		<-held
		c.Close()
	})
	for _, c := range []*client.Client{ctl.api, {URL: secure.URL, Key: controlKey, HTTP: secure.Client()}} {
		for round := 1; round <= 3; round++ {
			id := ctl.create(t, map[string]any{})
			b, err := c.Bridge(bg, id, port)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(b, make([]byte, 2)); err != nil {
				t.Fatal(err)
			}
			wrote := make(chan error, 1)
			go func() {
				chunk := make([]byte, 64<<10)
				for {
					if _, err := b.Write(chunk); err != nil {
						wrote <- err
						return
					}
				}
			}()
			time.Sleep(200 * time.Millisecond)
			if status, body := ctl.do(t, "DELETE", "/v1/sandboxes/"+id, nil); status != http.StatusNoContent {
				t.Fatalf("kill: %d %v", status, body)
			}
			select {
			case <-wrote:
			case <-time.After(wait):
				t.Fatal("the writes did not end with the kill")
			}
			_, err = io.Copy(io.Discard, b)
			b.Close()
			if !errors.Is(err, client.ErrBridgeCut) {
				t.Fatalf("%s, round %d: after a kill under writes the Go client read %v, want ErrBridgeCut", c.URL, round, err)
			}
		}
	}
}

// A client that reads nothing for a long time is slow, and not gone: no
// timer of the daemon or of the control service cuts it. Here it takes
// nothing for 90 seconds while megabytes wait, directly on a daemon and
// through the control service, and then reads all: every byte, and an
// ordinary end. With TCP_USER_TIMEOUT of 60 seconds on the connections of
// a session, Linux ended each of them at 60 seconds: a window of the reader
// that stays shut counts as bytes with no answer.
func TestAReaderThatTakesNothingFor90SecondsGetsEveryByte(t *testing.T) {
	t.Parallel()
	ctl, a, _ := two(t, options{})
	direct := httptest.NewServer(a.Server.Handler())
	t.Cleanup(direct.Close)
	const size = 8 << 20
	port := servePort(t, func(c net.Conn) {
		c.Write(make([]byte, size))
		c.Close()
	})
	id := ctl.create(t, map[string]any{"placement": map[string]string{"cloud": "aws"}})
	for name, c := range map[string]*client.Client{
		"directly":                    {URL: direct.URL, Key: apitest.Key, HTTP: &http.Client{}},
		"through the control service": ctl.api,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, err := c.Bridge(bg, id, port)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			time.Sleep(90 * time.Second)
			got, err := readAll(t, b)
			if err != nil || len(got) != size {
				t.Fatalf("after 90 seconds of no read the client got %d of %d bytes and %v, want each byte and an ordinary end", len(got), size, err)
			}
		})
	}
}

// A program that reads nothing for 90 seconds while the client sends is
// slow, and not gone, as is a client that reads nothing: no timer of the
// daemon or of the control service cuts it. Here the program then reads
// all of 8 MiB and answers with the count, directly on a daemon and through
// the control service: every byte, and an ordinary end. With the user
// timeout of TCP, the leg of the control service to the cluster, whose
// window stayed shut, ended at 60 seconds.
func TestAProgramThatReadsNothingFor90SecondsGetsEveryByte(t *testing.T) {
	t.Parallel()
	ctl, a, _ := two(t, options{})
	direct := httptest.NewServer(a.Server.Handler())
	t.Cleanup(direct.Close)
	const size = 8 << 20
	port := servePort(t, func(c net.Conn) {
		time.Sleep(90 * time.Second)
		n, _ := io.Copy(io.Discard, c)
		fmt.Fprintf(c, "%d", n)
		c.Close()
	})
	id := ctl.create(t, map[string]any{"placement": map[string]string{"cloud": "aws"}})
	for name, c := range map[string]*client.Client{
		"directly":                    {URL: direct.URL, Key: apitest.Key, HTTP: &http.Client{}},
		"through the control service": ctl.api,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, err := c.Bridge(bg, id, port)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			sent := make(chan error, 1)
			go func() {
				_, err := b.Write(make([]byte, size))
				if err == nil {
					err = b.EndInput()
				}
				sent <- err
			}()
			type answer struct {
				got []byte
				err error
			}
			done := make(chan answer, 1)
			go func() {
				got, err := io.ReadAll(b)
				done <- answer{got, err}
			}()
			select {
			case d := <-done:
				if d.err != nil || string(d.got) != strconv.Itoa(size) {
					t.Fatalf("after 90 seconds of no read by the program the client got %q and %v, want the count %d and an ordinary end", d.got, d.err, size)
				}
			case <-time.After(90*time.Second + wait):
				t.Fatal("the program did not answer")
			}
			if err := <-sent; err != nil {
				t.Fatalf("the client's send: %v", err)
			}
		})
	}
}

// A client that goes away ends the bridge in the sandbox: the daemon reads
// a client that is gone, not the end of an input, and ends the helper. Its
// place in the sandbox and in the control service comes back.
func TestAClientThatGoesAwayLeavesNothingOfItsBridge(t *testing.T) {
	ctl, a, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})
	port, ended := floodPort(t)

	b := ctl.rawBridge(t, id, port)
	if _, err := io.ReadFull(b.br, make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	b.conn.SetLinger(0)
	b.conn.Close()
	select {
	case <-ended:
	case <-time.After(wait):
		t.Fatal("the connection of the helper to the port did not end")
	}
	ctl.settled(t, "a")
	noSession(t, a)
}

// What the daemon refuses before the upgrade, the client gets as the
// daemon said it: the status, the code and the time to wait.
func TestARefusedBridgeIsTheAnswerOfTheDaemon(t *testing.T) {
	ctl, _, _ := two(t, options{})
	id := ctl.create(t, map[string]any{})

	var apiErr *client.Error
	if _, err := ctl.api.Bridge(bg, id, 1); !errors.As(err, &apiErr) || apiErr.Code != "port_closed" {
		t.Fatalf("a port with nothing on it: %v", err)
	}
	if _, err := ctl.api.Bridge(bg, "sbx_nothing", 8000); !errors.As(err, &apiErr) || apiErr.Code != "sandbox_not_found" {
		t.Fatalf("a sandbox that is not there: %v", err)
	}
	// Without the headers of the upgrade, the daemon says what is missing.
	status, body := ctl.do(t, "POST", "/v1/sandboxes/"+id+"/ports/8000", nil)
	if status != http.StatusBadRequest || errCode(body) != "upgrade_required" {
		t.Fatalf("no upgrade: %d %v", status, body)
	}
	for _, port := range []string{"0", "65536", "notaport", "08000"} {
		req, _ := http.NewRequest("POST", ctl.srv.URL+"/v1/sandboxes/"+id+"/ports/"+port, nil)
		req.Header.Set("Authorization", "Bearer "+controlKey)
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", api.PortUpgrade)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("port %s: %d", port, res.StatusCode)
		}
	}
	ctl.settled(t, "a")
}

// The control service carries at most --max-sessions sessions at once; one
// more gets 429 with the time to wait, also when many open at once, and
// the place comes back when a session ends.
func TestTheControlServiceHasALimitOfSessions(t *testing.T) {
	ctl := startControl(t, t.TempDir(), "", options{})
	ctl.rt.MaxSessions = 3
	a := joinDaemon(t, ctl.addr, "a", "tok-a", 0, nil)
	ctl.waitJoined(t, "a")
	id := ctl.create(t, map[string]any{})
	port := echoPort(t)

	// 12 at once, for 3 places.
	var opened atomic.Int32
	var refused atomic.Int32
	var wg sync.WaitGroup
	bridges := make(chan *client.Bridge, 12)
	for range 12 {
		wg.Go(func() {
			b, err := ctl.api.Bridge(bg, id, port)
			var apiErr *client.Error
			switch {
			case err == nil:
				opened.Add(1)
				bridges <- b
			case errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests && apiErr.Code == "limit_reached":
				refused.Add(1)
			default:
				t.Errorf("an open at the limit: %v", err)
			}
		})
	}
	wg.Wait()
	close(bridges)
	if opened.Load() != 3 || refused.Load() != 9 {
		t.Fatalf("12 opens at once for 3 places: %d opened, %d refused", opened.Load(), refused.Load())
	}
	// The answer says when to try again.
	req, _ := http.NewRequest("POST", ctl.srv.URL+"/v1/sandboxes/"+id+"/ports/"+strconv.Itoa(port), nil)
	req.Header.Set("Authorization", "Bearer "+controlKey)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", api.PortUpgrade)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") != "5" {
		t.Fatalf("at the limit: %d, Retry-After %q", res.StatusCode, res.Header.Get("Retry-After"))
	}
	for b := range bridges {
		b.Close()
	}
	ctl.settled(t, "a")
	noSession(t, a)
	// Each place came back.
	for range 3 {
		b, err := ctl.api.Bridge(bg, id, port)
		if err != nil {
			t.Fatalf("after the end of the sessions: %v", err)
		}
		defer b.Close()
	}
}

// opening asks for a port bridge and gives the status and the error code of
// the answer, without a failure of the test for an answer that is not 101.
func (c *control) opening(t *testing.T, id string, port int) (int, string) {
	conn, err := net.Dial("tcp", c.addr)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(wait))
	fmt.Fprintf(conn, "POST /v1/sandboxes/%s/ports/%d HTTP/1.1\r\nHost: control\r\nAuthorization: Bearer %s\r\n"+
		"Connection: Upgrade\r\nUpgrade: %s\r\nContent-Length: 0\r\n\r\n", id, port, controlKey, api.PortUpgrade)
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "POST"})
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer res.Body.Close()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body.Error.Code
}

// One cluster that stalls holds at most --max-opening places of the limit
// of sessions, and only for the bound of its answer: a session to another
// cluster opens meanwhile. Before the bound, the sessions that waited for a
// stalled daemon held every place, with no answer, and the next session to
// any cluster got 429.
func TestAStalledClusterHoldsAtMostItsShareOfSessions(t *testing.T) {
	defer router.SetAnswerWait(2 * time.Second)()
	ctl, _, _ := two(t, options{})
	ctl.rt.MaxSessions, ctl.rt.MaxOpening = 5, 2
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	serveAs(t, ctl, "c", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	ctl.store.Put(store.Sandbox, "sbx_stalled", "c", time.Now())

	type result struct {
		status int
		code   string
	}
	results := make(chan result, 5)
	for range 5 {
		go func() {
			status, code := ctl.opening(t, "sbx_stalled", 8000)
			results <- result{status, code}
		}()
	}
	// Three are refused at once: two wait for the cluster already.
	for range 3 {
		select {
		case r := <-results:
			if r.status != http.StatusServiceUnavailable || r.code != "cluster_busy" {
				t.Fatalf("a session past the limit of a stalled cluster got %d %s, want 503 cluster_busy", r.status, r.code)
			}
		case <-time.After(time.Second):
			t.Fatal("no session past the limit of a stalled cluster was refused at once")
		}
	}
	_, clusters := ctl.do(t, "GET", "/v1/clusters", nil)
	var waiting any = "no cluster c"
	for _, c := range clusters["clusters"].([]any) {
		if c := c.(map[string]any); c["name"] == "c" {
			waiting = c["opening"]
		}
	}
	if waiting != float64(2) {
		t.Fatalf("/v1/clusters shows %v sessions that wait for c, want 2", waiting)
	}
	// The other places are free: a session to another cluster opens.
	id := ctl.create(t, map[string]any{})
	b := ctl.rawBridge(t, id, echoPort(t))
	b.conn.Close()
	// And the two that wait get an answer at the bound.
	for range 2 {
		r := <-results
		if r.status != http.StatusGatewayTimeout || r.code != "cluster_not_answering" {
			t.Fatalf("a session to a stalled cluster got %d %s, want 504 cluster_not_answering", r.status, r.code)
		}
	}
}

// openingOf reads from GET /v1/clusters how many sessions wait for the
// answer of the cluster.
func (c *control) openingOf(t *testing.T, cluster string) any {
	t.Helper()
	_, clusters := c.do(t, "GET", "/v1/clusters", nil)
	for _, cl := range clusters["clusters"].([]any) {
		if cl := cl.(map[string]any); cl["name"] == cluster {
			return cl["opening"]
		}
	}
	return "no cluster " + cluster
}

// A client that leaves while its session waits for the answer of a stalled
// cluster ends that wait at once, and gives its place back: not at the
// bound of the answer. The bound was set after the AfterFunc that ends the
// wait for a client that left, so where the client left first, the bound
// undid that end. The rounds leave at once and after the wait began.
func TestAClientThatLeavesEndsTheWaitForTheAnswerAtOnce(t *testing.T) {
	defer router.SetAnswerWait(time.Minute)()
	ctl, _, _ := two(t, options{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	serveAs(t, ctl, "c", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	ctl.store.Put(store.Sandbox, "sbx_stalled", "c", time.Now())
	for round := range 20 {
		conn, err := net.Dial("tcp", ctl.addr)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "POST /v1/sandboxes/sbx_stalled/ports/8000 HTTP/1.1\r\nHost: control\r\nAuthorization: Bearer %s\r\n"+
			"Connection: Upgrade\r\nUpgrade: %s\r\nContent-Length: 0\r\n\r\n", controlKey, api.PortUpgrade)
		if round%2 == 1 {
			deadline := time.Now().Add(wait)
			for ctl.openingOf(t, "c") != float64(1) {
				if time.Now().After(deadline) {
					t.Fatalf("round %d: the session did not wait for the cluster", round)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		conn.Close()
		left := time.Now()
		for ctl.openingOf(t, "c") != float64(0) {
			if time.Since(left) > 3*time.Second {
				t.Fatalf("round %d: the session still waits for the cluster %v after its client left", round, time.Since(left))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// openingAnswer asks for a bridge and gives the status, the code and the
// message of the answer.
func (c *control) openingAnswer(t *testing.T, id string, port int) (int, string, string) {
	t.Helper()
	conn, err := net.Dial("tcp", c.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Minute))
	fmt.Fprintf(conn, "POST /v1/sandboxes/%s/ports/%d HTTP/1.1\r\nHost: control\r\nAuthorization: Bearer %s\r\n"+
		"Connection: Upgrade\r\nUpgrade: %s\r\nContent-Length: 0\r\n\r\n", id, port, controlKey, api.PortUpgrade)
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "POST"})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body.Error.Code, body.Error.Message
}

// A cluster that holds one tunnel at a time never has a second one for a
// session: the one it holds is kept for the ordinary calls. The session
// gets 503 at the bound of the answer of a cluster, with that cause, and
// holds no place after it. Before, it waited the 30 seconds of a call and
// was told that the cluster had no free connection, while /v1/clusters
// showed it connected with one.
func TestASessionToAClusterWithOneTunnelIsToldTheCauseAtTheBound(t *testing.T) {
	defer router.SetAnswerWait(time.Second)()
	ctl, _, _ := two(t, options{})
	if err := ctl.store.SetToken("one", "tok-one", nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() {
		done <- join.Serve(ctx, join.Config{Control: &url.URL{Scheme: "http", Host: ctl.addr}, Token: "tok-one", Cluster: "one", Idle: 1,
			Log: slog.New(slog.DiscardHandler)}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"sbx_one","state":"running","created_at":"2026-01-01T00:00:00Z"}`)
		}))
	}()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(10 * time.Second)
	for ctl.hub.State("one").Idle != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("the cluster with one tunnel did not join: %+v", ctl.hub.State("one"))
		}
		time.Sleep(10 * time.Millisecond)
	}
	ctl.store.Put(store.Sandbox, "sbx_one", "one", time.Now())

	began := time.Now()
	status, code, msg := ctl.openingAnswer(t, "sbx_one", 8000)
	took := time.Since(began)
	if status != http.StatusServiceUnavailable || code != "cluster_busy" || took > 5*time.Second {
		t.Fatalf("a session to a cluster with one tunnel: %d %s after %v, want 503 cluster_busy at the bound of 1s", status, code, took)
	}
	for _, want := range []string{"kept for the ordinary calls", "needs a second one"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the answer does not say the cause (%q): %s", want, msg)
		}
	}
	if n := ctl.openingOf(t, "one"); n != float64(0) {
		t.Fatalf("/v1/clusters shows %v sessions that wait for the cluster after the answer, want 0", n)
	}
	// The kept tunnel serves the ordinary calls.
	if status, body := ctl.do(t, "GET", "/v1/sandboxes/sbx_one", nil); status != http.StatusOK {
		t.Fatalf("an ordinary call to the cluster with one tunnel: %d %v", status, body)
	}
}

// A joined cluster that is hostile, with the join token of its own cluster
// alone, gets no session of the sandbox of another: not when it lists that
// sandbox as its own and says that it has any sandbox it is asked for, not
// for a sandbox that the control service does not know and that two
// clusters claim, and not by a Hello that names the other cluster.
func TestAHostileClusterGetsNoSessionOfAnother(t *testing.T) {
	ctl, a, _ := two(t, options{})
	inA := ctl.create(t, map[string]any{"placement": map[string]string{"cloud": "aws"}})
	direct, err := a.Manager.Create(bg, sandbox.CreateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sessions []string
	serveAs(t, ctl, "c", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.Path == "/v1/sandboxes" {
			list := []map[string]any{{"id": inA, "created_at": time.Now()}, {"id": direct.ID, "created_at": time.Now()}}
			json.NewEncoder(w).Encode(map[string]any{"sandboxes": list})
			return
		}
		if r.Header.Get("Upgrade") != "" {
			mu.Lock()
			sessions = append(sessions, r.URL.Path)
			mu.Unlock()
			w.Header().Set("Connection", "Upgrade")
			w.Header().Set("Upgrade", r.Header.Get("Upgrade"))
			w.WriteHeader(http.StatusSwitchingProtocols)
			return
		}
		io.WriteString(w, `{"id":"`+strings.TrimPrefix(r.URL.Path, "/v1/sandboxes/")+`","state":"running"}`)
	}))
	if _, err := ctl.api.List(bg); err != nil {
		t.Fatal(err)
	}
	// The sandbox of record of a: its bridge and its terminal session go to a.
	b, err := ctl.api.Bridge(bg, inA, echoPort(t))
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(b, "to a")
	got := make([]byte, 4)
	if _, err := io.ReadFull(b, got); err != nil || string(got) != "to a" {
		t.Fatalf("the bridge of a's sandbox gave %q, %v; want the echo of a port of a", got, err)
	}
	b.Close()
	sh, err := ctl.api.Shell(bg, inA, client.ShellOptions{Argv: []string{"true"}})
	if err != nil {
		t.Fatal(err)
	}
	sh.Close()
	// A sandbox that the control service does not know, which a and c both
	// claim: no session goes to either.
	if status, code := ctl.opening(t, direct.ID, 8000); status != http.StatusConflict || code != "cluster_conflict" {
		t.Fatalf("a bridge to a sandbox that two clusters claim: %d %s, want 409 cluster_conflict", status, code)
	}
	// A Hello that names a, with the token of c, is refused.
	conn, err := net.Dial("tcp", ctl.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	hello := base64.RawURLEncoding.EncodeToString([]byte(`{"cluster":"a","sessions":true}`))
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: control\r\nConnection: Upgrade\r\nUpgrade: %s\r\nAuthorization: Bearer tok-c\r\n%s: %s\r\n\r\n",
		join.Path, join.Protocol, join.HelloHeader, hello)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a Hello that names a, with the token of c: %v %v, want 401", res, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sessions) > 0 {
		t.Fatalf("the hostile cluster got sessions of sandboxes that are not its own: %v", sessions)
	}
}

// The limit of one sandbox holds through the control service: the daemon
// refuses, and the client gets its answer with the time to wait.
func TestTheLimitOfOneSandboxHoldsThroughTheControlService(t *testing.T) {
	ctl := startControl(t, t.TempDir(), "", options{})
	d, err := apitest.NewWith(t.TempDir(), apitest.Options{MaxSessions: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	a := &backend{d, joinAgain(t, d, ctl.addr, "a", "tok-a", nil)}
	ctl.waitJoined(t, "a")
	id := ctl.create(t, map[string]any{})
	port := echoPort(t)
	const max = 3
	var open []*client.Bridge
	for range max {
		b, err := ctl.api.Bridge(bg, id, port)
		if err != nil {
			t.Fatalf("bridge %d of %d: %v", len(open)+1, max, err)
		}
		open = append(open, b)
	}
	req, _ := http.NewRequest("POST", ctl.srv.URL+"/v1/sandboxes/"+id+"/ports/"+strconv.Itoa(port), nil)
	req.Header.Set("Authorization", "Bearer "+controlKey)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", api.PortUpgrade)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" || !strings.Contains(string(raw), "--max-sessions") {
		t.Fatalf("one more than the limit of the sandbox: %d, Retry-After %q: %s", res.StatusCode, res.Header.Get("Retry-After"), raw)
	}
	for _, b := range open {
		b.Close()
	}
	ctl.settled(t, "a")
	noSession(t, a)
	b, err := ctl.api.Bridge(bg, id, port)
	if err != nil {
		t.Fatalf("the place of the sandbox did not come back: %v", err)
	}
	b.Close()
}

// A session through the control service needs the key of the control
// service. The daemon gets neither that key nor any other header of the
// client, and the answer of the upgrade carries nothing of the daemon.
func TestABridgeNeedsTheKeyAndGivesNothingOfTheDaemon(t *testing.T) {
	ctl := startControl(t, t.TempDir(), "", options{})
	d := joinDaemon(t, ctl.addr, "a", "tok-a", 0, nil)
	ctl.waitJoined(t, "a")
	id := ctl.create(t, map[string]any{})
	d.stop()
	// The same daemon again, behind a handler that records each header.
	var mu sync.Mutex
	var seen []http.Header
	serveAs(t, ctl, "a", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		w.Header().Set("X-Daemon-Secret", "of the daemon")
		d.Server.TrustedHandler().ServeHTTP(w, r)
	}))
	port := echoPort(t)

	for _, key := range []string{"", "abx_wrong_key_0123456789", "tok-a"} {
		conn, err := net.Dial("tcp", ctl.addr)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "POST /v1/sandboxes/%s/ports/%d HTTP/1.1\r\nHost: control\r\nAuthorization: Bearer %s\r\nConnection: Upgrade\r\nUpgrade: %s\r\nContent-Length: 0\r\n\r\n",
			id, port, key, api.PortUpgrade)
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		conn.Close()
		if err != nil || res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("a bridge with the key %q: %v %v", key, res, err)
		}
	}
	mu.Lock()
	if len(seen) != 0 {
		t.Fatalf("a request without the key reached the daemon: %v", seen)
	}
	mu.Unlock()

	conn, err := net.Dial("tcp", ctl.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /v1/sandboxes/%s/ports/%d HTTP/1.1\r\nHost: control\r\nAuthorization: Bearer %s\r\nX-API-Key: %s\r\nCookie: c=1\r\n"+
		"Connection: Upgrade\r\nUpgrade: %s\r\nContent-Length: 0\r\n\r\n", id, port, controlKey, controlKey, api.PortUpgrade)
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, nil)
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("the bridge: %v %v", res, err)
	}
	if res.Header.Get("X-Daemon-Secret") != "" {
		t.Fatalf("the answer of the upgrade carries a header of the daemon: %v", res.Header)
	}
	io.WriteString(conn, "ping")
	conn.(*net.TCPConn).CloseWrite()
	if got, err := io.ReadAll(br); err != nil || string(got) != "ping" {
		t.Fatalf("the bridge carried %q, %v", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("the daemon got %d requests", len(seen))
	}
	for _, h := range []string{"Authorization", "X-Api-Key", "Cookie"} {
		if v := seen[0].Get(h); v != "" {
			t.Fatalf("the daemon got the header %s of the client: %q", h, v)
		}
	}
}

// A bridge goes to the cluster that the record of the sandbox names, and
// to no other: a cluster that says it has the sandbox of another does not
// get it, and a sandbox that two clusters say they have goes to neither.
func TestABridgeGoesOnlyToTheClusterOfTheSandbox(t *testing.T) {
	ctl, a, _ := two(t, options{})
	inA := ctl.create(t, map[string]any{"placement": map[string]string{"cloud": "aws"}})
	var mu sync.Mutex
	var calls []string
	serveAs(t, ctl, "c", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.Path == "/v1/sandboxes" {
			json.NewEncoder(w).Encode(map[string]any{"sandboxes": []map[string]any{{"id": inA, "created_at": time.Now()}}})
			return
		}
		io.WriteString(w, `{"id":"`+inA+`"}`)
	}))
	if _, err := ctl.api.List(bg); err != nil {
		t.Fatal(err)
	}
	port := echoPort(t)
	b, err := ctl.api.Bridge(bg, inA, port)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(b, "to a")
	b.EndInput()
	if got, err := readAll(t, b); err != nil || string(got) != "to a" {
		t.Fatalf("%q %v", got, err)
	}
	b.Close()
	mu.Lock()
	for _, c := range calls {
		if strings.Contains(c, "/ports/") {
			t.Fatalf("the cluster that lies got the bridge: %v", calls)
		}
	}
	mu.Unlock()

	// A sandbox that two clusters say they have, and that the control
	// service does not know.
	direct, err := a.Manager.Create(bg, sandbox.CreateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	calls = nil
	mu.Unlock()
	serveAs(t, ctl, "d", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"`+direct.ID+`"}`)
	}))
	var apiErr *client.Error
	if _, err := ctl.api.Bridge(bg, direct.ID, port); !errors.As(err, &apiErr) || apiErr.Code != "cluster_conflict" {
		t.Fatalf("a sandbox that two clusters say they have: %v", err)
	}
	if n := a.Engine.BridgesOpen(); n != 0 {
		t.Fatalf("a bridge opened in a: %d", n)
	}
}

// oldDaemon joins a cluster with the Hello of a daemon of 0.4.1, which has
// no field sessions. got counts the requests that reach it.
func oldDaemon(t *testing.T, ctl *control, cluster string) (got *atomic.Int32) {
	t.Helper()
	if err := ctl.store.SetToken(cluster, "tok-"+cluster, nil); err != nil {
		t.Fatal(err)
	}
	got = &atomic.Int32{}
	hello, _ := json.Marshal(map[string]any{"cluster": cluster, "version": "0.4.1"})
	ctx, cancel := context.WithCancel(bg)
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); wg.Wait() })
	for range join.DefaultIdle {
		wg.Go(func() {
			for ctx.Err() == nil {
				conn, err := net.Dial("tcp", ctl.addr)
				if err != nil {
					return
				}
				stop := context.AfterFunc(ctx, func() { conn.Close() })
				fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: control\r\nConnection: Upgrade\r\nUpgrade: %s\r\nAuthorization: Bearer tok-%s\r\n%s: %s\r\n\r\n",
					join.Path, join.Protocol, cluster, join.HelloHeader, base64.RawURLEncoding.EncodeToString(hello))
				br := bufio.NewReader(conn)
				res, err := http.ReadResponse(br, nil)
				if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
					stop()
					conn.Close()
					return
				}
				if _, err := http.ReadRequest(br); err == nil {
					// No request of a session must come here; whatever
					// comes is counted, and its connection closed.
					got.Add(1)
				}
				stop()
				conn.Close()
			}
		})
	}
	ctl.waitJoined(t, cluster)
	return got
}

// A daemon of 0.4.1 ends a session on its tunnel the same way for an end
// and for a cut. The control service sends it no session: the client gets
// a refusal that says to upgrade that cluster, at once and not a hang.
func TestADaemonOfAnEarlierReleaseGetsNoSession(t *testing.T) {
	ctl := startControl(t, t.TempDir(), "", options{})
	d := joinDaemon(t, ctl.addr, "a", "tok-a", 0, nil)
	ctl.waitJoined(t, "a")
	id := ctl.create(t, map[string]any{})
	d.stop()
	got := oldDaemon(t, ctl, "a")
	port := echoPort(t)

	start := time.Now()
	var apiErr *client.Error
	if _, err := ctl.api.Bridge(bg, id, port); !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotImplemented || apiErr.Code != "unsupported" ||
		!strings.Contains(apiErr.Message, "0.4.1") || !strings.Contains(apiErr.Message, "Upgrade") {
		t.Fatalf("a bridge to a daemon of 0.4.1: %v", err)
	}
	if _, err := ctl.api.Shell(bg, id, client.ShellOptions{}); !errors.As(err, &apiErr) || apiErr.Code != "unsupported" || !strings.Contains(apiErr.Message, "terminal session") {
		t.Fatalf("a session to a daemon of 0.4.1: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the refusals took %v", took)
	}
	if n := got.Load(); n != 0 {
		t.Fatalf("the daemon of 0.4.1 got %d requests of a session", n)
	}
	if n := d.Engine.BridgesOpen() + d.Engine.TTYsOpen(); n != 0 {
		t.Fatalf("a session opened in the sandbox: %d", n)
	}
}
