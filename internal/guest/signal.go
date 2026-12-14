package guest

import (
	"fmt"
	"io"
	"syscall"
)

// runSignal implements `guest signal STOP|CONT`: kill(-1) with that signal.
//
// The process isolation mode runs this as the user of a sandbox, through
// the launcher, to stop or to continue every process of that sandbox in
// one step. The kernel gives a kill to -1 to each process that the caller
// may signal, in one pass under the lock that a fork takes as well, and a
// fork that is under way when the signal comes is undone and made again
// after it. So a program that forks a new process at each step, and lets
// the old one end, cannot run past it, where a list of the processes and a
// signal to each one is always a step behind such a program. The caller is
// not signalled, and a user reaches only its own processes.
func runSignal(args []string, errOut io.Writer) int {
	var sig syscall.Signal
	switch {
	case len(args) == 1 && args[0] == "STOP":
		sig = syscall.SIGSTOP
	case len(args) == 1 && args[0] == "CONT":
		sig = syscall.SIGCONT
	default:
		fmt.Fprintln(errOut, "usage: guest signal STOP|CONT")
		return 2
	}
	// ESRCH: no process of the user is left to signal, which is the end
	// that was asked for.
	if err := syscall.Kill(-1, sig); err != nil && err != syscall.ESRCH {
		fmt.Fprintf(errOut, "guest signal: %v\n", err)
		return 1
	}
	return 0
}
