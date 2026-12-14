package api

// The OpenAPI file of the API, docs/reference/openapi.json, comes from this
// test. It reads the routes from endpoints(), the type of each JSON request
// from the handler's call of decode, the fields from the Go types, and the
// error codes from the calls of WriteError. The table operations adds what the
// code does not hold in a form that a program reads: the words for a person,
// the query parameters, and the type of each answer. The test in
// openapi_answers_test.go holds that part against the answers of a real
// server.
//
// The test fails when the file is not what the code gives. Run
//
//	go test ./internal/api -run TestOpenAPIFile -update
//
// to write the file again, and read the change in git before you commit it.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"boxfork/internal/gpu"
	"boxfork/internal/sandbox"
	"boxfork/internal/tools"
)

var updateOpenAPI = flag.Bool("update", false, "write docs/reference/openapi.json from the code")

const (
	openAPIFile  = "../../docs/reference/openapi.json"
	referenceURL = "https://boxfork.dev/reference/http-api/"
)

// The answers that a handler builds as a map, as types that the file can
// name.
type (
	healthAnswer struct {
		Status string `json:"status"`
	}
	sandboxList struct {
		Sandboxes []sandbox.Sandbox `json:"sandboxes"`
	}
	snapshotList struct {
		Snapshots []sandbox.Snapshot `json:"snapshots"`
	}
	poolList struct {
		Pools []sandbox.Pool `json:"pools"`
	}
	volumeList struct {
		Volumes []sandbox.Volume `json:"volumes"`
	}
	gpuList struct {
		GPUs []gpu.Status `json:"gpus"`
	}
	toolList struct {
		Tools []tools.Tool `json:"tools"`
	}
	entryList struct {
		Entries []entry `json:"entries"`
	}
	fileWritten struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
)

// requestTypes are the types that a handler decodes a JSON body into, by
// the name that the handler's code gives.
var requestTypes = []any{
	createBody{}, execBody{}, shellBody{}, portBody{}, timeoutBody{}, snapshotBody{},
	forkBody{}, resetBody{}, poolBody{}, resizeBody{}, volumeBody{}, mkdirBody{}, renameBody{},
}

// The name of the schema of each struct in the file. A request and an answer
// that share a Go type get two schemas: a request refuses a field that it does
// not know, and an answer can get a new field from a later daemon.
var (
	answerSchemas = map[reflect.Type]string{
		reflect.TypeFor[healthAnswer]():     "Health",
		reflect.TypeFor[Info]():             "Info",
		reflect.TypeFor[KernelInfo]():       "KernelInfo",
		reflect.TypeFor[sandbox.Sandbox]():  "Sandbox",
		reflect.TypeFor[sandboxList]():      "SandboxList",
		reflect.TypeFor[gpu.Device]():       "GPUDevice",
		reflect.TypeFor[gpu.Status]():       "GPUStatus",
		reflect.TypeFor[gpuList]():          "GPUList",
		reflect.TypeFor[sandbox.Mount]():    "Mount",
		reflect.TypeFor[sandbox.Result]():   "ExecResult",
		reflect.TypeFor[event]():            "ExecEvent",
		reflect.TypeFor[sandbox.Snapshot](): "Snapshot",
		reflect.TypeFor[snapshotList]():     "SnapshotList",
		reflect.TypeFor[sandbox.Fork]():     "Fork",
		reflect.TypeFor[sandbox.Pool]():     "Pool",
		reflect.TypeFor[poolList]():         "PoolList",
		reflect.TypeFor[sandbox.Volume]():   "Volume",
		reflect.TypeFor[volumeList]():       "VolumeList",
		reflect.TypeFor[entry]():            "FileEntry",
		reflect.TypeFor[entryList]():        "FileEntryList",
		reflect.TypeFor[fileWritten]():      "FileWritten",
		reflect.TypeFor[tools.Tool]():       "Tool",
		reflect.TypeFor[toolList]():         "ToolList",
		reflect.TypeFor[tools.Result]():     "ToolResult",
	}
	requestSchemas = map[reflect.Type]string{
		reflect.TypeFor[createBody]():    "CreateSandboxRequest",
		reflect.TypeFor[execBody]():      "ExecRequest",
		reflect.TypeFor[shellBody]():     "ShellRequest",
		reflect.TypeFor[portBody]():      "PortRequest",
		reflect.TypeFor[timeoutBody]():   "TimeoutRequest",
		reflect.TypeFor[snapshotBody]():  "SnapshotRequest",
		reflect.TypeFor[forkBody]():      "ForkRequest",
		reflect.TypeFor[resetBody]():     "ResetRequest",
		reflect.TypeFor[poolBody]():      "PoolRequest",
		reflect.TypeFor[resizeBody]():    "ResizePoolRequest",
		reflect.TypeFor[volumeBody]():    "VolumeRequest",
		reflect.TypeFor[mkdirBody]():     "MkdirRequest",
		reflect.TypeFor[renameBody]():    "RenameRequest",
		reflect.TypeFor[sandbox.Mount](): "MountRequest",
		reflect.TypeFor[gpu.Request]():   "GPURequest",
	}
	// requiredFields are the fields of a request that the daemon refuses to
	// be without. Nothing in a Go type says it, so the test of the answers
	// sends each request without each of these fields and wants 400.
	requiredFields = map[reflect.Type][]string{
		reflect.TypeFor[timeoutBody]():   {"timeout_seconds"},
		reflect.TypeFor[resetBody]():     {"snapshot"},
		reflect.TypeFor[poolBody]():      {"size"},
		reflect.TypeFor[resizeBody]():    {"size"},
		reflect.TypeFor[volumeBody]():    {"name"},
		reflect.TypeFor[mkdirBody]():     {"path"},
		reflect.TypeFor[renameBody]():    {"from", "to"},
		reflect.TypeFor[sandbox.Mount](): {"name", "path"},
	}
)

