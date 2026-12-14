package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:7070": true, "[::1]:7070": true, "localhost:7070": true,
		"0.0.0.0:7070": false, "[::]:7070": false, "10.0.0.5:7070": false, ":7070": false,
	} {
		if got := isLoopback(addr); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}

var discard = slog.New(slog.DiscardHandler)

// selfSigned writes a certificate for 127.0.0.1 and its key, and returns the
// two paths and the certificate.
func selfSigned(t *testing.T) (certFile, keyFile string, cert *x509.Certificate) {
	t.Helper()
	certPEM, keyPEM, cert := newPair(t, 1)
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile, cert
}

// newPair makes a certificate for 127.0.0.1 with this serial number, and its
// key, both in PEM.
func newPair(t *testing.T, serial int64) (certPEM, keyPEM []byte, cert *x509.Certificate) {
	t.Helper()
	return newPairUntil(t, serial, time.Now().Add(time.Hour))
}

// newPairUntil is newPair with a certificate that ends at notAfter.
func newPairUntil(t *testing.T, serial int64, notAfter time.Time) (certPEM, keyPEM []byte, cert *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "boxfork test"},
		NotBefore:    notAfter.Add(-90 * 24 * time.Hour),
		NotAfter:     notAfter,
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), cert
}

// A renewal puts new files where the old ones were, as certbot does: it
// writes the new pair beside the old one and then points the two links at
// it, the key first. A client sees the new certificate at its next
// connection, with no restart of the daemon, and between the two links it
// still gets the old certificate, not an error.
func TestTLSConfigServesARenewedCertificate(t *testing.T) {
	dir := t.TempDir()
	certLink, keyLink := filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
	pool := x509.NewCertPool()
	// renew writes pair n beside the others and points one link, or both,
	// at it.
	write := func(n int64) {
		certPEM, keyPEM, cert := newPair(t, n)
		pool.AddCert(cert)
		for name, b := range map[string][]byte{fmt.Sprintf("cert%d.pem", n): certPEM, fmt.Sprintf("key%d.pem", n): keyPEM} {
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	link := func(target, name string) {
		tmp := name + ".new"
		if err := os.Symlink(target, tmp); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, name); err != nil {
			t.Fatal(err)
		}
	}
	write(1)
	link("cert1.pem", certLink)
	link("key1.pem", keyLink)

	conf, err := tlsConfig(certLink, keyLink, discard)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{TLSConfig: conf, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })}
	go serveOn(srv, ln)
	defer srv.Close()
	// served returns the serial number of the certificate that a new
	// connection gets.
	served := func() int64 {
		t.Helper()
		c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: pool})
		if err != nil {
			t.Fatalf("a new connection: %v", err)
		}
		defer c.Close()
		return c.ConnectionState().PeerCertificates[0].SerialNumber.Int64()
	}
	if got := served(); got != 1 {
		t.Fatalf("before the renewal: certificate %d, want 1", got)
	}

	write(2)
	link("key2.pem", keyLink)
	if got := served(); got != 1 {
		t.Errorf("with the new key and the old certificate: certificate %d, want the one from before, 1", got)
	}
	link("cert2.pem", certLink)
	if got := served(); got != 2 {
		t.Errorf("after the renewal: certificate %d, want the renewed one, 2", got)
	}

	// The same for a file that is written over in place, and the files of
	// a later renewal are read too.
	write(3)
	for from, to := range map[string]string{"cert3.pem": "cert2.pem", "key3.pem": "key2.pem"} {
		b, err := os.ReadFile(filepath.Join(dir, from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, to), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := served(); got != 3 {
		t.Errorf("after the files were written over: certificate %d, want 3", got)
	}

	// Written over in place with the same size and the same time of
	// change, as cp -p does.
	cert3 := filepath.Join(dir, "cert2.pem")
	old, err := os.Stat(cert3)
	if err != nil {
		t.Fatal(err)
	}
	var certPEM, keyPEM []byte
	for n := 0; ; n++ {
		var cert *x509.Certificate
		certPEM, keyPEM, cert = newPair(t, 4)
		if int64(len(certPEM)) == old.Size() {
			pool.AddCert(cert)
			break
		}
		if n == 200 {
			t.Fatal("no certificate of the same size")
		}
	}
	for name, b := range map[string][]byte{"cert2.pem": certPEM, "key2.pem": keyPEM} {
		path := filepath.Join(dir, name)
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	if got := served(); got != 4 {
		t.Errorf("after a copy in place with the same size and time: certificate %d, want 4", got)
	}
}

// The log says what a person must act on, and not what passes by itself.
func TestTLSConfigSaysWhatLasts(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
	put := func(name string, b []byte) {
		if err := os.WriteFile(name+".new", b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(name+".new", name); err != nil {
			t.Fatal(err)
		}
	}
	certPEM, keyPEM, _ := newPairUntil(t, 1, time.Now().Add(60*24*time.Hour))
	put(certFile, certPEM)
	put(keyFile, keyPEM)
	conf, err := tlsConfig(certFile, keyFile, log)
	if err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("a certificate for 60 days more is worth no line: %s", buf.String())
	}

	// A swap of the two files, the key first: no warning while it is a
	// swap, and one when the two still disagree after the grace.
	certPEM, keyPEM, _ = newPairUntil(t, 2, time.Now().Add(60*24*time.Hour))
	put(keyFile, keyPEM)
	conf.GetCertificate(nil)
	if strings.Contains(buf.String(), "cannot be read") {
		t.Fatalf("a swap under way gave a warning: %s", buf.String())
	}
	put(certFile, certPEM)
	if c, _ := conf.GetCertificate(nil); c.Leaf.SerialNumber.Int64() != 2 {
		t.Fatalf("after the swap: certificate %d", c.Leaf.SerialNumber.Int64())
	}
	if strings.Contains(buf.String(), "cannot be read") {
		t.Fatalf("a swap gave a warning: %s", buf.String())
	}
	_, keyPEM, _ = newPairUntil(t, 3, time.Now().Add(60*24*time.Hour))
	put(keyFile, keyPEM)
	files := &tlsFiles{certFile: certFile, keyFile: keyFile, log: log}
	if err := files.read(); err == nil {
		t.Fatal("a key of another certificate was read as a pair")
	}
	conf.GetCertificate(nil)
	if strings.Contains(buf.String(), "cannot be read") {
		t.Fatalf("a warning before the grace: %s", buf.String())
	}
	files = &tlsFiles{certFile: certFile, keyFile: keyFile, log: log, grace: 0}
	files.pair, _ = conf.GetCertificate(nil)
	files.get(nil)
	files.get(nil)
	if n := strings.Count(buf.String(), "cannot be read"); n != 1 {
		t.Fatalf("a mismatch that lasts: %d warnings, want 1: %s", n, buf.String())
	}

	// A certificate that ends within two weeks, and one that has ended.
	for _, c := range []struct {
		left  time.Duration
		level string
		words string
	}{{3 * 24 * time.Hour, "level=WARN", "ends soon and was not renewed"}, {-time.Hour, "level=ERROR", "has ended, and clients refuse it"}} {
		buf.Reset()
		certPEM, keyPEM, _ := newPairUntil(t, 5, time.Now().Add(c.left))
		put(certFile, certPEM)
		put(keyFile, keyPEM)
		conf, err := tlsConfig(certFile, keyFile, log)
		if err != nil {
			t.Fatal(err)
		}
		conf.GetCertificate(nil)
		if !strings.Contains(buf.String(), c.level) || strings.Count(buf.String(), c.words) != 1 {
			t.Errorf("a certificate %s from its end: want one %s line %q, got %s", c.left, c.level, c.words, buf.String())
		}
	}
}

func TestCertificateLine(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	for notAfter, want := range map[string]string{
		"":                     "",
		"2027-06-01T10:00:00Z": "ends on 2027-06-01",
		"2027-03-04T13:00:00Z": "ends on 2027-03-04, in 3 days: renew it",
		"2027-02-28T10:00:00Z": "ENDED on 2027-02-28: clients refuse it until it is renewed",
	} {
		if got := certificateLine(notAfter, now); got != want {
			t.Errorf("certificateLine(%q) = %q, want %q", notAfter, got, want)
		}
	}
}

func TestTLSConfig(t *testing.T) {
	// Neither file: plain HTTP, and that is not an error.
	if conf, err := tlsConfig("", "", discard); conf != nil || err != nil {
		t.Fatalf("neither: %v, %v", conf, err)
	}
	certFile, keyFile, cert := selfSigned(t)
	// One without the other is a mistake, not plain HTTP.
	for _, pair := range [][2]string{{certFile, ""}, {"", keyFile}} {
		if conf, err := tlsConfig(pair[0], pair[1], discard); conf != nil || err == nil || !strings.Contains(err.Error(), "go together") {
			t.Errorf("%q and %q: %v, %v", pair[0], pair[1], conf, err)
		}
	}
	// Nor is a file that cannot be read, or the two the wrong way round.
	if conf, err := tlsConfig(filepath.Join(t.TempDir(), "none.pem"), keyFile, discard); conf != nil || err == nil {
		t.Errorf("a certificate that is not there: %v, %v", conf, err)
	}
	if conf, err := tlsConfig(keyFile, certFile, discard); conf != nil || err == nil {
		t.Errorf("the two swapped: %v, %v", conf, err)
	}

	conf, err := tlsConfig(certFile, keyFile, discard)
	if err != nil {
		t.Fatal(err)
	}
	if conf.MinVersion < tls.VersionTLS12 {
		t.Errorf("accepts TLS older than 1.2: %x", conf.MinVersion)
	}
	// A server with it is reached over HTTPS by a client that trusts the
	// certificate, and not at all over plain HTTP.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{TLSConfig: conf, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })}
	go serveOn(srv, ln)
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	trusting := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	res, err := trusting.Get("https://" + ln.Addr().String())
	if err != nil {
		t.Fatalf("over HTTPS: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "ok" {
		t.Errorf("over HTTPS: %q", body)
	}
	if res, err := http.Get("http://" + ln.Addr().String()); err == nil {
		if res.StatusCode == http.StatusOK {
			t.Error("the API answered over plain HTTP")
		}
		res.Body.Close()
	}
	// A client that does not know the certificate refuses it.
	if _, err := (&http.Client{Transport: &http.Transport{}}).Get("https://" + ln.Addr().String()); err == nil {
		t.Error("a client accepted a certificate it has no reason to trust")
	}
}

// Without a certificate the same call serves plain HTTP.
func TestServeOnWithoutACertificate(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })}
	go serveOn(srv, ln)
	defer srv.Close()
	res, err := http.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); string(body) != "ok" {
		t.Errorf("over HTTP: %q", body)
	}
}

