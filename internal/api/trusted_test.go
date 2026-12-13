package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"boxfork/internal/engine/enginetest"
	"boxfork/internal/sandbox"
)

// gvisorServer is a daemon on a machine with gVisor, with or without
// --allow-trusted.
func gvisorServer(t *testing.T, allow bool) *client {
	t.Helper()
	eng := enginetest.New("ubuntu:24.04")
	eng.Runtimes = []string{"runc", "runsc"}
	mgr, err := sandbox.New(context.Background(), sandbox.Config{
		Engine: eng, Helper: func(string) ([]byte, error) { return []byte("helper"), nil },
		StatePath: filepath.Join(t.TempDir(), "state.json"),
		Isolation: sandbox.IsolationGVisor, Runtime: sandbox.RuntimeGVisor, AllowTrusted: allow,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Manager: mgr, Key: testKey, Info: Info{Version: "test", Isolation: sandbox.IsolationGVisor, AllowTrusted: allow}}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return &client{t: t, base: ts.URL, key: testKey, eng: eng, srv: s}
}

// runtimes are the runtimes of the containers the engine has.
func runtimes(c *client) []string {
	var out []string
	for _, ct := range c.eng.Containers() {
		out = append(out, ct.Spec.Runtime)
	}
	return out
}

// Without --allow-trusted every route that makes a sandbox refuses the
// level with 403 and a message that names the flag, and makes nothing.
func TestWithoutTheFlagEveryRouteRefusesATrustedSandbox(t *testing.T) {
	c := gvisorServer(t, false)
	refused := func(what, method, path string, req any) {
		t.Helper()
		status, body := c.do(method, path, req)
		if status != http.StatusForbidden || errCode(t, body) != "not_permitted" || !strings.Contains(string(body), "--allow-trusted") {
			t.Fatalf("%s: %d %s", what, status, body)
		}
	}
	refused("create", "POST", "/v1/sandboxes", map[string]any{"isolation": "trusted"})
	refused("pool", "POST", "/v1/pools", map[string]any{"isolation": "trusted", "size": 1})
	sb := c.create(map[string]any{})
	refused("fork", "POST", "/v1/sandboxes/"+sb.ID+"/fork", map[string]any{"isolation": "trusted"})
	// A model through the tools is refused the same way.
	var res struct {
		IsError bool   `json:"is_error"`
		Code    string `json:"code"`
		Text    string `json:"text"`
	}
	if err := json.Unmarshal(c.want(http.StatusOK, "POST", "/v1/tools/sandbox_create", map[string]any{"isolation": "trusted"}), &res); err != nil {
		t.Fatal(err)
	}
	if !res.IsError || res.Code != "not_permitted" || !strings.Contains(res.Text, "--allow-trusted") {
		t.Fatalf("the tool: %+v", res)
	}
	var info Info
	json.Unmarshal(c.want(http.StatusOK, "GET", "/v1/info", nil), &info)
	if info.AllowTrusted {
		t.Fatal("info says that trusted sandboxes are permitted")
	}
	for _, rt := range runtimes(c) {
		if rt != sandbox.RuntimeGVisor {
			t.Fatalf("a container without gVisor was made: %v", runtimes(c))
		}
	}
}

// With --allow-trusted a request gets a trusted sandbox, and every read of
// it says what it is.
func TestWithTheFlagATrustedSandboxIsMadeAndShownAsOne(t *testing.T) {
	c := gvisorServer(t, true)
	sb := c.create(map[string]any{"isolation": "trusted"})
	other := c.create(map[string]any{})
	if sb.Isolation != sandbox.IsolationTrusted || other.Isolation != sandbox.IsolationGVisor {
		t.Fatalf("created: %q and %q", sb.Isolation, other.Isolation)
	}
	var got sandbox.Sandbox
	json.Unmarshal(c.want(http.StatusOK, "GET", "/v1/sandboxes/"+sb.ID, nil), &got)
	if got.Isolation != sandbox.IsolationTrusted {
		t.Fatalf("get: %q", got.Isolation)
	}
	var list struct{ Sandboxes []sandbox.Sandbox }
	json.Unmarshal(c.want(http.StatusOK, "GET", "/v1/sandboxes", nil), &list)
	levels := map[string]string{}
	for _, s := range list.Sandboxes {
		levels[s.ID] = s.Isolation
	}
	if levels[sb.ID] != sandbox.IsolationTrusted || levels[other.ID] != sandbox.IsolationGVisor {
		t.Fatalf("list: %v", levels)
	}
	var fork sandbox.Fork
	json.Unmarshal(c.want(http.StatusCreated, "POST", "/v1/sandboxes/"+sb.ID+"/fork", map[string]any{}), &fork)
	if fork.Sandboxes[0].Isolation != sandbox.IsolationTrusted {
		t.Fatalf("a copy: %q", fork.Sandboxes[0].Isolation)
	}
	json.Unmarshal(c.want(http.StatusCreated, "POST", "/v1/sandboxes/"+sb.ID+"/fork", map[string]any{"isolation": "gvisor"}), &fork)
	if fork.Sandboxes[0].Isolation != sandbox.IsolationGVisor {
		t.Fatalf("a copy under gVisor: %q", fork.Sandboxes[0].Isolation)
	}
	var pool sandbox.Pool
	json.Unmarshal(c.want(http.StatusCreated, "POST", "/v1/pools", map[string]any{"isolation": "trusted", "size": 1}), &pool)
	if pool.Isolation != sandbox.IsolationTrusted {
		t.Fatalf("pool: %+v", pool)
	}
	var info Info
	json.Unmarshal(c.want(http.StatusOK, "GET", "/v1/info", nil), &info)
	if !info.AllowTrusted {
		t.Fatal("info does not say that trusted sandboxes are permitted")
	}
	// What ran under gVisor cannot become trusted, and a level that is not
	// one is the caller's mistake.
	if status, body := c.do("POST", "/v1/sandboxes/"+other.ID+"/fork", map[string]any{"isolation": "trusted"}); status != http.StatusBadRequest || errCode(t, body) != "invalid_request" {
		t.Fatalf("a trusted fork of a gVisor sandbox: %d %s", status, body)
	}
	if status, body := c.do("POST", "/v1/sandboxes", map[string]any{"isolation": "runc"}); status != http.StatusBadRequest || errCode(t, body) != "invalid_request" {
		t.Fatalf("an unknown level: %d %s", status, body)
	}
}
