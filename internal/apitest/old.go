package apitest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"

	"boxfork/internal/api"
	"boxfork/internal/tools"
)

// Like041 answers as a daemon of release 0.4.1 and earlier does, so that a
// client can be tested against one. Those took no metadata in their tools,
// and knew no isolation of one sandbox:
//
//   - A tool call that gives metadata or isolation gets the result of an
//     unknown field. As 0.4.1 did, the names are looked at in sorted order,
//     and the first that 0.4.1 did not know is named.
//   - A create, a fork or a pool that names isolation, in any case, gets 400
//     invalid_request for an unknown field: the first such name in the
//     body. 0.4.1 named the first unknown field of the body, so this is its
//     answer for a body whose other fields 0.4.1 knew.
//   - The tool list says of no tool that it takes metadata, and offers no
//     isolation; the info has no allow_trusted.
//   - The stream of a command gets no empty line: 0.4.1 did not know
//     api.BeatHeader.
//
// The answers are the ones that the test server of the tag v0.4.1 gave,
// byte for byte. Every other route, and every other answer, is h's.
func Like041(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tools":
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var list struct {
				Tools []map[string]any `json:"tools"`
			}
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
				copyAnswer(w, rec)
				return
			}
			for _, t := range list.Tools {
				delete(t, "takes_metadata")
				if schema, ok := t["input_schema"].(map[string]any); ok {
					if props, ok := schema["properties"].(map[string]any); ok {
						delete(props, "isolation")
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(list)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/info":
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var info map[string]json.RawMessage
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
				copyAnswer(w, rec)
				return
			}
			delete(info, "allow_trusted")
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(info)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/tools/"):
			body, _ := io.ReadAll(r.Body)
			if name := unknownTo041(strings.TrimPrefix(r.URL.Path, "/v1/tools/"), body); name != "" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(tools.Result{Text: `Invalid arguments: unknown field "` + name + `"`, IsError: true, Code: tools.CodeInvalid})
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			h.ServeHTTP(w, r)
		case r.Method == http.MethodPost && takesIsolation(r.URL.Path):
			body, _ := io.ReadAll(r.Body)
			if name := isolationIn(body); name != "" {
				api.WriteError(w, http.StatusBadRequest, "invalid_request", `invalid JSON body: unknown field "`+name+`"`)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			h.ServeHTTP(w, r)
		default:
			r.Header.Del(api.BeatHeader)
			h.ServeHTTP(w, r)
		}
	})
}

// unknownTo041 is the name that the tool of 0.4.1 refused in a call with
// these arguments, if it is a name that this build takes: metadata or
// isolation. Empty when 0.4.1 refused nothing, or refused a name that this
// build refuses too.
func unknownTo041(tool string, args []byte) string {
	var given map[string]json.RawMessage
	if json.Unmarshal(args, &given) != nil {
		return ""
	}
	t, ok := tools.Find(tool)
	if !ok {
		// An unknown tool: this build says so, as 0.4.1 did.
		return ""
	}
	props, _ := t.InputSchema["properties"].(map[string]any)
	names := make([]string, 0, len(given))
	for name := range given {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if name == "metadata" || name == "isolation" {
			return name
		}
		if _, known := props[name]; !known {
			return ""
		}
	}
	return ""
}

// takesIsolation reports whether a route of this build takes isolation:
// a create, a fork and a pool.
func takesIsolation(path string) bool {
	return path == "/v1/sandboxes" || path == "/v1/pools" ||
		(strings.HasPrefix(path, "/v1/sandboxes/") && strings.HasSuffix(path, "/fork"))
}

// isolationIn is the first name at the top of a JSON object that a decoder
// takes for isolation, in any case; empty if there is none.
func isolationIn(body []byte) string {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return ""
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if name, _ := tok.(string); strings.EqualFold(name, "isolation") {
			return name
		}
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return ""
		}
	}
	return ""
}

func copyAnswer(w http.ResponseWriter, rec *httptest.ResponseRecorder) {
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	w.Write(rec.Body.Bytes())
}
