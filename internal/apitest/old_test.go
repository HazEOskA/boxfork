package apitest_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"boxfork/internal/apitest"
	"boxfork/internal/sandbox"
)

// What the test server of the tag v0.4.1 answered, recorded from it. The
// stand-in must give the same, so that a test against it is a test against
// that release.
const refusal041 = `{"text":"Invalid arguments: unknown field \"metadata\"","is_error":true,"code":"invalid_request"}` + "\n"

func TestLike041AnswersAs041Did(t *testing.T) {
	d, err := apitest.New(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(apitest.Like041(d.Server.Handler()))
	defer ts.Close()
	do := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+apitest.Key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	for _, tool := range []string{"sandbox_create", "sandbox_snapshot", "sandbox_fork"} {
		if status, body := do("POST", "/v1/tools/"+tool, `{"sandbox_id":"sbx_1","metadata":{"boxfork.session":"x"}}`); status != 200 || body != refusal041 {
			t.Errorf("%s with metadata: %d %s", tool, status, body)
		}
	}
	if status, body := do("GET", "/v1/tools", ""); status != 200 || strings.Contains(body, "takes_metadata") || !strings.Contains(body, `"session_sandbox"`) {
		t.Errorf("the list of tools: %d %s", status, body)
	}
	if status, body := do("POST", "/v1/tools/sandbox_create", `{}`); status != 200 || !strings.Contains(body, "Created sandbox") {
		t.Errorf("a create without metadata: %d %s", status, body)
	}
}

// What the test server of the tag v0.4.1 answered to a request that names
// isolation, recorded from it: that release has no isolation of one
// sandbox, and its decoders refuse a field they do not know.
const (
	toolIsolation041 = `{"text":"Invalid arguments: unknown field \"isolation\"","is_error":true,"code":"invalid_request"}` + "\n"
	bodyIsolation041 = `{"error":{"code":"invalid_request","message":"invalid JSON body: unknown field \"isolation\""}}` + "\n"
)

// A client of this build that asks a daemon of 0.4.1 for a trusted sandbox
// is refused, in the words of that release, also where the daemon behind
// the stand-in permits trusted sandboxes. The tool list and the info do
// not offer the level. No sandbox of any level is made.
func TestLike041KnowsNoIsolation(t *testing.T) {
	d, err := apitest.NewWith(t.TempDir(), apitest.Options{AllowTrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(apitest.Like041(d.Server.Handler()))
	defer ts.Close()
	do := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+apitest.Key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	sb, err := d.Manager.Create(context.Background(), sandbox.CreateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, body string
		status     int
		want       string
	}{
		{"/v1/sandboxes", `{"isolation":"trusted"}`, 400, bodyIsolation041},
		{"/v1/sandboxes", `{"image":"ubuntu:24.04","Isolation":"trusted"}`, 400, strings.Replace(bodyIsolation041, `\"isolation\"`, `\"Isolation\"`, 1)},
		{"/v1/pools", `{"size":1,"isolation":"trusted"}`, 400, bodyIsolation041},
		{"/v1/sandboxes/" + sb.ID + "/fork", `{"isolation":"trusted"}`, 400, bodyIsolation041},
		{"/v1/tools/sandbox_create", `{"isolation":"trusted"}`, 200, toolIsolation041},
		{"/v1/tools/sandbox_create", `{"metadata":{"a":"b"},"isolation":"trusted"}`, 200, toolIsolation041},
		{"/v1/tools/sandbox_fork", `{"sandbox_id":"` + sb.ID + `","isolation":"trusted"}`, 200, toolIsolation041},
	} {
		if status, body := do("POST", c.path, c.body); status != c.status || body != c.want {
			t.Errorf("POST %s %s: %d %s", c.path, c.body, status, body)
		}
	}
	if status, body := do("GET", "/v1/tools", ""); status != 200 || strings.Contains(body, `"isolation"`) {
		t.Errorf("the list of tools offers the level: %d %s", status, body)
	}
	if status, body := do("GET", "/v1/info", ""); status != 200 || strings.Contains(body, "allow_trusted") {
		t.Errorf("the info: %d %s", status, body)
	}
	if list := d.Manager.List(); len(list) != 1 || list[0].ID != sb.ID {
		t.Fatalf("sandboxes after the refusals: %+v", list)
	}
	if pools := d.Manager.ListPools(); len(pools) != 0 {
		t.Fatalf("pools after the refusals: %+v", pools)
	}
}
