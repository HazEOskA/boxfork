package main

import (
	"regexp"
	"strings"
	"testing"

	"boxfork/internal/apitest"
	"boxfork/internal/engine"
)

// A trusted sandbox runs under the engine's plain runtime, and never under
// gVisor's, also where the engine runs every container under gVisor.
func TestATrustedSandboxGetsThePlainRuntimeOfTheEngine(t *testing.T) {
	for _, c := range []struct {
		info engine.Info
		want string
	}{
		{engine.Info{DefaultRuntime: "runc", Runtimes: []string{"runc", "runsc"}}, "runc"},
		{engine.Info{DefaultRuntime: "crun", Runtimes: []string{"crun", "runc"}}, "crun"},
		{engine.Info{DefaultRuntime: "runsc", Runtimes: []string{"runc", "runsc"}}, "runc"},
		{engine.Info{Runtimes: []string{"runc"}}, "runc"},
	} {
		got, err := trustedRuntime(c.info)
		if err != nil || got != c.want {
			t.Errorf("default %q of %v: got %q, %v; want %q", c.info.DefaultRuntime, c.info.Runtimes, got, err, c.want)
		}
	}
	if got, err := trustedRuntime(engine.Info{DefaultRuntime: "runsc", Runtimes: []string{"runsc"}}); err == nil || !strings.Contains(err.Error(), "--allow-trusted") {
		t.Fatalf("an engine with gVisor only: got %q, %v", got, err)
	}
}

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
