package tools_test

import (
	"strings"
	"testing"

	"boxfork/internal/apitest"
	"boxfork/internal/sandbox"
	"boxfork/internal/tools"
)

// The argument says what a trusted sandbox gives up, so that a model does
// not ask for one for code from an unknown source.
func TestTheCreateToolSaysWhatATrustedSandboxGivesUp(t *testing.T) {
	tool, _ := tools.Find("sandbox_create")
	props := tool.InputSchema["properties"].(map[string]any)
	iso, ok := props["isolation"].(map[string]any)
	if !ok {
		t.Fatal("sandbox_create takes no isolation")
	}
	if enum, _ := iso["enum"].([]string); len(enum) != 2 || enum[0] != sandbox.IsolationGVisor || enum[1] != sandbox.IsolationTrusted {
		t.Fatalf("enum = %v", iso["enum"])
	}
	desc := iso["description"].(string)
	for _, want := range []string{"Leave this out: the sandbox then has the host's own isolation, which is gVisor where the host has it", "sandbox_list", "without gVisor", "kernel of the host", "take over the machine", "Never ask for it for code from an unknown source", "refuses it unless its administrator permits"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description lacks %q: %s", want, desc)
		}
	}
}

func TestAModelGetsATrustedSandboxOnlyWhereTheHostPermitsIt(t *testing.T) {
	k := newKit(t, 0)
	res := k.call("sandbox_create", obj{"isolation": "trusted"})
	if !res.IsError || res.Code != "not_permitted" || !strings.Contains(res.Text, "--allow-trusted") || len(res.Created) != 0 {
		t.Fatalf("on a host that does not permit it: %+v", res)
	}
	if n := len(k.d.Manager.List()); n != 0 {
		t.Fatalf("%d sandboxes after the refusal", n)
	}

	d, err := apitest.NewWith(t.TempDir(), apitest.Options{AllowTrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	k = &kit{t: t, Kit: &tools.Kit{Manager: d.Manager}, d: d}
	res = k.ok("sandbox_create", obj{"isolation": "trusted"})
	if len(res.Created) != 1 || !strings.Contains(res.Text, "trusted (no gVisor)") {
		t.Fatalf("on a host that permits it: %+v", res)
	}
	if sb, _ := d.Manager.Get(res.Created[0]); sb.Isolation != sandbox.IsolationTrusted {
		t.Fatalf("the sandbox is %q", sb.Isolation)
	}
	// The list a model reads says which one it is.
	plain := k.create()
	list := k.ok("sandbox_list", obj{}).Text
	for _, line := range strings.Split(list, "\n") {
		switch {
		case strings.HasPrefix(line, res.Created[0]) && !strings.Contains(line, "trusted (no gVisor)"),
			strings.HasPrefix(line, plain) && strings.Contains(line, "trusted"):
			t.Fatalf("the list does not tell the two apart:\n%s", list)
		}
	}
}

// After the daemon starts again without --allow-trusted, the list a model
// reads says that the trusted sandbox cannot come back on this daemon, and
// why: not that the next command brings it back. The other one says
// nothing of the kind.
func TestTheListSaysWhichSandboxCannotComeBack(t *testing.T) {
	dir := t.TempDir()
	before, err := apitest.NewWith(dir, apitest.Options{AllowTrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{t: t, Kit: &tools.Kit{Manager: before.Manager}, d: before}
	trusted := k.ok("sandbox_create", obj{"isolation": "trusted"}).Created[0]
	plain := k.create()

	d, err := apitest.NewWith(dir, apitest.Options{Engine: before.Engine})
	if err != nil {
		t.Fatal(err)
	}
	k = &kit{t: t, Kit: &tools.Kit{Manager: d.Manager}, d: d}
	list := k.ok("sandbox_list", obj{}).Text
	for _, line := range strings.Split(list, "\n") {
		switch {
		case strings.HasPrefix(line, trusted) && !strings.Contains(line, "cannot come back on this daemon: sandbox "+trusted+" is a trusted sandbox"),
			strings.HasPrefix(line, trusted) && !strings.Contains(line, "--allow-trusted"),
			strings.HasPrefix(line, plain) && strings.Contains(line, "cannot come back"):
			t.Fatalf("the list:\n%s", list)
		}
	}
	if !strings.Contains(list, trusted) || !strings.Contains(list, plain) {
		t.Fatalf("the list:\n%s", list)
	}
}