// schemaNotes are rules of a request that no field of its type says. The
// test of the answers sends a request that breaks each rule.
var schemaNotes = map[string]string{
	"ExecRequest": "Give exactly one of cmd and argv. Give stdin or stdin_base64, not both.",
}

// operation is what the file says of a route beyond what the code gives.
type operation struct {
	id, tag, summary string
	// body is the request body of a route that does not decode JSON:
	// "binary" or "tool".
	body    string
	query   []queryParam
	header  []queryParam
	answers []answer
	// errors are the error statuses that the route gives, besides 401 for
	// a route that needs the API key and 400 for a route that reads a JSON
	// body or a required query parameter. The test of the answers makes
	// each one happen.
	errors []int
	// upgrade is the Upgrade token of a route whose answer is the upgrade of
	// the connection.
	upgrade string
}

type queryParam struct {
	name, description string
	required          bool
}

type answer struct {
	status int
	desc   string
	// json is a value of the type of the JSON answer; nil is an answer
	// without a body, or a body that is not JSON.
	json any
	// stream is the type of each line of a stream of JSON lines.
	stream any
	binary bool
}

var pathQuery = queryParam{name: "path", required: true, description: "The absolute path in the sandbox."}

// withinQuery is the directory that a read or a listing stays within: the
// helper then follows no symbolic link at that directory or below it.
var withinQuery = queryParam{name: "within", description: "A directory at the path or above it. The helper then follows no symbolic link at that directory or below it, so a name that became a link brings nothing from outside it."}

