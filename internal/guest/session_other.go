//go:build !linux && !darwin

package guest

import (
	"errors"
	"os"
	"syscall"
)

// A sandbox is Linux, so the helper never gives a terminal here. The
// functions keep the package building for the tests of the daemon on other
// machines, where a session without a terminal runs as on Linux.

var errNoTerminal = errors.New("the helper gives a terminal only on Linux and macOS")

func openTerminal(TermSize) (master, slave *os.File, err error) {
	return nil, nil, errNoTerminal
}

func terminalAttr() *syscall.SysProcAttr { return nil }

func resizeTerminal(*os.File, TermSize) error { return errNoTerminal }
