package main

import (
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"boxfork/internal/apitest"
)

func TestCLITrustedSandboxes(t *testing.T) {
	// A daemon without --allow-trusted refuses, and says how to permit it.
	c := newCLI(t)
	o := c.run("create", "--isolation", "trusted")
	if o.status != 1 || !strings.Contains(o.stderr, "--allow-trusted") || o.stdout != "" {
		t.Fatalf("create --isolation trusted without the flag: %+v", o)
	}
	if out := c.ok("info"); !regexp.MustCompile(`(?m)^trusted sandboxes, without gVisor +not permitted$`).MatchString(out) {
		t.Fatalf("info:\n%s", out)
	}

	c = newCLIWith(t, apitest.Options{AllowTrusted: true})
	if out := c.ok("info"); !regexp.MustCompile(`(?m)^trusted sandboxes, without gVisor +permitted \(--allow-trusted\)$`).MatchString(out) {
		t.Fatalf("info:\n%s", out)
	}
	trusted := c.ok("create", "--isolation", "trusted")
	plain := c.ok("create")
	copies := strings.Fields(c.ok("fork", trusted))
	under := c.ok("fork", "--isolation", "container", trusted)
	want := map[string]string{trusted: "trusted", plain: "container", copies[0]: "trusted", under: "container"}
	rows := strings.Split(c.ok("ls"), "\n")
	if strings.Join(strings.Fields(rows[0]), " ") != "ID IMAGE STATE ISOLATION GPUS EXPIRES WORKDIR" || len(rows) != 5 {
		t.Fatalf("ls:\n%s", strings.Join(rows, "\n"))
	}
	for _, row := range rows[1:] {
		f := strings.Fields(row)
		if want[f[0]] != f[3] {
			t.Fatalf("ls shows %s as %s, want %s", f[0], f[3], want[f[0]])
		}
	}
	snap := c.ok("snapshot", trusted)
	if out := c.ok("snapshots"); !regexp.MustCompile(`(?m)^` + snap + ` +` + trusted + ` +ubuntu:24.04 +trusted `).MatchString(out) {
		t.Fatalf("snapshots:\n%s", out)
	}
	pool := c.ok("pool", "--isolation", "trusted", "--size", "1")
	if out := c.ok("pools"); !regexp.MustCompile(`(?m)^` + pool + ` +ubuntu:24.04 +trusted `).MatchString(out) {
		t.Fatalf("pools:\n%s", out)
	}
}

// After the daemon starts again without --allow-trusted, ls shows the
// trusted sandbox as before, and says under the table why this daemon
// cannot bring it back: on the error output, so that the table stays as a
// program reads it.
func TestCLILsSaysWhyASandboxCannotComeBack(t *testing.T) {
	c := newCLIWith(t, apitest.Options{AllowTrusted: true})
	trusted := c.ok("create", "--isolation", "trusted")
	plain := c.ok("create")
	if o := c.run("ls"); o.status != 0 || o.stderr != "" {
		t.Fatalf("ls with the flag: %+v", o)
	}

	d, err := apitest.NewWith(c.dir, apitest.Options{Engine: c.d.Engine})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(d.Server.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(d.Close)
	again := &cli{t: t, d: d, dir: c.dir, env: append(slices.Clone(c.env), "BOXFORK_URL="+ts.URL)}
	o := again.run("ls")
	rows := strings.Split(strings.TrimSpace(o.stdout), "\n")
	if o.status != 0 || len(rows) != 3 {
		t.Fatalf("ls without the flag: %+v", o)
	}
	notes := strings.Split(strings.TrimSpace(o.stderr), "\n")
	if len(notes) != 1 || !strings.HasPrefix(notes[0], trusted+": sandbox "+trusted+" is a trusted sandbox") || !strings.Contains(notes[0], "--allow-trusted") {
		t.Fatalf("the notes of ls: %q", o.stderr)
	}
	if strings.Contains(o.stderr, plain) {
		t.Fatalf("ls says the plain sandbox cannot come back: %q", o.stderr)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(again.ok("ls", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	for _, sb := range list {
		if stuck, _ := sb["stuck"].(string); (sb["id"] == trusted) != (stuck != "") {
			t.Fatalf("ls --json: %v", sb)
		}
	}
}

// The CLI of this build against a daemon of 0.4.1, which has no trusted
// level: create, fork and pool with --isolation trusted are refused with
// the words of that daemon, and no sandbox of another level is made in
// place of the one asked for. Behind the stand-in the daemon permits the
// level, so the refusal is that of 0.4.1.
func TestCLITrustedOnADaemonOf041(t *testing.T) {
	c := newCLIWith(t, apitest.Options{AllowTrusted: true})
	plain := c.ok("create")
	old := httptest.NewServer(apitest.Like041(c.d.Server.Handler()))
	t.Cleanup(old.Close)
	c.env = append(slices.Clone(c.env), "BOXFORK_URL="+old.URL)
	for _, args := range [][]string{
		{"create", "--isolation", "trusted"},
		{"fork", "--isolation", "trusted", plain},
		{"pool", "--isolation", "trusted", "--size", "1"},
	} {
		o := c.run(args...)
		if o.status != 1 || !strings.Contains(o.stderr, `unknown field "isolation"`) || o.stdout != "" {
			t.Errorf("%v on a daemon of 0.4.1: %+v", args, o)
		}
	}
	if list := c.d.Manager.List(); len(list) != 1 || list[0].ID != plain {
		t.Fatalf("sandboxes after the refusals: %+v", list)
	}
	if pools := c.d.Manager.ListPools(); len(pools) != 0 {
		t.Fatalf("pools after the refusals: %+v", pools)
	}
}