var operations = map[string]operation{
	"GET /v1/health": {id: "health", tag: "Info", summary: "Tell if the daemon answers.",
		answers: []answer{{status: 200, desc: "The daemon answers.", json: healthAnswer{}}}},
	"GET /v1/info": {id: "getInfo", tag: "Info", summary: "Describe the daemon.",
		answers: []answer{{status: 200, desc: "The daemon.", json: Info{}}}},
	"GET /v1/gpus": {id: "listGPUs", tag: "GPU", summary: "List the GPUs of the host.",
		answers: []answer{{status: 200, desc: "The GPUs, and the sandbox that holds each.", json: gpuList{}}}},
	"POST /v1/sandboxes": {id: "createSandbox", tag: "Sandboxes", summary: "Create a sandbox.",
		answers: []answer{{status: 201, desc: "The sandbox runs.", json: sandbox.Sandbox{}}}, errors: []int{400, 404}},
	"GET /v1/sandboxes": {id: "listSandboxes", tag: "Sandboxes", summary: "List the sandboxes.",
		answers: []answer{{status: 200, desc: "The sandboxes.", json: sandboxList{}}}},
	"GET /v1/sandboxes/{id}": {id: "getSandbox", tag: "Sandboxes", summary: "Get one sandbox.",
		answers: []answer{{status: 200, desc: "The sandbox.", json: sandbox.Sandbox{}}}, errors: []int{404}},
	"DELETE /v1/sandboxes/{id}": {id: "killSandbox", tag: "Sandboxes", summary: "Kill a sandbox.",
		answers: []answer{{status: 204, desc: "The sandbox is gone."}}, errors: []int{404}},
	"POST /v1/sandboxes/{id}/pause": {id: "pauseSandbox", tag: "Sandboxes", summary: "Pause a sandbox.",
		answers: []answer{{status: 200, desc: "The sandbox is paused.", json: sandbox.Sandbox{}}}, errors: []int{404}},
	"POST /v1/sandboxes/{id}/resume": {id: "resumeSandbox", tag: "Sandboxes", summary: "Resume a sandbox.",
		answers: []answer{{status: 200, desc: "The sandbox runs.", json: sandbox.Sandbox{}}}, errors: []int{404}},
	"POST /v1/sandboxes/{id}/timeout": {id: "setSandboxTimeout", tag: "Sandboxes", summary: "Set a new timeout.",
		answers: []answer{{status: 200, desc: "The sandbox with its new timeout.", json: sandbox.Sandbox{}}}, errors: []int{400, 404}},
	"POST /v1/sandboxes/{id}/exec": {id: "exec", tag: "Commands", summary: "Run a command.",
		header: []queryParam{{name: BeatHeader, description: "With \"stream\": true, ask for an empty line after each 15 seconds without an event, which a proxy takes as traffic. Any value asks. The answer then has the header too, with the seconds of the beat."}},
		answers: []answer{{status: 200, desc: "The command ended. With \"stream\": true, the body is one ExecEvent for each line, as the command runs. With the header X-Boxfork-Beat, a line can also be empty.",
			json: sandbox.Result{}, stream: event{}}}, errors: []int{400, 404, 409}},
	"POST /v1/sandboxes/{id}/shell": {id: "openShell", tag: "Terminals", summary: "Open a terminal in a sandbox.", upgrade: ShellUpgrade,
		answers: []answer{{status: 101, desc: "The connection is now the terminal session. It carries frames in the two directions. OpenAPI cannot describe this stream: " + referenceURL + "#the-frames gives the frames."}},
		errors:  []int{400, 404}},
	"POST /v1/sandboxes/{id}/ports/{port}": {id: "openPort", tag: "Ports", summary: "Open a connection to a port of a sandbox.", upgrade: PortUpgrade,
		answers: []answer{{status: 101, desc: "The connection now carries the bytes of the port in the two directions. OpenAPI cannot describe this stream: " + referenceURL + "#what-the-connection-carries gives it."}},
		errors:  []int{400, 404, 502}},
	"POST /v1/sandboxes/{id}/snapshot": {id: "createSnapshot", tag: "Snapshots", summary: "Create a snapshot.",
		answers: []answer{{status: 201, desc: "The snapshot.", json: sandbox.Snapshot{}}}, errors: []int{404}},
	"POST /v1/sandboxes/{id}/fork": {id: "forkSandbox", tag: "Snapshots", summary: "Fork a sandbox.",
		answers: []answer{{status: 201, desc: "The snapshot of the fork and the new sandboxes.", json: sandbox.Fork{}}}, errors: []int{400, 404}},
	"POST /v1/sandboxes/{id}/reset": {id: "resetSandbox", tag: "Snapshots", summary: "Put a sandbox back to the files of a snapshot.",
		answers: []answer{{status: 200, desc: "The sandbox, with the files of the snapshot.", json: sandbox.Sandbox{}}}, errors: []int{400, 404}},
	"GET /v1/snapshots": {id: "listSnapshots", tag: "Snapshots", summary: "List the snapshots.",
		answers: []answer{{status: 200, desc: "The snapshots.", json: snapshotList{}}}},
	"GET /v1/snapshots/{id}": {id: "getSnapshot", tag: "Snapshots", summary: "Get one snapshot.",
		answers: []answer{{status: 200, desc: "The snapshot.", json: sandbox.Snapshot{}}}, errors: []int{404}},
	"DELETE /v1/snapshots/{id}": {id: "deleteSnapshot", tag: "Snapshots", summary: "Delete a snapshot.",
		answers: []answer{{status: 204, desc: "The snapshot is gone."}}, errors: []int{404, 409}},
	"POST /v1/volumes": {id: "createVolume", tag: "Volumes", summary: "Create a volume.",
		answers: []answer{{status: 201, desc: "The volume.", json: sandbox.Volume{}}}, errors: []int{400, 409}},
	"GET /v1/volumes": {id: "listVolumes", tag: "Volumes", summary: "List the volumes.",
		answers: []answer{{status: 200, desc: "The volumes.", json: volumeList{}}}},
	"DELETE /v1/volumes/{name}": {id: "deleteVolume", tag: "Volumes", summary: "Delete a volume.",
		answers: []answer{{status: 204, desc: "The volume is gone."}}, errors: []int{404, 409}},
	"POST /v1/pools": {id: "setPool", tag: "Pools", summary: "Create a pool, or change the size of a pool.",
		answers: []answer{
			{status: 200, desc: "A pool of that start and shape exists, and now has the size of the request.", json: sandbox.Pool{}},
			{status: 201, desc: "A new pool.", json: sandbox.Pool{}},
		}, errors: []int{400}},
	"GET /v1/pools": {id: "listPools", tag: "Pools", summary: "List the pools.",
		answers: []answer{{status: 200, desc: "The pools.", json: poolList{}}}},
	"GET /v1/pools/{id}": {id: "getPool", tag: "Pools", summary: "Get one pool.",
		answers: []answer{{status: 200, desc: "The pool.", json: sandbox.Pool{}}}, errors: []int{404}},
	"PATCH /v1/pools/{id}": {id: "resizePool", tag: "Pools", summary: "Change the size of a pool.",
		answers: []answer{{status: 200, desc: "The pool with its new size.", json: sandbox.Pool{}}}, errors: []int{400, 404}},
	"DELETE /v1/pools/{id}": {id: "deletePool", tag: "Pools", summary: "Delete a pool.",
		answers: []answer{{status: 204, desc: "The pool and its waiting sandboxes are gone."}}, errors: []int{404}},
	"GET /v1/sandboxes/{id}/files": {id: "readFile", tag: "Files", summary: "Download a file.", query: []queryParam{pathQuery, withinQuery},
		answers: []answer{{status: 200, desc: "The content of the file.", binary: true}}, errors: []int{400, 404}},
	"PUT /v1/sandboxes/{id}/files": {id: "writeFile", tag: "Files", summary: "Upload a file.", body: "binary",
		query:   []queryParam{pathQuery, {name: "mode", description: "The permission bits of the file, in octal, for example 644 or 755."}},
		answers: []answer{{status: 200, desc: "The file is written.", json: fileWritten{}}}, errors: []int{400, 404}},
	"DELETE /v1/sandboxes/{id}/files": {id: "removeFile", tag: "Files", summary: "Remove a file or a directory.", query: []queryParam{pathQuery},
		answers: []answer{{status: 204, desc: "The path is gone."}}, errors: []int{400, 404}},
	"GET /v1/sandboxes/{id}/files/stat": {id: "statFile", tag: "Files", summary: "Describe one path.", query: []queryParam{pathQuery},
		answers: []answer{{status: 200, desc: "The path.", json: entry{}}}, errors: []int{400, 404}},
	"GET /v1/sandboxes/{id}/files/list": {id: "listDirectory", tag: "Files", summary: "List a directory.", query: []queryParam{pathQuery, withinQuery},
		answers: []answer{{status: 200, desc: "The entries of the directory.", json: entryList{}}}, errors: []int{400, 404}},
	"POST /v1/sandboxes/{id}/files/mkdir": {id: "makeDirectory", tag: "Files", summary: "Make a directory.",
		answers: []answer{{status: 204, desc: "The directory exists."}}, errors: []int{400, 404}},
	"POST /v1/sandboxes/{id}/files/rename": {id: "renameFile", tag: "Files", summary: "Move a file or a directory.",
		answers: []answer{{status: 204, desc: "The path is moved."}}, errors: []int{400, 404}},
	"GET /v1/tools": {id: "listTools", tag: "Tools", summary: "List the tools for a model.",
		answers: []answer{{status: 200, desc: "The tools, each with the JSON Schema of its arguments.", json: toolList{}}}},
	"POST /v1/tools/{name}": {id: "callTool", tag: "Tools", summary: "Do one tool call.", body: "tool",
		answers: []answer{{status: 200, desc: "The result of the call. A call that failed is also a 200: is_error says how it went.", json: tools.Result{}}},
		errors:  []int{404}},
}

