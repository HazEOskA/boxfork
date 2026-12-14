package api_test

// This test holds docs/reference/openapi.json against the answers of a real
// server: the API of internal/apitest on the test engine. It makes each kind
// of call, and checks the status, the headers and the body of each answer
// against the file. A status that the file does not give for the route, a
// body that its schema refuses and a field that the file does not name all
// fail the test, and so does a status of the file that no call made happen.

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"boxfork/internal/apitest"
)

// noSuch are ids and names of objects that do not exist.
var noSuch = map[string]string{"id": "sbx_aaaaaaaaaaaaaaaa", "name": "nosuchvolume", "port": "8080"}

func TestOpenAPIFileHoldsForTheAnswersOfTheServer(t *testing.T) {
	f := loadOpenAPI(t)
	d, err := apitest.NewWith(t.TempDir(), apitest.Options{GPUs: 1})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(d.Server.Handler())
	t.Cleanup(srv.Close)
	t.Cleanup(d.Close)
	c := &caller{t: t, f: f, base: srv.URL, seen: map[string]bool{}}
	dir := t.TempDir()

	c.call("GET", "/v1/health", "/v1/health", req{noKey: true}, 200)
	c.call("GET", "/v1/info", "/v1/info", req{}, 200)
	c.call("GET", "/v1/gpus", "/v1/gpus", req{}, 200)
	c.call("GET", "/v1/tools", "/v1/tools", req{}, 200)
	c.call("POST", "/v1/tools/{name}", "/v1/tools/sandbox_list", req{json: `{}`}, 200)
	c.call("POST", "/v1/tools/{name}", "/v1/tools/no_such_tool", req{json: `{}`}, 404)

	// A sandbox with each field of a create.
	c.call("POST", "/v1/volumes", "/v1/volumes", req{json: `{"name": "data"}`}, 201)
	c.call("POST", "/v1/volumes", "/v1/volumes", req{json: `{"name": "data"}`}, 409)
	c.call("POST", "/v1/volumes", "/v1/volumes", req{json: `{"name": "Not A Name"}`}, 400)
	sb := c.call("POST", "/v1/sandboxes", "/v1/sandboxes", req{json: `{"image": "ubuntu:24.04", "cpus": 1, "memory_mb": 512, "gpu": {"count": 1},
		"timeout_seconds": 600, "env": {"A": "1"}, "metadata": {"run": "7"}, "network": true, "suspend_after_seconds": 60,
		"volumes": [{"name": "data", "path": "/data", "read_only": false}], "placement": {"zone": "a"}}`}, 201)
	id := sb["id"].(string)
	at := func(path string) string { return "/v1/sandboxes/" + id + path }
	c.call("POST", "/v1/sandboxes", "/v1/sandboxes", req{json: `{"volumes": [{"path": "/x"}]}`}, 400)
	c.call("POST", "/v1/sandboxes", "/v1/sandboxes", req{json: `{"volumes": [{"name": "data"}]}`}, 400)
	c.call("POST", "/v1/sandboxes", "/v1/sandboxes", req{json: `{"snapshot": "snap_aaaaaaaaaaaaaaaa"}`}, 404)
	c.call("DELETE", "/v1/volumes/{name}", "/v1/volumes/data", req{}, 409)
	c.call("GET", "/v1/volumes", "/v1/volumes", req{}, 200)
	c.call("GET", "/v1/gpus", "/v1/gpus", req{}, 200)
	c.call("GET", "/v1/sandboxes", "/v1/sandboxes", req{}, 200)
	c.call("GET", "/v1/sandboxes/{id}", at(""), req{}, 200)
	c.call("POST", "/v1/sandboxes/{id}/timeout", at("/timeout"), req{json: `{"timeout_seconds": 300}`}, 200)

	c.call("POST", "/v1/sandboxes/{id}/exec", at("/exec"), req{json: `{"cmd": "echo out; echo err >&2; exit 3"}`}, 200)
	c.call("POST", "/v1/sandboxes/{id}/exec", at("/exec"), req{json: `{"argv": ["sh", "-c", "read x; echo $x; exit 2"], "stdin": "in\n", "env": {"B": "2"}, "cwd": "/", "timeout_seconds": 30, "stream": true}`}, 200)
	c.call("POST", "/v1/sandboxes/{id}/exec", at("/exec"), req{json: `{"cmd": "cat", "stdin": "a", "stdin_base64": "YQ=="}`}, 400)
	c.call("POST", "/v1/sandboxes/{id}/exec", at("/exec"), req{json: `{"cmd": "true", "argv": ["true"]}`}, 400)
	c.call("POST", "/v1/sandboxes/{id}/exec", at("/exec"), req{json: `{}`}, 400)
	c.call("POST", "/v1/sandboxes/{id}/pause", at("/pause"), req{}, 200)
	c.call("POST", "/v1/sandboxes/{id}/exec", at("/exec"), req{json: `{"cmd": "true"}`}, 409)
	c.call("POST", "/v1/sandboxes/{id}/resume", at("/resume"), req{}, 200)

	file := filepath.Join(dir, "a.txt")
	c.call("PUT", "/v1/sandboxes/{id}/files", at("/files?mode=600&path="+file), req{raw: []byte("hello")}, 200)
	c.call("GET", "/v1/sandboxes/{id}/files", at("/files?path="+file), req{}, 200)
	c.call("GET", "/v1/sandboxes/{id}/files", at("/files?path="+filepath.Join(dir, "none")), req{}, 404)
	c.call("GET", "/v1/sandboxes/{id}/files/stat", at("/files/stat?path="+file), req{}, 200)
	c.call("POST", "/v1/sandboxes/{id}/files/mkdir", at("/files/mkdir"), req{json: fmt.Sprintf(`{"path": %q}`, filepath.Join(dir, "d"))}, 204)
	c.call("POST", "/v1/sandboxes/{id}/files/rename", at("/files/rename"), req{json: fmt.Sprintf(`{"from": %q, "to": %q}`, file, filepath.Join(dir, "d", "b.txt"))}, 204)
	c.call("GET", "/v1/sandboxes/{id}/files/list", at("/files/list?path="+filepath.Join(dir, "d")), req{}, 200)
	c.call("DELETE", "/v1/sandboxes/{id}/files", at("/files?path="+filepath.Join(dir, "d")), req{}, 204)

	upgrade := func(token string) http.Header {
		return http.Header{"Connection": {"Upgrade"}, "Upgrade": {token}}
	}
	c.call("POST", "/v1/sandboxes/{id}/shell", at("/shell"), req{json: `{"argv": ["true"], "tty": false, "env": {"C": "3"}, "cwd": "/"}`, header: upgrade("boxfork-shell")}, 101)
	c.call("POST", "/v1/sandboxes/{id}/shell", at("/shell"), req{json: `{"argv": ["true"], "cols": 80, "rows": 24}`, header: upgrade("boxfork-shell")}, 101)
	c.call("POST", "/v1/sandboxes/{id}/shell", at("/shell"), req{json: `{}`}, 400)
	c.call("POST", "/v1/sandboxes/{id}/ports/{port}", at("/ports/"+strconv.Itoa(listen(t))), req{header: upgrade("boxfork-port")}, 101)
	c.call("POST", "/v1/sandboxes/{id}/ports/{port}", at("/ports/1"), req{header: upgrade("boxfork-port")}, 502)
	c.call("POST", "/v1/sandboxes/{id}/ports/{port}", at("/ports/0"), req{header: upgrade("boxfork-port")}, 400)
	c.call("POST", "/v1/sandboxes/{id}/ports/{port}", at("/ports/8080"), req{}, 400)

	snap := c.call("POST", "/v1/sandboxes/{id}/snapshot", at("/snapshot"), req{json: `{"metadata": {"step": "1"}}`}, 201)
	snapID := snap["id"].(string)
	c.call("GET", "/v1/snapshots", "/v1/snapshots", req{}, 200)
	c.call("GET", "/v1/snapshots/{id}", "/v1/snapshots/"+snapID, req{}, 200)
	c.call("POST", "/v1/sandboxes/{id}/reset", at("/reset"), req{json: fmt.Sprintf(`{"snapshot": %q, "env": {"D": "4"}}`, snapID)}, 200)
	fork := c.call("POST", "/v1/sandboxes/{id}/fork", at("/fork"), req{json: `{"count": 2, "timeout_seconds": 60, "gpu": 0, "metadata": {"copy": "yes"}}`}, 201)
	from := c.call("POST", "/v1/sandboxes", "/v1/sandboxes", req{json: fmt.Sprintf(`{"snapshot": %q, "gpu": false}`, snapID)}, 201)
	c.call("DELETE", "/v1/snapshots/{id}", "/v1/snapshots/"+snapID, req{}, 409)
	c.call("DELETE", "/v1/sandboxes/{id}", "/v1/sandboxes/"+from["id"].(string), req{}, 204)
	for _, sb := range fork["sandboxes"].([]any) {
		c.call("DELETE", "/v1/sandboxes/{id}", "/v1/sandboxes/"+sb.(map[string]any)["id"].(string), req{}, 204)
	}

	pool := c.call("POST", "/v1/pools", "/v1/pools", req{json: `{"image": "python:3.12", "size": 1, "network": false, "placement": {"zone": "a"}}`}, 201)
	c.call("POST", "/v1/pools", "/v1/pools", req{json: `{"image": "python:3.12", "size": 2, "network": false}`}, 200)
	c.call("POST", "/v1/pools", "/v1/pools", req{json: `{"size": 0}`}, 400)
	poolID := pool["id"].(string)
	c.call("GET", "/v1/pools", "/v1/pools", req{}, 200)
	c.call("GET", "/v1/pools/{id}", "/v1/pools/"+poolID, req{}, 200)
	c.call("PATCH", "/v1/pools/{id}", "/v1/pools/"+poolID, req{json: `{"size": 1}`}, 200)

	// The refusals of each route, made from the file, on objects that
	// exist: a request without the API key, with a field that the route
	// does not know, without each required field, and without each
	// required query parameter.
	live := func(path string) string {
		id := id
		switch {
		case strings.HasPrefix(path, "/v1/pools/"):
			id = poolID
		case strings.HasPrefix(path, "/v1/snapshots/"):
			id = snapID
		}
		name := "data"
		if strings.HasPrefix(path, "/v1/tools/") {
			name = "sandbox_list"
		}
		return strings.NewReplacer("{id}", id, "{name}", name, "{port}", "8080").Replace(path)
	}
	for _, op := range f.operations() {
		path := live(op.path)
		base := op.minimal()
		if sec, ok := op.op["security"].([]any); !ok || len(sec) > 0 {
			r := base
			r.noKey = true
			c.call(op.method, op.path, path, r, 401)
		}
		if op.takesJSON() {
			r := base
			r.json = `{"no_such_field": 1}`
			c.call(op.method, op.path, path, r, 400)
			for _, name := range op.required() {
				r.json = op.body(name)
				c.call(op.method, op.path, path, r, 400)
			}
		}
		for _, q := range op.requiredQuery() {
			r := base
			r.query = strings.ReplaceAll(r.query, q+"=", "other=")
			c.call(op.method, op.path, path, r, 400)
		}
	}
	c.call("DELETE", "/v1/pools/{id}", "/v1/pools/"+poolID, req{}, 204)

	// The reset gave the sandbox the snapshot, so the snapshot goes after it.
	c.call("DELETE", "/v1/sandboxes/{id}", at(""), req{}, 204)
	c.call("DELETE", "/v1/snapshots/{id}", "/v1/snapshots/"+snapID, req{}, 204)
	c.call("DELETE", "/v1/volumes/{name}", "/v1/volumes/data", req{}, 204)

	// Each route that names an object, for an object that does not exist.
	for _, op := range f.operations() {
		if !slices.Contains(op.statuses(), "404") || !strings.Contains(op.path, "{") || op.path == "/v1/tools/{name}" {
			continue
		}
		path := op.path
		for name, v := range noSuch {
			path = strings.ReplaceAll(path, "{"+name+"}", v)
		}
		c.call(op.method, op.path, path, op.minimal(), 404)
	}

	for _, op := range f.operations() {
		for _, status := range op.statuses() {
			for _, mt := range op.mediaTypes(status) {
				if !c.seen[op.method+" "+op.path+" "+status+" "+mt] {
					t.Errorf("%s %s: no call got the answer %s %s, which the file gives", op.method, op.path, status, mt)
				}
			}
		}
	}
	// The loop above sends each body of a route without each of its
	// required fields. A schema in a body has its own calls: MountRequest
	// in the create above.
	t.Logf("%d calls, %d kinds of answer", c.calls, len(c.seen))
	top := map[string]bool{"MountRequest": true}
	for _, op := range f.operations() {
		top[op.bodySchema()] = true
	}
	for _, name := range f.requestSchemasWithRequired() {
		if !top[name] {
			t.Errorf("the request schema %s has required fields, and no call here sends it without them", name)
		}
	}
}

