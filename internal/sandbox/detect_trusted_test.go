package sandbox

import (
	"context"
	"strings"
	"testing"

	"boxfork/internal/engine"
	"boxfork/internal/engine/enginetest"
)

// infoEngine is the test engine with the answer to Info that a test gives.
type infoEngine struct {
	*enginetest.Fake
	info engine.Info
}

func (e infoEngine) Info(context.Context) (engine.Info, error) { return e.info, nil }

// The runtime of a trusted sandbox is a plain one: never one of gVisor,
// by whatever name the engine knows it, and one that a trial container
// proved the engine runs, without capabilities, under that name.
func TestATrustedSandboxGetsAPlainRuntimeThatATrialProved(t *testing.T) {
	gvisorKVM := map[string]string{"runsc": "/usr/bin/runsc", "runsc-kvm": "/usr/local/bin/runsc", "runc": "runc", "crun": "/usr/bin/crun"}
	for _, c := range []struct {
		what     string
		info     engine.Info
		want     string
		refusal  string
		ignoreRT bool
	}{
		{what: "Docker", info: engine.Info{DefaultRuntime: "runc", Runtimes: []string{"runc", "runsc"}, RuntimePaths: gvisorKVM}, want: "runc"},
		{what: "a default of crun", info: engine.Info{DefaultRuntime: "crun", Runtimes: []string{"crun", "runc"}, RuntimePaths: gvisorKVM}, want: "crun"},
		{what: "gVisor as the default", info: engine.Info{DefaultRuntime: "runsc", Runtimes: []string{"runc", "runsc"}, RuntimePaths: gvisorKVM}, want: "runc"},
		{what: "gVisor under another name as the default", info: engine.Info{DefaultRuntime: "runsc-kvm", Runtimes: []string{"runc", "runsc-kvm"}, RuntimePaths: gvisorKVM}, want: "runc"},
		{what: "gVisor by its shim as the default", info: engine.Info{DefaultRuntime: "gv", Runtimes: []string{"gv", "runc"}, RuntimePaths: map[string]string{"gv": "io.containerd.runsc.v1"}}, want: "runc"},
		{what: "no default named", info: engine.Info{Runtimes: []string{"runc"}}, want: "runc"},
		{what: "gVisor only", info: engine.Info{DefaultRuntime: "runsc-kvm", Runtimes: []string{"runsc", "runsc-kvm"}, RuntimePaths: gvisorKVM}, refusal: "plain container runtime"},
		{what: "no default and no runc", info: engine.Info{Runtimes: []string{"kata"}}, refusal: "plain container runtime"},
		{what: "a default the engine does not have", info: engine.Info{DefaultRuntime: "youki", Runtimes: []string{"runc"}}, refusal: "youki"},
		{what: "an engine that runs another runtime", info: engine.Info{DefaultRuntime: "runc", Runtimes: []string{"runc"}}, ignoreRT: true, refusal: "the engine ran it with"},
	} {
		fake := enginetest.New("ubuntu:24.04")
		fake.IgnoreRuntime = c.ignoreRT
		var made []engine.CreateSpec
		fake.OnCreate = func(spec engine.CreateSpec) { made = append(made, spec) }
		got, err := DetectTrusted(context.Background(), infoEngine{fake, c.info}, "ubuntu:24.04", "", func(string) ([]byte, error) { return []byte("helper"), nil })
		switch {
		case c.refusal != "":
			if err == nil || !strings.Contains(err.Error(), c.refusal) || !strings.Contains(err.Error(), "--allow-trusted") {
				t.Errorf("%s: got %q, %v; want a refusal with %q that names --allow-trusted", c.what, got, err, c.refusal)
			}
		case err != nil || got != c.want:
			t.Errorf("%s: got %q, %v; want %q", c.what, got, err, c.want)
		case len(made) != 1 || made[0].Runtime != c.want || !made[0].NoCapabilities:
			t.Errorf("%s: the trial containers: %+v", c.what, made)
		}
		if n := len(fake.Containers()); n != 0 {
			t.Errorf("%s: %d trial containers are left", c.what, n)
		}
	}
}