var tags = []string{"Info", "Sandboxes", "Commands", "Terminals", "Ports", "Files", "Snapshots", "Pools", "Volumes", "GPU", "Tools"}

// errorAnswers describes each error status that a route names.
var errorAnswers = map[int]string{
	400: "The request is not valid.",
	401: "The API key is missing or wrong.",
	404: "The object, the tool or the file does not exist.",
	409: "The state of the object does not permit the request.",
	502: "Nothing in the sandbox listens on the port.",
}

func TestOpenAPIFile(t *testing.T) {
	old, err := os.ReadFile(openAPIFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	made := makeOpenAPI(t, versionOf(t, old))
	if t.Failed() {
		return
	}
	if *updateOpenAPI {
		if err := os.WriteFile(openAPIFile, made, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if bytes.Equal(old, made) {
		return
	}
	diffs := jsonDiff(t, old, made)
	if len(diffs) == 0 {
		diffs = []string{"only the layout of the file differs"}
	}
	t.Fatalf("docs/reference/openapi.json is not what the code gives:\n  %s\nIf the code is right, run: go test ./internal/api -run TestOpenAPIFile -update",
		strings.Join(diffs, "\n  "))
}

// versionOf keeps the version of the file: scripts/set_version.sh writes it
// for each release, and the tests of the SDKs hold it equal to the version of
// the release.
func versionOf(t *testing.T, file []byte) string {
	var doc struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if len(file) == 0 {
		return "0.0.0"
	}
	if err := json.Unmarshal(file, &doc); err != nil {
		t.Fatalf("docs/reference/openapi.json is not JSON: %v", err)
	}
	return doc.Info.Version
}

// gen makes the file.
type gen struct {
	t       *testing.T
	schemas map[string]any
	// made is the Go type of each schema that is made, to find two types
	// with one name.
	made map[string]reflect.Type
}

func makeOpenAPI(t *testing.T, version string) []byte {
	g := &gen{t: t, schemas: map[string]any{}, made: map[string]reflect.Type{}}
	facts := handlerFacts(t)
	paths := map[string]obj{}
	var order []string
	seen := map[string]bool{}
	for _, e := range (&Server{}).endpoints() {
		method, path, _ := strings.Cut(e.pattern, " ")
		op, ok := operations[e.pattern]
		if !ok {
			t.Errorf("the route %s has no entry in the table operations of openapi_test.go: add one", e.pattern)
			continue
		}
		seen[e.pattern] = true
		if _, ok := paths[path]; !ok {
			order = append(order, path)
		}
		var named []string
		for _, q := range op.query {
			named = append(named, q.name)
		}
		if read := facts[e.pattern].query; !slices.Equal(slices.Sorted(slices.Values(named)), read) {
			t.Errorf("%s: the handler reads the query parameters %q, and the table operations of openapi_test.go gives %q", e.pattern, read, named)
		}
		paths[path] = append(paths[path], kv{strings.ToLower(method), g.operation(e, path, op, facts[e.pattern].body)})
	}
	for pattern := range operations {
		if !seen[pattern] {
			t.Errorf("the table operations of openapi_test.go has %s, and the server has no such route", pattern)
		}
	}
	var pathsObj obj
	for _, p := range order {
		pathsObj = append(pathsObj, kv{p, paths[p]})
	}

	var tagList []any
	for _, tag := range tags {
		tagList = append(tagList, obj{{"name", tag}})
	}
	codes := errorCodes(t)
	g.schemas["Error"] = obj{
		{"type", "object"},
		{"description", "The body of each answer with a status of 400 or more."},
		{"properties", obj{{"error", obj{
			{"type", "object"},
			{"properties", obj{
				{"code", obj{{"$ref", "#/components/schemas/ErrorCode"}}},
				{"message", obj{{"type", "string"}, {"description", "Text for a person."}}},
			}},
			{"required", []string{"code", "message"}},
		}}}},
		{"required", []string{"error"}},
	}
	var codeObj obj
	for _, c := range sortedKeys(codes) {
		codeObj = append(codeObj, kv{c, codes[c]})
	}
	g.schemas["ErrorCode"] = obj{
		{"type", "string"},
		{"description", "A stable name of the error, for a program. x-boxfork-codes gives each code that the daemon sends, with its statuses. " +
			"A control service also sends codes of its own (" + referenceURL + "#errors), and a later release can add a code, so a client must accept a code that it does not know."},
		{"x-boxfork-codes", codeObj},
	}
	g.schemas["GPURequestField"] = obj{
		{"description", "The GPUs of the sandbox: a count, true for one GPU, or an object with filters. 0, false or null gives no GPU."},
		{"oneOf", []any{
			obj{{"type", "integer"}, {"minimum", 0}},
			obj{{"type", "boolean"}},
			obj{{"$ref", "#/components/schemas/GPURequest"}},
			obj{{"type", "null"}},
		}},
	}
	g.schema(reflect.TypeFor[gpu.Request](), true)

	var schemaObj obj
	for _, name := range sortedKeys(g.schemas) {
		schemaObj = append(schemaObj, kv{name, g.schemas[name]})
	}
	doc := obj{
		{"openapi", "3.1.0"},
		{"info", obj{
			{"title", "boxfork HTTP API"},
			{"version", version},
			{"summary", "The HTTP API of the boxfork daemon, which gives sandboxes for AI agents."},
			{"description", "This file comes from the code of internal/api: go test ./internal/api -run TestOpenAPIFile -update writes it, " +
				"and the same test fails when the file and the code differ. Do not change it by hand. " +
				"The API service of the Kubernetes operator runs the same code, so the file is true for it as well; " +
				"where its engine cannot do an operation, for example a pause, the answer is 501 with the code unsupported. " +
				"A control service (boxfork-control) serves these routes for many daemons, and adds GET /v1/clusters and codes of its own: " +
				referenceURL + "#through-a-control-service gives the differences. " +
				"The terminal session and the port bridge are upgrades of the HTTP/1.1 connection. The file gives their requests and their answers before the upgrade, and not the stream after it."},
			{"license", obj{{"name", "Apache-2.0"}, {"identifier", "Apache-2.0"}}},
		}},
		{"externalDocs", obj{{"description", "The reference page of the HTTP API"}, {"url", referenceURL}}},
		{"servers", []any{obj{{"url", "http://127.0.0.1:7070"}, {"description", "The address of the daemon unless boxfork serve --listen gives another."}}}},
		{"security", []any{obj{{"bearer", []string{}}}, obj{{"apiKey", []string{}}}}},
		{"tags", tagList},
		{"paths", pathsObj},
		{"components", obj{
			{"securitySchemes", obj{
				{"bearer", obj{{"type", "http"}, {"scheme", "bearer"}, {"description", "The API key of the daemon in the header Authorization: Bearer."}}},
				{"apiKey", obj{{"type", "apiKey"}, {"in", "header"}, {"name", "X-API-Key"}, {"description", "The API key of the daemon. A request with Authorization: Bearer uses that header and not this one."}}},
			}},
			{"responses", errorResponses()},
			{"schemas", schemaObj},
		}},
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (g *gen) operation(e endpoint, path string, op operation, body reflect.Type) obj {
	out := obj{
		{"operationId", op.id},
		{"summary", op.summary},
		{"tags", []string{op.tag}},
		{"externalDocs", obj{{"url", referenceURL + "#" + anchor(e.pattern)}}},
	}
	if e.open {
		out = append(out, kv{"security", []any{}})
	}
	var params []any
	for _, name := range pathParams.FindAllStringSubmatch(path, -1) {
		params = append(params, obj{{"name", name[1]}, {"in", "path"}, {"required", true}, {"schema", pathSchema[name[1]]}})
	}
	for _, q := range op.query {
		p := obj{{"name", q.name}, {"in", "query"}, {"description", q.description}}
		if q.required {
			p = append(p, kv{"required", true})
		}
		params = append(params, append(p, kv{"schema", obj{{"type", "string"}}}))
	}
	for _, h := range op.header {
		params = append(params, obj{{"name", h.name}, {"in", "header"}, {"description", h.description}, {"schema", obj{{"type", "string"}}}})
	}
	if op.upgrade != "" {
		params = append(params,
			obj{{"name", "Connection"}, {"in", "header"}, {"required", true}, {"description", "A list that has the token Upgrade."}, {"schema", obj{{"type", "string"}}}},
			obj{{"name", "Upgrade"}, {"in", "header"}, {"required", true}, {"schema", obj{{"type", "string"}, {"enum", []string{op.upgrade}}}}})
	}
	if params != nil {
		out = append(out, kv{"parameters", params})
	}

	switch {
	case body != nil && op.body != "":
		g.t.Errorf("%s decodes a JSON body, and the table operations gives it the body %q", e.pattern, op.body)
	case body != nil:
		required := requiredFields[body] != nil
		out = append(out, kv{"requestBody", obj{{"required", required}, {"content", obj{{"application/json", obj{{"schema", g.schema(body, true)}}}}}}})
	case op.body == "binary":
		out = append(out, kv{"requestBody", obj{{"required", true}, {"content", obj{{"application/octet-stream", obj{{"schema", obj{{"type", "string"}, {"format", "binary"}}}}}}}}})
	case op.body == "tool":
		out = append(out, kv{"requestBody", obj{
			{"description", "The arguments of the tool. The input_schema of the tool in GET /v1/tools gives them."},
			{"content", obj{{"application/json", obj{{"schema", obj{{"type", "object"}}}}}}},
		}})
	}

	var answers obj
	for _, a := range op.answers {
		r := obj{{"description", a.desc}}
		switch {
		case op.upgrade != "":
			r = append(r, kv{"headers", obj{
				{"Connection", obj{{"required", true}, {"schema", obj{{"type", "string"}, {"enum", []string{"Upgrade"}}}}}},
				{"Upgrade", obj{{"required", true}, {"schema", obj{{"type", "string"}, {"enum", []string{op.upgrade}}}}}},
			}})
		case a.binary:
			r = append(r,
				kv{"headers", obj{
					{"Content-Length", obj{{"required", true}, {"schema", obj{{"type", "integer"}, {"minimum", 0}}}}},
					{ModeHeader, obj{{"required", true}, {"description", "The permission bits of the file, in octal."}, {"schema", obj{{"type", "string"}, {"pattern", "^[0-7]{4}$"}}}}},
				}},
				kv{"content", obj{{"application/octet-stream", obj{{"schema", obj{{"type", "string"}, {"format", "binary"}}}}}}})
		case a.json != nil:
			content := obj{{"application/json", obj{{"schema", g.schema(reflect.TypeOf(a.json), false)}}}}
			if a.stream != nil {
				content = append(content, kv{"application/x-ndjson", obj{{"schema", g.schema(reflect.TypeOf(a.stream), false)}}})
			}
			r = append(r, kv{"content", content})
		}
		answers = append(answers, kv{strconv.Itoa(a.status), r})
	}
	statuses := slices.Clone(op.errors)
	if !e.open {
		statuses = append(statuses, 401)
	}
	// decode refuses a body that is not JSON, or that has a field that the
	// type does not have.
	if body != nil || slices.ContainsFunc(op.query, func(q queryParam) bool { return q.required }) {
		statuses = append(statuses, 400)
	}
	slices.Sort(statuses)
	statuses = slices.Compact(statuses)
	for _, status := range statuses {
		if _, ok := errorAnswers[status]; !ok {
			g.t.Errorf("%s: the status %d has no entry in errorAnswers of openapi_test.go", e.pattern, status)
		}
		answers = append(answers, kv{strconv.Itoa(status), obj{{"$ref", "#/components/responses/" + strconv.Itoa(status)}}})
	}
	answers = append(answers, kv{"default", obj{{"$ref", "#/components/responses/default"}}})
	return append(out, kv{"responses", answers})
}

// errorResponses gives the error answers that the routes refer to.
func errorResponses() obj {
	content := obj{{"application/json", obj{{"schema", obj{{"$ref", "#/components/schemas/Error"}}}}}}
	var out obj
	for _, status := range slices.Sorted(maps.Keys(errorAnswers)) {
		r := obj{{"description", errorAnswers[status]}}
		if status == 401 {
			r = append(r, kv{"headers", obj{{"WWW-Authenticate", obj{{"required", true}, {"schema", obj{{"type", "string"}, {"enum", []string{`Bearer realm="boxfork"`}}}}}}}})
		}
		out = append(out, kv{strconv.Itoa(status), append(r, kv{"content", content})})
	}
	return append(out, kv{"default", obj{{"description", "Another error. The code in the body names it."}, {"content", content}}})
}

var pathParams = regexp.MustCompile(`\{([a-z]+)\}`)

var pathSchema = map[string]obj{
	"id":   {{"type", "string"}},
	"name": {{"type", "string"}},
	"port": {{"type", "integer"}, {"minimum", 1}, {"maximum", 65535}},
}

// anchor is the anchor of the heading of a route on the reference page, as
// GitHub and the site make it from the heading "`GET /v1/info`".
func anchor(pattern string) string {
	s := strings.ToLower(pattern)
	s = regexp.MustCompile(`[^\w\- ]`).ReplaceAllString(s, "")
	return strings.ReplaceAll(s, " ", "-")
}

// schema gives the schema of a Go type: inline for a plain value, and a
// reference to a named schema for a struct.
func (g *gen) schema(t reflect.Type, request bool) obj {
	switch t {
	case reflect.TypeFor[time.Time]():
		return obj{{"type", "string"}, {"format", "date-time"}}
	case reflect.TypeFor[gpuField]():
		return obj{{"$ref", "#/components/schemas/GPURequestField"}}
	case reflect.TypeFor[[]byte]():
		return obj{{"type", "string"}, {"contentEncoding", "base64"}}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return g.schema(t.Elem(), request)
	case reflect.String:
		return obj{{"type", "string"}}
	case reflect.Bool:
		return obj{{"type", "boolean"}}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return obj{{"type", "integer"}}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return obj{{"type", "integer"}, {"minimum", 0}}
	case reflect.Float32, reflect.Float64:
		return obj{{"type", "number"}}
	case reflect.Interface:
		return obj{}
	case reflect.Slice, reflect.Array:
		return obj{{"type", "array"}, {"items", g.schema(t.Elem(), request)}}
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			g.t.Errorf("a map with keys of type %s has no JSON form that the file gives", t.Key())
		}
		if t.Elem().Kind() == reflect.Interface {
			return obj{{"type", "object"}}
		}
		return obj{{"type", "object"}, {"additionalProperties", g.schema(t.Elem(), request)}}
	case reflect.Struct:
		names := answerSchemas
		if request {
			names = requestSchemas
		}
		name, ok := names[t]
		if !ok {
			kind := "answer"
			if request {
				kind = "request"
			}
			g.t.Errorf("the type %s is in a%s %s and has no schema name: add it to %sSchemas in openapi_test.go", t, map[bool]string{true: "", false: "n"}[request], kind, kind)
			return obj{}
		}
		if other, ok := g.made[name]; ok {
			if other != t {
				g.t.Errorf("the types %s and %s both have the schema name %s", other, t, name)
			}
		} else {
			g.made[name] = t
			o := g.object(t, request)
			if note, ok := schemaNotes[name]; ok {
				o = append(obj{{"description", note}}, o...)
			}
			g.schemas[name] = o
		}
		return obj{{"$ref", "#/components/schemas/" + name}}
	}
	g.t.Errorf("the type %s has no JSON form that the file gives", t)
	return obj{}
}

// object gives the schema of a struct as encoding/json writes and reads it.
// In an answer, a field without omitempty is always there. A request refuses
// a field that it does not know, and needs only the fields of requiredFields.
func (g *gen) object(t reflect.Type, request bool) obj {
	var props obj
	var required []string
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for i := range t.NumField() {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" || !f.IsExported() && !f.Anonymous {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
				walk(f.Type)
				continue
			}
			if name == "" {
				name = f.Name
			}
			props = append(props, kv{name, g.schema(f.Type, request)})
			omit := slices.Contains(strings.Split(opts, ","), "omitempty") || slices.Contains(strings.Split(opts, ","), "omitzero")
			if !request && !omit {
				required = append(required, name)
			}
		}
	}
	walk(t)
	if request {
		required = requiredFields[t]
		for _, r := range required {
			if !slices.ContainsFunc(props, func(p kv) bool { return p.k == r }) {
				g.t.Errorf("requiredFields names %s of %s, and the type has no such field", r, t)
			}
		}
	}
	out := obj{{"type", "object"}}
	if props != nil {
		out = append(out, kv{"properties", props})
	}
	if len(required) > 0 {
		out = append(out, kv{"required", required})
	}
	if request {
		out = append(out, kv{"additionalProperties", false})
	}
	return out
}

// handlerFact is what the code of a handler says of its request.
type handlerFact struct {
	// body is the type that the handler decodes its JSON body into: the
	// variable that it gives to decode, and the type of that variable.
	body reflect.Type
	// query are the names of the query parameters that the handler reads,
	// itself or in a function of the package that it calls.
	query []string
}

func handlerFacts(t *testing.T) map[string]handlerFact {
	byName := map[string]reflect.Type{}
	for _, v := range requestTypes {
		byName[reflect.TypeOf(v).Name()] = reflect.TypeOf(v)
	}
	funcs := map[string]*ast.FuncDecl{}
	plain := map[string]*ast.FuncDecl{}
	for _, f := range parsePackage(t, ".") {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				if fn.Recv != nil {
					funcs[fn.Name.Name] = fn
				} else {
					plain[fn.Name.Name] = fn
				}
			}
		}
	}
	var queryOf func(n ast.Node, seen map[string]bool) []string
	queryOf = func(n ast.Node, seen map[string]bool) []string {
		var out []string
		ast.Inspect(n, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); ok && plain[id.Name] != nil && !seen[id.Name] {
				seen[id.Name] = true
				out = append(out, queryOf(plain[id.Name].Body, seen)...)
			}
			get, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || get.Sel.Name != "Get" || len(call.Args) != 1 {
				return true
			}
			inner, ok := get.X.(*ast.CallExpr)
			if !ok {
				return true
			}
			if q, ok := inner.Fun.(*ast.SelectorExpr); !ok || q.Sel.Name != "Query" {
				return true
			}
			if lit, ok := call.Args[0].(*ast.BasicLit); ok {
				name, _ := strconv.Unquote(lit.Value)
				out = append(out, name)
			}
			return true
		})
		return out
	}
	out := map[string]handlerFact{}
	for _, e := range (&Server{}).endpoints() {
		full := runtime.FuncForPC(reflect.ValueOf(e.handle).Pointer()).Name()
		name := strings.TrimSuffix(full[strings.LastIndex(full, ".")+1:], "-fm")
		fn, ok := funcs[name]
		if !ok {
			t.Errorf("%s: the handler %s is not a method in the code of the package", e.pattern, name)
			continue
		}
		fact := handlerFact{query: slices.Compact(slices.Sorted(slices.Values(queryOf(fn.Body, map[string]bool{}))))}
		vars := map[string]string{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if spec, ok := n.(*ast.ValueSpec); ok {
				for _, id := range spec.Names {
					vars[id.Name] = typeName(spec.Type)
				}
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 3 {
				return true
			}
			if fun, ok := call.Fun.(*ast.Ident); !ok || fun.Name != "decode" {
				return true
			}
			arg, ok := call.Args[2].(*ast.UnaryExpr)
			id, ok2 := arg.X.(*ast.Ident)
			if !ok || !ok2 {
				t.Errorf("%s: the handler %s decodes into something other than a variable", e.pattern, name)
				return true
			}
			typ, ok := byName[vars[id.Name]]
			if !ok {
				t.Errorf("%s: the handler %s decodes into a variable of type %q: declare it as a named type and add it to requestTypes in openapi_test.go", e.pattern, name, vars[id.Name])
				return true
			}
			fact.body = typ
			return true
		})
		out[e.pattern] = fact
	}
	return out
}

