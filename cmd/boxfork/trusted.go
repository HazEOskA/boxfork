package main

import (
	"fmt"

	"boxfork/internal/engine"
	"boxfork/internal/sandbox"
)

// trustedRuntime is the runtime that a trusted sandbox runs under: the
// engine's default, which is a plain container runtime such as runc or
// crun. An engine set to run every container under gVisor gets runc, where
// it has it: a trusted sandbox that ran under gVisor would not run what it
// is for, and would say it is something it is not.
func trustedRuntime(info engine.Info) (string, error) {
	switch info.DefaultRuntime {
	case "":
		return "runc", nil
	case sandbox.RuntimeGVisor:
		if !info.HasRuntime("runc") {
			return "", fmt.Errorf("--allow-trusted needs a plain container runtime for trusted sandboxes, and the container engine runs every container with %s and offers no runc", sandbox.RuntimeGVisor)
		}
		return "runc", nil
	}
	return info.DefaultRuntime, nil
}