// The stop ends the sessions first and then the API, and each step gets the
// whole grace. A hangup is a command in a sandbox: a sandbox that answers
// slowly must not take the time that Shutdown gives the requests which are
// still running.
func TestTheStopGivesTheSessionsAndTheRequestsEachTheWholeGrace(t *testing.T) {
	const grace = 200 * time.Millisecond
	// A sandbox that never answers: the hangups take the whole grace of the
	// sessions, as they do when a sandbox is wedged.
	var order []string
	var left time.Duration
	err := stopServing(grace, func(ctx context.Context) {
		order = append(order, "sessions")
		<-ctx.Done()
	}, func(ctx context.Context) error {
		order = append(order, "shutdown")
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("Shutdown was given no deadline")
		}
		left = time.Until(deadline)
		return nil
	})
	if err != nil {
		t.Fatalf("the stop gave %v", err)
	}
	if want := []string{"sessions", "shutdown"}; !slices.Equal(order, want) {
		t.Fatalf("the stop did %v, want %v", order, want)
	}
	if left <= grace/2 {
		t.Fatalf("Shutdown had %v of its %v left; the hangups spent the grace of the requests", left, grace)
	}
}

// Flag parsing stops at the first word that is not a flag. The daemon must
// not start without the flags after it: with HTTPS among them it would
// serve plain HTTP and nobody would be told.
func TestServeRefusesAWordThatIsNotAFlag(t *testing.T) {
	certFile, keyFile, _ := selfSigned(t)
	nowhere := "unix://" + filepath.Join(t.TempDir(), "no-engine.sock")
	for _, args := range [][]string{
		{"--max-sandboxes", "50", "oops", "--tls-cert", certFile, "--tls-key", keyFile},
		{"--", "--tls-cert", certFile, "--tls-key", keyFile},
		{"serve"},
	} {
		args = append([]string{"--docker-host", nowhere, "--data-dir", t.TempDir()}, args...)
		err := serve(args)
		if err == nil || !strings.Contains(err.Error(), "unexpected argument") {
			t.Errorf("serve %v: %v", args, err)
		}
	}
	// With nothing stray it gets as far as looking for the engine, which
	// is not there: the flags themselves were accepted.
	err := serve([]string{"--docker-host", nowhere, "--data-dir", t.TempDir(), "--tls-cert", certFile, "--tls-key", keyFile})
	if err == nil || strings.Contains(err.Error(), "unexpected argument") || !strings.Contains(err.Error(), "container engine") {
		t.Errorf("serve with flags only: %v", err)
	}
}