// typeName gives the name of a type expression that is one name.
func typeName(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return fmt.Sprintf("%T", e)
}

// errorCodes reads each call of WriteError in the code of the package and
// gives each error code with the statuses that it goes with.
func errorCodes(t *testing.T) map[string][]int {
	statusOf := map[string]int{}
	for code := 100; code < 600; code++ {
		if text := http.StatusText(code); text != "" {
			statusOf["Status"+strings.NewReplacer(" ", "", "-", "", "'", "").Replace(text)] = code
		}
	}
	// A call whose code is a field of an error gets its status from a map.
	dynamic := map[string]map[string]int{"bridge.Code": bridgeStatus, "fsErr.Code": fsStatus}
	codes := map[string][]int{}
	add := func(code string, status int) {
		if !slices.Contains(codes[code], status) {
			codes[code] = append(codes[code], status)
			slices.Sort(codes[code])
		}
	}
	fset := token.NewFileSet()
	for _, f := range parsePackageWith(t, ".", fset) {
		imports := map[string]string{}
		for _, im := range f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			name := p[strings.LastIndex(p, "/")+1:]
			if im.Name != nil {
				name = im.Name.Name
			}
			imports[name] = p
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if fun, ok := call.Fun.(*ast.Ident); !ok || fun.Name != "WriteError" || len(call.Args) != 4 {
				return true
			}
			at := fset.Position(call.Pos())
			if m, ok := dynamic[exprText(call.Args[2])]; ok {
				for code, status := range m {
					add(code, status)
				}
				return true
			}
			sel, ok := call.Args[1].(*ast.SelectorExpr)
			status, known := 0, false
			if ok && exprText(sel.X) == "http" {
				status, known = statusOf[sel.Sel.Name]
			}
			if !known {
				t.Errorf("%s: the test cannot read the status %s of this WriteError", at, exprText(call.Args[1]))
				return true
			}
			switch code := call.Args[2].(type) {
			case *ast.BasicLit:
				s, _ := strconv.Unquote(code.Value)
				add(s, status)
			case *ast.SelectorExpr:
				path, ok := imports[exprText(code.X)]
				if !ok || !strings.HasPrefix(path, "boxfork/") {
					t.Errorf("%s: the test cannot read the code %s of this WriteError", at, exprText(code))
					return true
				}
				add(constant(t, strings.TrimPrefix(path, "boxfork/"), code.Sel.Name), status)
			default:
				t.Errorf("%s: the test cannot read the code %s of this WriteError", at, exprText(call.Args[2]))
			}
			return true
		})
	}
	return codes
}

