// Command boxfork-testserver serves the daemon's real API on an in-memory
// engine, for testing SDKs and other clients without a container engine. It
// prints one line of JSON with its address and key, and stops when its
// standard input is closed. With --join it also joins a control service, as
// boxfork serve does. With --tls-cert and --tls-key it serves HTTPS exactly
// as the daemon does, so that a client's TLS is tested against the TLS of
// the daemon and not against a stand-in. With --like-0.4.1 it answers as a
// daemon of release 0.4.1 did: its tools take no metadata, and no route
// takes isolation. That is for the tests of a client of this build against
// an older daemon.
//
// Its sandboxes are NOT isolated: commands run as ordinary processes of this
// machine. Never point anything but a test at it.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"

	"boxfork/internal/apitest"
	"boxfork/internal/join"
)

func main() {
	gpus := flag.Int("gpus", 1, "how many pretend GPUs the host has")
	tlsCert := flag.String("tls-cert", "", "certificate file (PEM) to serve the API over HTTPS; needs --tls-key")
	tlsKey := flag.String("tls-key", "", "private key file (PEM) for --tls-cert")
	allowTrusted := flag.Bool("allow-trusted", false, "permit trusted sandboxes, as the daemon's flag of that name does")
	like041 := flag.Bool("like-0.4.1", false, "answer as a daemon of 0.4.1 does: the tools take no metadata, and no route takes isolation")
	beat := flag.Duration("stream-beat", 0, "the longest time that the stream of a command goes without a line (default: the daemon's)")
	joinFlags := join.AddFlags(flag.CommandLine)
	flag.Parse()
	joinConf, err := joinFlags.Config("test")
	if err != nil {
		fail(err)
	}
	dir, err := os.MkdirTemp("", "boxfork-testserver-")
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(dir)
	d, err := apitest.NewWith(dir, apitest.Options{GPUs: *gpus, AllowTrusted: *allowTrusted})
	if err != nil {
		fail(err)
	}
	d.Server.StreamBeat = *beat
	tlsConf, err := tlsConfig(*tlsCert, *tlsKey)
	if err != nil {
		fail(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fail(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	// Pools are filled in the background, as in the daemon itself.
	go d.Manager.WatchPools(ctx)
	scheme := "http://"
	handler := d.Server.Handler()
	if *like041 {
		handler = apitest.Like041(handler)
	}
	if tlsConf == nil {
		go http.Serve(ln, handler)
	} else {
		scheme = "https://"
		srv := &http.Server{Handler: handler, TLSConfig: tlsConf}
		go srv.ServeTLS(ln, "", "")
	}
	joined := make(chan struct{})
	if joinConf != nil {
		joinConf.Log = slog.New(slog.NewTextHandler(os.Stderr, nil))
		if d.GPUs != nil {
			joinConf.GPUs = func(ctx context.Context) []join.GPU { return join.GPUs(d.GPUs.Status(ctx)) }
		}
		go func() {
			defer close(joined)
			if err := join.Serve(ctx, *joinConf, d.Server.TrustedHandler()); err != nil {
				joinConf.Log.Error("the join to the control service stopped", "error", err)
			}
		}()
	} else {
		close(joined)
	}
	json.NewEncoder(os.Stdout).Encode(map[string]string{"url": scheme + ln.Addr().String(), "key": apitest.Key, "dir": dir})
	io.Copy(io.Discard, os.Stdin)
	stop()
	<-joined
}

// tlsConfig reads the certificate the API is served with, as the daemon's
// own tlsConfig does: both files or neither, and TLS 1.2 at the least.
func tlsConfig(certFile, keyFile string) (*tls.Config, error) {
	if certFile == "" && keyFile == "" {
		return nil, nil
	}
	if certFile == "" || keyFile == "" {
		return nil, errors.New("--tls-cert and --tls-key go together: give both, or neither for plain HTTP")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("reading the TLS certificate: %w", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "boxfork-testserver:", err)
	os.Exit(1)
}
