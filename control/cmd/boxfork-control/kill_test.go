package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"boxfork/internal/client"
)

// wait bounds each wait of these tests.
const wait = 30 * time.Second

// proc is a program of the test that runs as a process of its own, so that
// a test can kill it as a crash does: with SIGKILL, and the system closes
// its connections.
type proc struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
}

func start(t *testing.T, env []string, name string, args ...string) *proc {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &proc{cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout)}
	t.Cleanup(p.kill)
	return p
}

func (p *proc) kill() {
	p.cmd.Process.Kill()
	p.cmd.Wait()
}

// build builds the control service and the test server of this tree.
func build(t *testing.T) (control, testserver string) {
	t.Helper()
	dir := t.TempDir()
	control, testserver = filepath.Join(dir, "boxfork-control"), filepath.Join(dir, "boxfork-testserver")
	for _, b := range [][]string{{control, "."}, {testserver, "boxfork/cmd/boxfork-testserver"}} {
		if out, err := exec.Command("go", "build", "-o", b[0], b[1]).CombinedOutput(); err != nil {
			t.Fatalf("go build %s: %v\n%s", b[1], err, out)
		}
	}
	return control, testserver
}

// fleet is a control service and one test server joined to it as the
// cluster a, each a process of its own.
type fleet struct {
	t                    *testing.T
	control, testserver  string
	data, addr, tok, key string
	ctl, daemon          *proc
	api                  *client.Client
}

func newFleet(t *testing.T) *fleet {
	t.Helper()
	f := &fleet{t: t, data: t.TempDir()}
	f.control, f.testserver = build(t)
	out, err := exec.Command(f.control, "token", "--data-dir", f.data, "a").Output()
	if err != nil {
		t.Fatal(err)
	}
	f.tok = strings.TrimSpace(string(out))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.addr = ln.Addr().String()
	ln.Close()
	f.startControl()
	f.startDaemon()
	return f
}

func (f *fleet) startControl() {
	f.t.Helper()
	f.ctl = start(f.t, nil, f.control, "serve", "--listen", f.addr, "--data-dir", f.data)
	deadline := time.Now().Add(wait)
	for {
		raw, err := os.ReadFile(filepath.Join(f.data, "api-key"))
		if err == nil {
			f.key = strings.TrimSpace(string(raw))
			f.api = &client.Client{URL: "http://" + f.addr, Key: f.key, HTTP: &http.Client{}}
			if _, err := f.api.Info(context.Background()); err == nil {
				return
			}
		}
		if time.Now().After(deadline) {
			f.t.Fatal("the control service did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fleet) startDaemon() {
	f.t.Helper()
	f.daemon = start(f.t, []string{"BOXFORK_JOIN_TOKEN=" + f.tok}, f.testserver, "--gpus", "0", "--join", "http://"+f.addr, "--cluster-name", "a")
	if _, err := f.daemon.out.ReadString('\n'); err != nil {
		f.t.Fatal(err)
	}
	f.joined()
}

// joined waits until the cluster has its idle tunnels, and gives the count
// of the sessions that the control service carries to it.
func (f *fleet) joined() {
	f.t.Helper()
	deadline := time.Now().Add(wait)
	for {
		if s, n, ok := f.cluster(); ok && n >= 4 && s == 0 {
			return
		}
		if time.Now().After(deadline) {
			s, n, _ := f.cluster()
			f.t.Fatalf("the cluster has %d tunnels and %d sessions", n, s)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fleet) cluster() (sessions, tunnels int, ok bool) {
	req, _ := http.NewRequest("GET", "http://"+f.addr+"/v1/clusters", nil)
	req.Header.Set("Authorization", "Bearer "+f.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, 0, false
	}
	defer res.Body.Close()
	var body struct {
		Clusters []struct {
			Name     string `json:"name"`
			Sessions int    `json:"sessions"`
			Tunnels  int    `json:"tunnels"`
		} `json:"clusters"`
	}
	json.NewDecoder(res.Body).Decode(&body)
	for _, c := range body.Clusters {
		if c.Name == "a" {
			return c.Sessions, c.Tunnels, true
		}
	}
	return 0, 0, false
}

// open makes a sandbox and opens a bridge and a terminal session in it.
// The port sends a part of an answer and waits; ended is closed when the
// connection of the helper to it ends.
func (f *fleet) open() (*client.Bridge, *client.Shell, <-chan struct{}) {
	f.t.Helper()
	ctx := context.Background()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { ln.Close() })
	ended := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		c.Write([]byte("part"))
		io.Copy(io.Discard, c)
		c.Close()
		close(ended)
	}()
	sb, err := f.api.Create(ctx, client.CreateOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	b, err := f.api.Bridge(ctx, sb.ID, ln.Addr().(*net.TCPAddr).Port)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { b.Close() })
	if _, err := io.ReadFull(b, make([]byte, 4)); err != nil {
		f.t.Fatal(err)
	}
	sh, err := f.api.Shell(ctx, sb.ID, client.ShellOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { sh.Close() })
	sh.Write([]byte("size\n"))
	got := ""
	for !strings.Contains(got, "80x24") {
		p, _, err := sh.Next()
		if err != nil {
			f.t.Fatal(err)
		}
		got += string(p)
	}
	return b, sh, ended
}

// ends reads a bridge and a session to their end, within the wait.
func ends(t *testing.T, b *client.Bridge, sh *client.Shell) (bridge, session error) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, bridge = io.Copy(io.Discard, b)
		for session == nil {
			_, _, session = sh.Next()
		}
	}()
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatalf("the bridge and the session did not end in %v", wait)
	}
	return bridge, session
}

