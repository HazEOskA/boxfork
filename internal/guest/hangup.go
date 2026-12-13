package guest

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// The hangup ends what a terminal session left running in the sandbox.
//
// A client that goes away does not end the program by itself: the engine
// keeps the terminal of the exec open after the daemon closes its
// connection to it, so nothing in the sandbox sees that the terminal is
// gone. The daemon thus sends the hangup, which is the signal a program
// gets when a real terminal goes away.
//
// The helper does the work, and not a line of shell: a shell line needs
// programs that an image does not have to have, and an image without them
// answered that it had ended a session when it had ended nothing.
//
// The daemon says which processes with one environment entry, such as
// "BOXFORK_SESSION=term_abc". One hangup is for one session: the daemon
// sends it when that session ends and its program does not.

// The first word of the answer of the hangup command.
const (
	// HangUpOK is followed by how many processes got the signal.
	HangUpOK = "OK"
	// HangUpErr is followed by the reason. The daemon must not read the
	// hangup as done after it.
	HangUpErr = "ERR"
)

// hangUpProcs sends the hangup in this sandbox and reports how many
// processes got it. It is a variable, and it holds the signal as well as
// the walk of /proc, so that a test on a machine that is not a sandbox
// stands in for the whole of it and signals nothing of that machine.
var hangUpProcs = func(mark string) (int, error) {
	return hangUpIn("/proc", os.Getpid(), mark, func(pid int) error {
		return syscall.Kill(pid, syscall.SIGHUP)
	})
}

// maxHangUpMark bounds the mark that the command reads from its input.
const maxHangUpMark = 4 << 10

// runHangUp sends the hangup and answers one line. The mark comes on the
// input, as one line, when the command line has none: the command line of
// an exec of Kubernetes is part of the request to the API server, which its
// audit log keeps. A helper of a build before 7 takes it on the command
// line only.
func runHangUp(args []string, in io.Reader, out, errOut io.Writer) int {
	var mark string
	switch {
	case len(args) == 1:
		mark = args[0]
	case len(args) == 0 && in != nil:
		line, _ := bufio.NewReaderSize(io.LimitReader(in, maxHangUpMark), maxHangUpMark).ReadString('\n')
		mark = strings.TrimRight(line, "\r\n")
	}
	if len(args) > 1 || mark == "" {
		fmt.Fprintln(errOut, "usage: guest hangup [<NAME>=<value>], with the mark on the input where the command line has none")
		return 2
	}
	name, value, ok := strings.Cut(mark, "=")
	if !ok || name == "" || value == "" {
		// A mark that names no session could match every process of the
		// sandbox, and the hangup would end the sandbox's own work.
		fmt.Fprintf(errOut, "guest: %q is not the environment entry of one session; it must be <NAME>=<value>\n", mark)
		return 2
	}
	n, err := hangUpProcs(mark)
	if err != nil {
		fmt.Fprintf(out, "%s %s\n", HangUpErr, strings.ReplaceAll(err.Error(), "\n", " "))
		return 1
	}
	fmt.Fprintf(out, "%s %d\n", HangUpOK, n)
	return 0
}

// hangUpIn sends the hangup to each process under dir whose environment has
// the entry mark, and reports how many got it.
//
// The first process is left alone, because the sandbox ends with it, and so
// is the caller, which carries the mark when the daemon runs this for a
// session of its own.
func hangUpIn(dir string, self int, mark string, kill func(pid int) error) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	n, seen := 0, false
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		seen = true
		if pid == 1 || pid == self {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name(), "environ"))
		if err != nil {
			// It ended between the listing and the read, or its environment
			// is another user's to read. Either way it is not ended here.
			continue
		}
		if !MarkedBy(environOf(raw), mark) {
			continue
		}
		if err := kill(pid); err != nil {
			// It ended between the read and the signal, which is what the
			// hangup wanted.
			continue
		}
		n++
	}
	if !seen {
		// A directory with no processes at all is not a process table.
		// Saying "nothing was left running" from it would be a guess.
		return 0, fmt.Errorf("%s lists no processes", dir)
	}
	return n, nil
}

// environOf reads the entries of an environ file, which a zero byte
// separates.
func environOf(raw []byte) []string {
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
}

// MarkedBy reports whether an environment holds the entry mark. It is how
// the hangup picks the processes of one terminal session: the daemon gives
// each session a mark such as "BOXFORK_SESSION=term_abc", and the program
// of the session carries it, as does every process that program starts.
//
// The helper matches the environment of a process with this, and the test
// engine matches the environment of a session with it as well, so that the
// two agree on what one hangup ends.
func MarkedBy(env []string, mark string) bool {
	return slices.Contains(env, mark)
}
