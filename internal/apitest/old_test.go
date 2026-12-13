package apitest_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"boxfork/internal/apitest"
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