// A control service over HTTPS speaks HTTP/1.1 also to a client that
// offers HTTP/2, as curl does: HTTP/2 has no upgrade, and a request for a
// bridge over it would reach the daemon without the headers of its
// upgrade.
func TestOverHTTPSABridgeIsAskedForInHTTP11(t *testing.T) {
	control, _ := build(t)
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	data := filepath.Join(dir, "data")
	start(t, nil, control, "serve", "--listen", addr, "--data-dir", data, "--tls-cert", certFile, "--tls-key", keyFile)
	roots := x509.NewCertPool()
	cert, _ := x509.ParseCertificate(der)
	roots.AddCert(cert)
	deadline := time.Now().Add(wait)
	for {
		conn, err := tls.Dial("tcp", addr, &tls.Config{RootCAs: roots, NextProtos: []string{"h2", "http/1.1"}})
		if err == nil {
			got := conn.ConnectionState().NegotiatedProtocol
			conn.Close()
			if got == "h2" {
				t.Fatal("the control service agreed to HTTP/2")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the control service did not answer over TLS: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A daemon that is killed, and a control service that is killed, are cuts
// that the client sees: a reset for a bridge, and a session without an
// exit code. Neither is an ordinary end of a short stream. The system ends
// the connections of a killed process with no word from it, so each side
// resets its connections of a bridge from the start, and puts an ordinary
// end in their place only when the session itself ended.
func TestAKillOfTheDaemonOrOfTheControlServiceIsACut(t *testing.T) {
	f := newFleet(t)

	b, sh, _ := f.open()
	f.daemon.kill()
	bridge, session := ends(t, b, sh)
	if !errors.Is(bridge, client.ErrBridgeCut) {
		t.Fatalf("a killed daemon reached the client of a bridge as %v, want ErrBridgeCut", bridge)
	}
	if !errors.Is(session, client.ErrShellCutShort) || !strings.Contains(session.Error(), "between the control service and the cluster a") {
		t.Fatalf("a killed daemon reached the client of a session as %v", session)
	}
	if _, ok := sh.ExitCode(); ok {
		t.Fatal("the session of a killed daemon has an exit code")
	}
	b.Close()
	sh.Close()
	deadline := time.Now().Add(wait)
	for {
		if s, _, ok := f.cluster(); ok && s == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the control service still carries a session of the killed daemon")
		}
		time.Sleep(20 * time.Millisecond)
	}

	f.startDaemon()
	b, sh, ended := f.open()
	f.ctl.kill()
	bridge, session = ends(t, b, sh)
	if !errors.Is(bridge, client.ErrBridgeCut) {
		t.Fatalf("a killed control service reached the client of a bridge as %v, want ErrBridgeCut", bridge)
	}
	if !errors.Is(session, client.ErrShellCutShort) {
		t.Fatalf("a killed control service reached the client of a session as %v", session)
	}
	if _, ok := sh.ExitCode(); ok {
		t.Fatal("the session of a killed control service has an exit code")
	}
	// The daemon reads a client that is gone, and ends the helper.
	select {
	case <-ended:
	case <-time.After(wait):
		t.Fatal("the helper of the bridge is still connected to the port after the control service was killed")
	}
}
