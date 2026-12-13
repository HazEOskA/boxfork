package apitest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"boxfork/internal/tools"
)

// Like041 answers the tool routes as a daemon of release 0.4.1 and earlier
// does, so that a client can be tested against one. Those tools took no
// metadata: a call that gives it gets the result below, and the tool list
// does not say that a tool takes it. The answer is the one that the test
// server of the tag v0.4.1 gave, byte for byte. Every other route is h's.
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
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(list)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/tools/"):
			body, _ := io.ReadAll(r.Body)
			var args map[string]json.RawMessage
			if json.Unmarshal(body, &args) == nil {
				if _, given := args["metadata"]; given {
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(tools.Result{Text: `Invalid arguments: unknown field "metadata"`, IsError: true, Code: tools.CodeInvalid})
					return
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			h.ServeHTTP(w, r)
		default:
			h.ServeHTTP(w, r)
		}
	})
}

func copyAnswer(w http.ResponseWriter, rec *httptest.ResponseRecorder) {
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	w.Write(rec.Body.Bytes())
}