// constant reads a string constant of a package of this module from its
// code.
func constant(t *testing.T, dir, name string) string {
	for _, f := range parsePackage(t, filepath.Join("..", "..", dir)) {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, id := range vs.Names {
					if id.Name == name && i < len(vs.Values) {
						if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							s, _ := strconv.Unquote(lit.Value)
							return s
						}
					}
				}
			}
		}
	}
	t.Errorf("no string constant %s in %s", name, dir)
	return ""
}

func parsePackage(t *testing.T, dir string) []*ast.File {
	return parsePackageWith(t, dir, token.NewFileSet())
}

// parsePackageWith parses the Go files of a directory, without the tests.
func parsePackageWith(t *testing.T, dir string, fset *token.FileSet) []*ast.File {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

func exprText(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprText(e.X) + "." + e.Sel.Name
	}
	return fmt.Sprintf("%T", e)
}

// jsonDiff names the places where two JSON documents differ.
func jsonDiff(t *testing.T, file, code []byte) []string {
	var a, b any
	if err := json.Unmarshal(file, &a); err != nil {
		return []string{"the file is not JSON: " + err.Error()}
	}
	if err := json.Unmarshal(code, &b); err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(at string, a, b any)
	walk = func(at string, a, b any) {
		if len(out) >= 20 {
			return
		}
		am, aok := a.(map[string]any)
		bm, bok := b.(map[string]any)
		if aok && bok {
			for _, k := range sortedKeys(bm) {
				if _, ok := am[k]; !ok {
					out = append(out, fmt.Sprintf("%s: the code has it, the file does not", join(at, k)))
				}
			}
			for _, k := range sortedKeys(am) {
				if _, ok := bm[k]; !ok {
					out = append(out, fmt.Sprintf("%s: the file has it, the code does not", join(at, k)))
				} else {
					walk(join(at, k), am[k], bm[k])
				}
			}
			return
		}
		al, aok := a.([]any)
		bl, bok := b.([]any)
		if aok && bok && len(al) == len(bl) {
			for i := range al {
				walk(fmt.Sprintf("%s[%d]", at, i), al[i], bl[i])
			}
			return
		}
		if !reflect.DeepEqual(a, b) {
			aj, _ := json.Marshal(a)
			bj, _ := json.Marshal(b)
			out = append(out, fmt.Sprintf("%s: the file has %s, the code gives %s", at, aj, bj))
		}
	}
	walk("", a, b)
	return out
}

func join(at, k string) string {
	if at == "" {
		return k
	}
	return at + " > " + k
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// obj is a JSON object that keeps the order of its keys.
type obj []kv

type kv struct {
	k string
	v any
}

func (o obj) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(e.k); err != nil {
			return nil, err
		}
		buf.Truncate(buf.Len() - 1)
		buf.WriteByte(':')
		if err := enc.Encode(e.v); err != nil {
			return nil, err
		}
		buf.Truncate(buf.Len() - 1)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}
