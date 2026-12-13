package guest

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// The hangup finds the helper of a session by the mark, as it finds the
// program: the helper runs itself again with the environment of the
// session, so the mark is in /proc/<pid>/environ of the helper. A helper
// that the hangup misses stays in the pod for good.
func TestTheHangUpFindsTheHelperOfASession(t *testing.T) {
	const mark = SessionMark + "=term_hangupfinds"
	pidFile := filepath.Join(t.TempDir(), "pid")
	d := startSession(t, SessionSpec{
		Argv: []string{"sh", "-c", "echo $$ >" + pidFile + "; exec sleep 60"},
		Env:  map[string]string{SessionMark: "term_hangupfinds"},
	})
	prog := pidIn(t, pidFile)
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(d.cmd.Process.Pid) + "/environ")
	if err != nil {
		t.Fatal(err)
	}
	if !MarkedBy(environOf(raw), mark) {
		t.Fatalf("the environment of the helper %d has no %s", d.cmd.Process.Pid, mark)
	}
	var hung []int
	n, err := hangUpIn("/proc", os.Getpid(), mark, func(pid int) error {
		hung = append(hung, pid)
		return syscall.Kill(pid, syscall.SIGHUP)
	})
	if err != nil || n < 2 {
		t.Fatalf("the hangup reached %d processes (%v, %v), want the helper and its program", n, hung, err)
	}
	helper := false
	for _, pid := range hung {
		helper = helper || pid == d.cmd.Process.Pid
	}
	if !helper {
		t.Fatalf("the hangup reached %v and not the helper %d", hung, d.cmd.Process.Pid)
	}
	d.waitEnd(5 * time.Second)
	if !gone(prog, time.Second) {
		t.Fatal("the program of the session runs on after the hangup")
	}
}
