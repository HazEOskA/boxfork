package kubeengine

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"boxfork/internal/api"
	"boxfork/internal/engine"
	"boxfork/internal/sandbox"
)

// The API service on Kubernetes refuses a reset, with words that say so,
// before it touches the sandbox: a reset is built for a daemon only.
func TestTheAPIOnKubernetesRefusesAReset(t *testing.T) {
	ts := apiOnKubernetes(t)
	resp, raw, body := post(t, ts, "/v1/sandboxes/sbx_any/reset", `{"snapshot": "snap_any"}`)
	if resp.StatusCode != http.StatusNotImplemented || body.Error.Code != "unsupported" || !strings.Contains(body.Error.Message, "Kubernetes") {
		t.Fatalf("a reset on Kubernetes gave %d %s", resp.StatusCode, raw)
	}
}

// The API service on Kubernetes has no trusted level: it refuses one as
// unsupported, with the reason, and not as a level that a flag would
// permit. The engine says so, so no setting of the service can forget it.
func TestTheAPIOnKubernetesHasNoTrustedLevel(t *testing.T) {
	ts := apiOnKubernetes(t)
	resp, raw, body := post(t, ts, "/v1/sandboxes", `{"isolation": "trusted"}`)
	if resp.StatusCode != http.StatusNotImplemented || body.Error.Code != "unsupported" || !strings.Contains(body.Error.Message, "Kubernetes") {
		t.Fatalf("a trusted sandbox on Kubernetes gave %d %s", resp.StatusCode, raw)
	}
}

// A snapshot here is a SandboxSnapshot with an image in a registry, and the
// engine makes no second name for one. It says so as unsupported, and the
// daemon then wakes a suspended sandbox for its snapshot, as before.
func TestTheEngineOfKubernetesGivesNoSecondNameToSavedFiles(t *testing.T) {
	b := newBed(t, nil)
	if err := b.e.Tag(ctx, "boxfork-snapshot:disk", "boxfork-snapshot:copy"); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("a second name on Kubernetes: %v", err)
	}
}

// A sandbox on a version of Kubernetes before 1.30 has no interactive
// terminal: its API server does not take the exec over a WebSocket. The
// engine says so, in words for the client, with an error the API answers as
// "unsupported". A cluster of 1.30 or later holds sessions (session.go).
func TestAnInteractiveTerminalOnAnOlderKubernetesIsRefused(t *testing.T) {
	b := newBed(t, nil)
	b.e.cfg.ServerVersion = "v1.29.9"
	// The manager asks this first, before it touches the sandbox.
	var no engine.NoSessions = b.e
	if why := no.NoSessions(); why == "" {
		t.Fatal("the engine says it holds sessions")
	}
	_, err := b.e.ExecTTY(ctx, "sbx_any", engine.ExecSpec{Argv: []string{"/bin/bash"}}, 80, 24)
	if !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("ExecTTY gave %v, want an error that wraps ErrUnsupported", err)
	}
	for _, want := range []string{"terminal", "Kubernetes", "exec", "1.30", "v1.29.9"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the reason %q does not hold %q", err, want)
		}
	}
}

// apiOnKubernetes serves the daemon's API on the engine of Kubernetes.
func apiOnKubernetes(t *testing.T) *httptest.Server {
	t.Helper()
	b := newBed(t, nil)
	mgr, err := sandbox.New(ctx, sandbox.Config{
		Engine:    b.e,
		Helper:    func(string) ([]byte, error) { return []byte("helper"), nil },
		StatePath: filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer((&api.Server{Manager: mgr, Key: "k"}).Handler())
	t.Cleanup(ts.Close)
	return ts
}

// post sends one request with the API key and reads the error body.
func post(t *testing.T, ts *httptest.Server, path, body string) (*http.Response, []byte, struct {
	Error struct{ Code, Message string }
}) {
	t.Helper()
	var out struct {
		Error struct{ Code, Message string }
	}
	req, _ := http.NewRequest("POST", ts.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer k")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	json.Unmarshal(raw, &out)
	return resp, raw, out
}
