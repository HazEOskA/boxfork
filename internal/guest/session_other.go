//go:build !linux

package guest

import "io"

// sessionTerm stands for a terminal on a machine that is not Linux. A
// sandbox is Linux, so the helper never runs a session here; the type keeps
// the package building for the tests of the daemon on other machines.
type sessionTerm struct{}

// terminalOf gives no terminal here: every input is read as a stream.
func terminalOf(io.Reader) *sessionTerm { return nil }

func (*sessionTerm) raw() error     { return nil }
func (*sessionTerm) restore() error { return nil }
func (*sessionTerm) sized() bool    { return true }
