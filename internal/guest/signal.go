package guest

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// runSignal implements `guest signal STOP|CONT|KILL`: kill(-1) with that signal.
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
	case len(args) == 1 && args[0] == "KILL":
		sig = syscall.SIGKILL
	default:
		fmt.Fprintln(errOut, "usage: guest signal STOP|CONT|KILL")
		return 2
	}
	if err := mayStopAll(os.Geteuid()); err != nil {
		fmt.Fprintf(errOut, "guest signal: %v\n", err)
		return 1
	}
	// ESRCH: no process of the user is left to signal, which is the end
	// that was asked for.
	if err := syscall.Kill(-1, sig); err != nil && err != syscall.ESRCH {
		fmt.Fprintf(errOut, "guest signal: %v\n", err)
		return 1
	}
	return 0
}

// mayStopAll refuses root. A kill to -1 from root reaches every process of
// the container, the daemon too, and the launcher always drops to the user
// of a sandbox before it starts this command. So root here means that
// something started the command in another way, and it must do nothing.
func mayStopAll(euid int) error {
	if euid == 0 {
		return errors.New("refused as root: a signal to each process is for the user of one sandbox only")
	}
	return nil
}
