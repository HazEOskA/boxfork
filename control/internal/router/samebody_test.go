package router_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"boxfork/internal/apitest"
)

// A body means the same to a daemon and to the control service in front of
// it. encoding/json matches the name of a field in any case and keeps the
// last value. The control service reads a body into a map, which keeps the
// names apart, and writes it out again in another order: the daemon behind
// it then took another value than the control service read, and than the
// daemon takes from the same body sent to it. A body that names a field two
// times is refused by both, with the same answer, and nothing is made.
func TestABodyGetsTheSameAnswerFromADaemonAndThroughTheControlService(t *testing.T) {
	ctl := startControl(t, t.TempDir(), "", options{})
	d, err := apitest.NewWith(t.TempDir(), apitest.Options{AllowTrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	joinAgain(t, d, ctl.addr, "a", "tok-a", nil)
	ctl.waitJoined(t, "a")
	direct := d.Server.Handler()

	for _, c := range []struct{ path, body string }{
		// The case of the review: gvisor at the daemon, trusted through
		// the control service.
		{"/v1/sandboxes", `{"isolation":"trusted","Isolation":"gvisor"}`},
		{"/v1/sandboxes", `{"Isolation":"gvisor","isolation":"trusted"}`},
		// The long s folds to s, as encoding/json folds it.
		{"/v1/sandboxes", `{"isolation":"gvisor","iſolation":"trusted"}`},
		{"/v1/sandboxes", `{"isolation":"trusted","isolation":"gvisor"}`},
		// A field that the control service does not read.
		{"/v1/sandboxes", `{"image":"ubuntu:24.04","IMAGE":"debian:12"}`},
		{"/v1/pools", `{"size":1,"isolation":"trusted","ISOLATION":"gvisor"}`},
		{"/v1/volumes", `{"name":"one","Name":"two"}`},
	} {
		req := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer "+apitest.Key)
		rec := httptest.NewRecorder()
		direct.ServeHTTP(rec, req)
		var at map[string]any
		json.Unmarshal(rec.Body.Bytes(), &at)

		status, through := ctl.do(t, "POST", c.path, json.RawMessage(c.body))
		if rec.Code != status || errCode(at) != errCode(through) || errMessage(at) != errMessage(through) || at["isolation"] != through["isolation"] {
			t.Errorf("%s %s: %d %v at the daemon, %d %v through the control service", c.path, c.body, rec.Code, at, status, through)
			continue
		}
		if status != http.StatusBadRequest || errCode(at) != "invalid_request" || !strings.Contains(rec.Body.String(), "more than one time") {
			t.Errorf("%s %s: %d %s", c.path, c.body, rec.Code, rec.Body)
		}
	}
	if n := len(d.Manager.List()); n != 0 {
		t.Fatalf("%d sandboxes were made", n)
	}
	if n := len(d.Engine.Containers()); n != 0 {
		t.Fatalf("%d containers were made", n)
	}
}

func errMessage(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}