// listen puts a program on a port of this machine that the helper of a
// sandbox of the test engine reaches: that engine runs the helper here.
func listen(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

type req struct {
	json   string
	raw    []byte
	query  string
	header http.Header
	noKey  bool
}

type caller struct {
	t    *testing.T
	f    *openAPI
	base string
	// seen holds "METHOD PATH STATUS MEDIA-TYPE" of each answer.
	seen  map[string]bool
	calls int
}

// call sends a request, checks the answer against the file and wants the
// status. It gives the JSON object of the answer, where there is one.
func (c *caller) call(method, pattern, path string, r req, want int) map[string]any {
	c.t.Helper()
	var body io.Reader
	if r.json != "" {
		body = strings.NewReader(r.json)
	} else if r.raw != nil {
		body = bytes.NewReader(r.raw)
	}
	if r.query != "" {
		path += "?" + r.query
	}
	hr, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	for k, v := range r.header {
		hr.Header[k] = v
	}
	if !r.noKey {
		hr.Header.Set("Authorization", "Bearer "+apitest.Key)
	}
	resp, err := http.DefaultClient.Do(hr)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	var got []byte
	if resp.StatusCode == http.StatusSwitchingProtocols {
		// The stream after the upgrade is not a thing that the file gives.
		resp.Body.Close()
	} else {
		got, err = io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			c.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	if resp.StatusCode != want {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, got)
	}
	mt, problems := c.f.check(method, pattern, resp, got)
	for _, p := range problems {
		c.t.Errorf("%s %s, status %d: %s\n  body: %.300s", method, path, resp.StatusCode, p, got)
	}
	c.seen[method+" "+pattern+" "+strconv.Itoa(resp.StatusCode)+" "+mt] = true
	c.calls++
	var out map[string]any
	if mt == "application/json" {
		json.Unmarshal(got, &out)
	}
	return out
}

// openAPI is the file, as JSON.
type openAPI struct {
	t   *testing.T
	doc map[string]any
}

func loadOpenAPI(t *testing.T) *openAPI {
	raw, err := os.ReadFile("../../docs/reference/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	return &openAPI{t: t, doc: doc}
}

type operationOf struct {
	f            *openAPI
	method, path string
	op           map[string]any
}

func (f *openAPI) operations() []operationOf {
	var out []operationOf
	paths := f.doc["paths"].(map[string]any)
	for _, path := range sortedKeys(paths) {
		item := paths[path].(map[string]any)
		for _, m := range sortedKeys(item) {
			out = append(out, operationOf{f: f, method: strings.ToUpper(m), path: path, op: item[m].(map[string]any)})
		}
	}
	return out
}

func (f *openAPI) operation(method, path string) (operationOf, bool) {
	item, ok := f.doc["paths"].(map[string]any)[path].(map[string]any)
	if !ok {
		return operationOf{}, false
	}
	op, ok := item[strings.ToLower(method)].(map[string]any)
	return operationOf{f: f, method: method, path: path, op: op}, ok
}

// statuses are the statuses that the route names, without "default".
func (o operationOf) statuses() []string {
	var out []string
	for s := range o.op["responses"].(map[string]any) {
		if s != "default" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

func (o operationOf) response(status string) (map[string]any, bool) {
	r, ok := o.op["responses"].(map[string]any)[status].(map[string]any)
	if !ok {
		return nil, false
	}
	return o.f.resolve(r), true
}

// mediaTypes gives the types of body of an answer, or "" for none.
func (o operationOf) mediaTypes(status string) []string {
	r, _ := o.response(status)
	content, _ := r["content"].(map[string]any)
	if len(content) == 0 {
		return []string{""}
	}
	return sortedKeys(content)
}

func (o operationOf) jsonBody() map[string]any {
	rb, ok := o.op["requestBody"].(map[string]any)
	if !ok {
		return nil
	}
	mt, ok := rb["content"].(map[string]any)["application/json"].(map[string]any)
	if !ok {
		return nil
	}
	return o.f.resolve(mt["schema"].(map[string]any))
}

// takesJSON is a route whose JSON body refuses a field it does not know.
func (o operationOf) takesJSON() bool {
	s := o.jsonBody()
	return s != nil && s["additionalProperties"] == false
}

func (o operationOf) required() []string {
	s := o.jsonBody()
	if s == nil {
		return nil
	}
	var out []string
	r, _ := s["required"].([]any)
	for _, name := range r {
		out = append(out, name.(string))
	}
	return out
}

func (o operationOf) params(in string) []map[string]any {
	var out []map[string]any
	ps, _ := o.op["parameters"].([]any)
	for _, p := range ps {
		if p := p.(map[string]any); p["in"] == in {
			out = append(out, p)
		}
	}
	return out
}

func (o operationOf) requiredQuery() []string {
	var out []string
	for _, p := range o.params("query") {
		if p["required"] == true {
			out = append(out, p["name"].(string))
		}
	}
	return out
}

// minimal is a request that the route takes, besides the object it names:
// the required query, the required headers and a body.
func (o operationOf) minimal() req {
	var r req
	for _, q := range o.requiredQuery() {
		r.query += q + "=/tmp/x&"
	}
	for _, h := range o.params("header") {
		if r.header == nil {
			r.header = http.Header{}
		}
		value := "Upgrade" // the one header without an enum: a list with this token
		if enum, ok := h["schema"].(map[string]any)["enum"].([]any); ok {
			value = enum[0].(string)
		}
		r.header.Set(h["name"].(string), value)
	}
	if rb, ok := o.op["requestBody"].(map[string]any); ok {
		if _, ok := rb["content"].(map[string]any)["application/octet-stream"]; ok {
			r.raw = []byte("x")
		}
	}
	if o.required() != nil {
		r.json = o.body("")
	}
	if o.path == "/v1/sandboxes/{id}/exec" {
		r.json = `{"cmd": "true"}`
	}
	return r
}

// body is a JSON body with each required field but the one named: a string
// field gets "x" and a number gets 1.
func (o operationOf) body(without string) string {
	props := o.jsonBody()["properties"].(map[string]any)
	var b []string
	for _, name := range o.required() {
		if name == without {
			continue
		}
		value := "1"
		if o.f.resolve(props[name].(map[string]any))["type"] == "string" {
			value = `"x"`
		}
		b = append(b, fmt.Sprintf("%q: %s", name, value))
	}
	return "{" + strings.Join(b, ", ") + "}"
}

// bodySchema is the name of the schema of the JSON body of the route.
func (o operationOf) bodySchema() string {
	rb, _ := o.op["requestBody"].(map[string]any)
	content, _ := rb["content"].(map[string]any)
	mt, _ := content["application/json"].(map[string]any)
	schema, _ := mt["schema"].(map[string]any)
	ref, _ := schema["$ref"].(string)
	return strings.TrimPrefix(ref, "#/components/schemas/")
}

func (f *openAPI) requestSchemasWithRequired() []string {
	var out []string
	schemas := f.doc["components"].(map[string]any)["schemas"].(map[string]any)
	for _, name := range sortedKeys(schemas) {
		s := schemas[name].(map[string]any)
		if s["additionalProperties"] == false && s["required"] != nil {
			out = append(out, name)
		}
	}
	return out
}

// resolve follows a $ref of the file.
func (f *openAPI) resolve(node map[string]any) map[string]any {
	for {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		var at any = f.doc
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			m, ok := at.(map[string]any)
			if !ok {
				f.t.Fatalf("the reference %s goes nowhere", ref)
			}
			at = m[part]
		}
		next, ok := at.(map[string]any)
		if !ok {
			f.t.Fatalf("the reference %s goes nowhere", ref)
		}
		node = next
	}
}

// check holds one answer against the file. It gives the media type of the
// body, or "" for none, and what is wrong.
func (f *openAPI) check(method, path string, resp *http.Response, body []byte) (string, []string) {
	op, ok := f.operation(method, path)
	if !ok {
		return "", []string{fmt.Sprintf("the file has no route %s %s", method, path)}
	}
	status := strconv.Itoa(resp.StatusCode)
	r, ok := op.response(status)
	if !ok {
		return "", []string{fmt.Sprintf("the file does not give the status %s for this route", status)}
	}
	var problems []string
	headers, _ := r["headers"].(map[string]any)
	for _, name := range sortedKeys(headers) {
		h := f.resolve(headers[name].(map[string]any))
		v := resp.Header.Get(name)
		if v == "" {
			if h["required"] == true {
				problems = append(problems, "the header "+name+" is missing")
			}
			continue
		}
		var value any = v
		if f.resolve(h["schema"].(map[string]any))["type"] == "integer" {
			value = json.Number(v)
		}
		problems = append(problems, f.validate("header "+name, h["schema"].(map[string]any), value)...)
	}
	content, _ := r["content"].(map[string]any)
	if len(content) == 0 {
		if len(body) != 0 {
			problems = append(problems, "the file gives no body, and the answer has one")
		}
		return "", problems
	}
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil && resp.StatusCode != http.StatusSwitchingProtocols {
		return "", append(problems, "no type of content: "+err.Error())
	}
	media, ok := content[mt].(map[string]any)
	if !ok {
		return mt, append(problems, fmt.Sprintf("the file gives no body of type %q for this status", mt))
	}
	schema := media["schema"].(map[string]any)
	switch mt {
	case "application/json":
		v, err := decode(body)
		if err != nil {
			return mt, append(problems, "the body is not JSON: "+err.Error())
		}
		problems = append(problems, f.validate("body", schema, v)...)
		if resp.StatusCode >= 400 {
			problems = append(problems, f.checkCode(v, resp.StatusCode)...)
		}
	case "application/x-ndjson":
		sc := bufio.NewScanner(bytes.NewReader(body))
		n := 0
		for sc.Scan() {
			if len(bytes.TrimSpace(sc.Bytes())) == 0 {
				continue // the empty line of a silent command, which a reader skips
			}
			v, err := decode(sc.Bytes())
			if err != nil {
				return mt, append(problems, "a line is not JSON: "+err.Error())
			}
			problems = append(problems, f.validate(fmt.Sprintf("line %d", n), schema, v)...)
			n++
		}
		if n == 0 {
			problems = append(problems, "the stream has no line")
		}
	case "application/octet-stream":
	default:
		problems = append(problems, "the test cannot check a body of type "+mt)
	}
	return mt, problems
}

// checkCode holds the code of an error body against x-boxfork-codes.
func (f *openAPI) checkCode(v any, status int) []string {
	code, _ := v.(map[string]any)["error"].(map[string]any)["code"].(string)
	codes := f.doc["components"].(map[string]any)["schemas"].(map[string]any)["ErrorCode"].(map[string]any)["x-boxfork-codes"].(map[string]any)
	statuses, ok := codes[code].([]any)
	if !ok {
		return []string{fmt.Sprintf("the code %q is not in x-boxfork-codes", code)}
	}
	if !slices.Contains(statuses, any(json.Number(strconv.Itoa(status)))) {
		return []string{fmt.Sprintf("x-boxfork-codes gives the code %q the statuses %v, not %d", code, statuses, status)}
	}
	return nil
}

func decode(b []byte) (any, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("more than one value")
	}
	return v, nil
}

// keywords are the keywords of JSON Schema that this validator knows. A
// schema of the file with another keyword fails the test, so the file cannot
// use a rule that the test does not check.
var keywords = map[string]bool{
	"$ref": true, "type": true, "properties": true, "required": true, "additionalProperties": true, "items": true,
	"oneOf": true, "enum": true, "minimum": true, "maximum": true, "format": true, "contentEncoding": true,
	"pattern": true, "description": true, "x-boxfork-codes": true,
}

// validate holds a value against a schema of the file. It is stricter than
// JSON Schema in one way: an object of an answer may carry only the fields
// that its schema names, so that a field that the daemon sends and the file
// does not give fails the test.
func (f *openAPI) validate(at string, schema map[string]any, v any) []string {
	s := f.resolve(schema)
	var out []string
	for k := range s {
		if !keywords[k] {
			out = append(out, fmt.Sprintf("%s: the test does not know the keyword %q", at, k))
		}
	}
	if typ, ok := s["type"].(string); ok && !isType(typ, v) {
		return append(out, fmt.Sprintf("%s: %s is not of the type %s", at, short(v), typ))
	}
	if enum, ok := s["enum"].([]any); ok && !slices.Contains(enum, v) {
		out = append(out, fmt.Sprintf("%s: %s is not one of %v", at, short(v), enum))
	}
	if n, ok := v.(json.Number); ok {
		x, _ := n.Float64()
		if min, ok := s["minimum"].(json.Number); ok {
			if m, _ := min.Float64(); x < m {
				out = append(out, fmt.Sprintf("%s: %s is below %s", at, n, min))
			}
		}
		if max, ok := s["maximum"].(json.Number); ok {
			if m, _ := max.Float64(); x > m {
				out = append(out, fmt.Sprintf("%s: %s is above %s", at, n, max))
			}
		}
	}
	if str, ok := v.(string); ok {
		if s["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339Nano, str); err != nil {
				out = append(out, fmt.Sprintf("%s: %q is not a date-time", at, str))
			}
		}
		if s["contentEncoding"] == "base64" {
			if _, err := base64.StdEncoding.DecodeString(str); err != nil {
				out = append(out, fmt.Sprintf("%s: %q is not base64", at, str))
			}
		}
		if p, ok := s["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(str) {
			out = append(out, fmt.Sprintf("%s: %q does not match %s", at, str, p))
		}
	}
	if list, ok := v.([]any); ok {
		if items, ok := s["items"].(map[string]any); ok {
			for i, item := range list {
				out = append(out, f.validate(fmt.Sprintf("%s[%d]", at, i), items, item)...)
			}
		}
	}
	if m, ok := v.(map[string]any); ok {
		props, named := s["properties"].(map[string]any)
		required, _ := s["required"].([]any)
		for _, r := range required {
			if _, ok := m[r.(string)]; !ok {
				out = append(out, fmt.Sprintf("%s: the field %s is missing", at, r))
			}
		}
		for _, k := range sortedKeys(m) {
			switch p, ok := props[k].(map[string]any); {
			case ok:
				out = append(out, f.validate(at+"."+k, p, m[k])...)
			case s["additionalProperties"] == false || named && s["additionalProperties"] == nil:
				out = append(out, fmt.Sprintf("%s: the field %s is not in the file", at, k))
			default:
				if extra, ok := s["additionalProperties"].(map[string]any); ok {
					out = append(out, f.validate(at+"."+k, extra, m[k])...)
				}
			}
		}
	}
	if one, ok := s["oneOf"].([]any); ok {
		n := 0
		for _, sub := range one {
			if len(f.validate(at, sub.(map[string]any), v)) == 0 {
				n++
			}
		}
		if n != 1 {
			out = append(out, fmt.Sprintf("%s: %s matches %d schemas of oneOf, not one", at, short(v), n))
		}
	}
	return out
}

func isType(typ string, v any) bool {
	switch typ {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "number":
		_, ok := v.(json.Number)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		return ok && !strings.ContainsAny(string(n), ".eE")
	}
	return false
}

func short(v any) string {
	b, _ := json.Marshal(v)
	if len(b) > 80 {
		return string(b[:80]) + "..."
	}
	return string(b)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
