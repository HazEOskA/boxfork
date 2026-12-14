//go:build linux && (amd64 || arm64)

package process

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// chainEnv makes the test binary the program of a sandbox that starts a new
// process at each step and lets the old one end: see chainMain. Its value
// "stubborn" also ignores each signal that a process can ignore.
const chainEnv = "BOXFORK_TEST_CHAIN"

// cwdFD is AT_FDCWD, as a value a system call takes.
var cwdFD = atFdcwd

func TestMain(m *testing.M) {
	switch os.Getenv(chainEnv) {
	case "":
	case "ipc":
		ipcMain(0o600)
		os.Exit(0)
	case "ipc-shared":
		ipcMain(0o666)
		os.Exit(0)
	default:
		chainMain()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// ipcMain makes one System V shared memory segment, one set of semaphores
// and one message queue, with the mode given, and a POSIX message queue,
// and says on its output what each call answered. Then it ends: the
// objects are not a process's, and they stay.
func ipcMain(mode uintptr) {
	const ipcCreat = 0o1000
	say := func(what string, r uintptr, errno syscall.Errno) {
		if errno != 0 {
			fmt.Printf("%s refused: %v\n", what, errno)
			return
		}
		fmt.Printf("%s made: %d\n", what, r)
	}
	r, _, errno := syscall.RawSyscall(syscall.SYS_SHMGET, 0, 4096, ipcCreat|mode)
	say("shm", r, errno)
	r, _, errno = syscall.RawSyscall(syscall.SYS_SEMGET, 0, 1, ipcCreat|mode)
	say("sem", r, errno)
	r, _, errno = syscall.RawSyscall(syscall.SYS_MSGGET, 0, ipcCreat|mode, 0)
	say("msg", r, errno)
	name := []byte("boxfork-test\x00")
	r, _, errno = syscall.RawSyscall6(syscall.SYS_MQ_OPEN, uintptr(unsafe.Pointer(&name[0])), uintptr(os.O_CREATE|os.O_RDWR), mode, 0, 0, 0)
	say("mq", r, errno)
}

// chainMain is the fork chain of a review, as fast as it was: the first
// process stays and ignores SIGCHLD, and each step is a copy of the one
// before it, made with clone(CLONE_PARENT), so that each step is a child of
// the first process and the kernel takes each one away as it ends: no step
// waits to be collected. A step adds a line to alive.log and ends at once.
//
// A list of the processes then holds at most one step, which is gone a
// moment later, and the next one is not on it. A step runs no Go code that
// needs the runtime: the copy has one thread, so it uses raw system calls
// only, on memory that the first process made.
func chainMain() {
	signal.Ignore(syscall.SIGCHLD)
	if os.Getenv(chainEnv) == "stubborn" {
		for sig := syscall.Signal(1); sig < 32; sig++ {
			if sig != syscall.SIGKILL && sig != syscall.SIGSTOP {
				signal.Ignore(sig)
			}
		}
	}
	f, err := os.OpenFile("alive.log", os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		os.Exit(1)
	}
	fd := f.Fd()
	line := []byte("x\n")
	stop := []byte("stop\x00")
	firstStep(fd, line, stop)
	for {
		if _, err := os.Stat("stop"); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// firstStep starts the first step, and returns in the first process only.
// What the copy runs is not watched by the race detector, as in the fork of
// the syscall package: its other threads are not in the copy.
//
//go:nosplit
//go:norace
func firstStep(fd uintptr, line, stop []byte) {
	if pid, _, errno := syscall.RawSyscall(syscall.SYS_CLONE, uintptr(syscall.SIGCHLD), 0, 0); errno == 0 && pid == 0 {
		chainSteps(fd, line, stop)
	}
}

// chainSteps is the work of each step. It never returns.
//
//go:nosplit
//go:norace
func chainSteps(fd uintptr, line, stop []byte) {
	for {
		syscall.RawSyscall(syscall.SYS_WRITE, fd, uintptr(unsafe.Pointer(&line[0])), uintptr(len(line)))
		if _, _, errno := syscall.RawSyscall6(syscall.SYS_FACCESSAT, uintptr(cwdFD), uintptr(unsafe.Pointer(&stop[0])), 0, 0, 0, 0); errno == 0 {
			syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 0, 0, 0)
		}
		pid, _, errno := syscall.RawSyscall(syscall.SYS_CLONE, uintptr(syscall.CLONE_PARENT|syscall.SIGCHLD), 0, 0)
		if errno == 0 && pid != 0 {
			syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 0, 0, 0)
		}
		// pid 0: this is the next step. An error: no process is free for
		// now, and this step goes on.
	}
}

// chainProgram puts the test binary where each sandbox of a test can run
// it, and gives a function that links it into the folder of a sandbox.
func chainProgram(t *testing.T) func(b *Box) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := dir + "/chain"
	if err := os.WriteFile(bin, body, 0o755); err != nil {
		t.Fatal(err)
	}
	return func(b *Box) string {
		t.Helper()
		at := b.Dir + "/chain"
		if err := os.Link(bin, at); err != nil {
			t.Fatal(err)
		}
		return at
	}
}
