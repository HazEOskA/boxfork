package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A body that names a field more than one time, in any case, is refused on
// every route that reads a JSON body, before anything is done: what it
// means depends on the reader. The control service refuses it with the
// same words.
func TestABodyThatNamesAFieldTwoTimesIsRefused(t *testing.T) {
	c := newServer(t, nil)
	sb := c.create(`{}`)
	ep := "/v1/sandboxes/" + sb.ID
	for _, req := range []struct{ path, body string }{
		{"/v1/sandboxes", `{"isolation":"trusted","Isolation":"container"}`},
		{"/v1/sandboxes", `{"image":"ubuntu:24.04","image":"debian:12"}`},
		{"/v1/sandboxes", `{"cpus":1,"CPUs":2}`},
		{ep + "/exec", `{"cmd":"echo first","CMD":"echo second"}`},
		{ep + "/fork", `{"count":1,"Count":2}`},
		{ep + "/snapshot", `{"metadata":{"a":"1"},"Metadata":{"b":"2"}}`},
		{"/v1/pools", `{"size":1,"Size":2}`},
		{"/v1/volumes", `{"name":"one","NAME":"two"}`},
	} {
		status, out := c.do("POST", req.path, req.body)
		if status != http.StatusBadRequest || errCode(t, out) != "invalid_request" || !strings.Contains(string(out), "more than one time") {
			t.Errorf("POST %s %s: %d %s", req.path, req.body, status, out)
		}
	}
	if n := len(c.srv.Manager.List()); n != 1 {
		t.Fatalf("%d sandboxes after the refusals", n)
	}
	if n := len(c.srv.Manager.ListSnapshots()); n != 0 {
		t.Fatalf("%d snapshots after the refusals", n)
	}
	// Names of nested objects are not the body's: two keys of metadata
	// that differ in case are two keys.
	c.want(http.StatusCreated, "POST", ep+"/snapshot", `{"metadata":{"a":"1","A":"2"}}`)
}

// The fold is the one of encoding/json: two names fold the same exactly
// when bytes.EqualFold says they are equal. A name that only looks like
// another is not folded to it.
func TestOneNameFoldsAsTheDecoderDoes(t *testing.T) {
	names := []string{"isolation", "Isolation", "ISOLATION", "iſolation", "image", "imagе", "k", "K", "K", "ß", "ẞ", "SS", "é", "É", "", "_x", "x_"}
	for _, a := range names {
		for _, b := range names {
			if got, want := foldName(a) == foldName(b), bytes.EqualFold([]byte(a), []byte(b)); got != want {
				t.Errorf("%q and %q: fold the same %v, EqualFold %v", a, b, got, want)
			}
			body, _ := json.Marshal(map[string]int{a: 1})
			two := `{` + strings.TrimSuffix(strings.TrimPrefix(string(body), "{"), "}") + `,"` + b + `":2}`
			if err := OneName([]byte(two)); (err != nil) != (a == b || bytes.EqualFold([]byte(a), []byte(b))) {
				t.Errorf("%s: %v", two, err)
			}
		}
	}
	for _, body := range []string{`[1,2]`, `"x"`, `{"a":1`, `{"a":{"b":1,"B":2}}`, `{"a":[{"b":1},{"b":2}]}`} {
		if err := OneName([]byte(body)); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
}
