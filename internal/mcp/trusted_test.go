package mcp_test

import (
	"strings"
	"testing"
)

// Over MCP a model sees what a trusted sandbox is before it can ask for
// one, and a host that does not permit it refuses it, with the reason.
func TestOverMCPATrustedSandboxIsDescribedAndRefusedWhereTheHostDoesNotPermitIt(t *testing.T) {
	a := connect(t, nil)
	list := a.ask("tools/list", nil)["result"].(obj)["tools"].([]any)
	var desc string
	for _, tool := range list {
		tool := tool.(obj)
		if tool["name"] == "sandbox_create" {
			props := tool["inputSchema"].(obj)["properties"].(obj)
			iso, _ := props["isolation"].(obj)
			desc, _ = iso["description"].(string)
		}
	}
	if !strings.Contains(desc, "without gVisor") || !strings.Contains(desc, "Never ask for it for code from an unknown source") {
		t.Fatalf("the model is not told what trusted means: %q", desc)
	}
	text, isErr := a.tool("sandbox_create", obj{"isolation": "trusted"})
	if !isErr || !strings.Contains(text, "--allow-trusted") {
		t.Fatalf("sandbox_create with isolation trusted: %v %s", isErr, text)
	}
	if n := len(a.d.Manager.List()); n != 0 {
		t.Fatalf("%d sandboxes after the refusal", n)
	}
}
