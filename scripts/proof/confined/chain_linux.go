//go:build linux && (amd64 || arm64)

package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
	"unsafe"
)

// chain runs a fork chain until it is killed. The first process stays and
// ignores SIGCHLD. Each step is a copy of the step before it, made with
// clone(CLONE_PARENT), so each step is a child of the first process, and
// the kernel takes each one away as it ends. A step adds a line to the file
// and ends at once, after it made the next step.
//
// A list of the processes holds at most one step, which ends a moment
// later, and the next step is not on it. A daemon that lists the processes
// of a sandbox and kills each one is a step behind such a program. Where
// stubborn, the chain also ignores each signal that a process can ignore.
func chain(path string, stubborn bool) error {
	signal.Ignore(syscall.SIGCHLD)
	if stubborn {
		for sig := syscall.Signal(1); sig < 32; sig++ {
			if sig != syscall.SIGKILL && sig != syscall.SIGSTOP {
				signal.Ignore(sig)
			}
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	firstStep(f.Fd(), []byte("x\n"))
	for {
		time.Sleep(time.Hour)
	}
}

// firstStep starts the first step, and returns in the first process only.
// A step runs no Go code that needs the runtime: the copy has one thread,
// so it uses raw system calls only, on memory that the first process made.
//
//go:nosplit
//go:norace
func firstStep(fd uintptr, line []byte) {
	if pid, _, errno := syscall.RawSyscall(syscall.SYS_CLONE, uintptr(syscall.SIGCHLD), 0, 0); errno == 0 && pid == 0 {
		chainSteps(fd, line)
	}
}

// chainSteps is the work of each step. It never returns.
//
//go:nosplit
//go:norace
func chainSteps(fd uintptr, line []byte) {
	for {
		syscall.RawSyscall(syscall.SYS_WRITE, fd, uintptr(unsafe.Pointer(&line[0])), uintptr(len(line)))
		pid, _, errno := syscall.RawSyscall(syscall.SYS_CLONE, uintptr(syscall.CLONE_PARENT|syscall.SIGCHLD), 0, 0)
		if errno == 0 && pid != 0 {
			syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 0, 0, 0)
		}
		// pid 0: this is the next step. An error: no process is free for
		// now, and this step goes on.
	}
}

// makeIPC makes one System V shared memory segment, one set of semaphores
// and one message queue, for its own user alone, and says the number of
// each. They are not a process's: they stay after it ends.
func makeIPC() error {
	const ipcCreat = 0o1000
	var ids []uintptr
	for _, call := range []struct {
		trap, a1, a2, a3 uintptr
	}{
		{syscall.SYS_SHMGET, 0, 4096, ipcCreat | 0o600},
		{syscall.SYS_SEMGET, 0, 1, ipcCreat | 0o600},
		{syscall.SYS_MSGGET, 0, ipcCreat | 0o600, 0},
	} {
		id, _, errno := syscall.RawSyscall(call.trap, call.a1, call.a2, call.a3)
		if errno != 0 {
			return errno
		}
		ids = append(ids, id)
	}
	fmt.Printf("ipc: made shm %d sem %d msg %d\n", ids[0], ids[1], ids[2])
	return nil
}
