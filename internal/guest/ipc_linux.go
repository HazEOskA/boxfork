//go:build linux && (amd64 || arm64)

package guest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// IPCObject is a System V IPC object: a shared memory segment, a set of
// semaphores or a message queue. Such an object is not a process's: it
// stays after every process of its user has ended, until something removes
// it, and the user that owns it may use it.
type IPCObject struct {
	// Kind is "shm", "sem" or "msg".
	Kind string
	ID   int
}

// ipcKinds are the kinds of System V IPC object: the file of /proc/sysvipc
// that lists them, the name its head gives their number, and the call that
// removes one by its number.
var ipcKinds = []struct {
	file, id string
	remove   func(id int) syscall.Errno
}{
	{"shm", "shmid", func(id int) syscall.Errno {
		_, _, errno := syscall.Syscall(syscall.SYS_SHMCTL, uintptr(id), ipcRmid, 0)
		return errno
	}},
	{"sem", "semid", func(id int) syscall.Errno {
		_, _, errno := syscall.Syscall6(syscall.SYS_SEMCTL, uintptr(id), 0, ipcRmid, 0, 0, 0)
		return errno
	}},
	{"msg", "msqid", func(id int) syscall.Errno {
		_, _, errno := syscall.Syscall(syscall.SYS_MSGCTL, uintptr(id), ipcRmid, 0)
		return errno
	}},
}

// ipcRmid is IPC_RMID: the command that removes a System V IPC object.
const ipcRmid = 0

// IPCOf lists the System V IPC objects that a user owns or made, in the IPC
// namespace of the caller. A kernel without System V IPC has no lists, and
// no objects.
func IPCOf(uid int) ([]IPCObject, error) {
	var out []IPCObject
	for _, k := range ipcKinds {
		b, err := os.ReadFile("/proc/sysvipc/" + k.file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		lines := strings.Split(string(b), "\n")
		head := strings.Fields(lines[0])
		at, owner, maker := slices.Index(head, k.id), slices.Index(head, "uid"), slices.Index(head, "cuid")
		if at < 0 || owner < 0 || maker < 0 {
			return nil, fmt.Errorf("/proc/sysvipc/%s has a head that is not known: %q", k.file, lines[0])
		}
		for _, line := range lines[1:] {
			f := strings.Fields(line)
			if len(f) <= max(at, owner, maker) {
				continue
			}
			if f[owner] != strconv.Itoa(uid) && f[maker] != strconv.Itoa(uid) {
				continue
			}
			id, err := strconv.Atoi(f[at])
			if err != nil {
				return nil, fmt.Errorf("/proc/sysvipc/%s: %q is not a number", k.file, f[at])
			}
			out = append(out, IPCObject{Kind: k.file, ID: id})
		}
	}
	return out, nil
}

// runIPCRemove implements `guest ipcrm`: it removes each System V IPC
// object that the user it runs as owns or made. The kernel lets the owner
// and the maker of an object remove it, and root only with a right that a
// container of Docker's default rights does not have, so the process
// isolation mode starts this as the user of a sandbox, through the
// launcher. A shared memory segment that a process of another user still
// has attached goes when that process lets it go.
func runIPCRemove(args []string, errOut io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(errOut, "usage: guest ipcrm")
		return 2
	}
	uid := os.Geteuid()
	if uid == 0 {
		fmt.Fprintln(errOut, "guest ipcrm: refused as root: it removes the objects of the user of one sandbox only")
		return 1
	}
	objs, err := IPCOf(uid)
	if err != nil {
		fmt.Fprintf(errOut, "guest ipcrm: %v\n", err)
		return 1
	}
	failed := false
	for _, o := range objs {
		for _, k := range ipcKinds {
			if k.file != o.Kind {
				continue
			}
			// EINVAL and EIDRM: it is gone already.
			if errno := k.remove(o.ID); errno != 0 && errno != syscall.EINVAL && errno != syscall.EIDRM {
				fmt.Fprintf(errOut, "guest ipcrm: removing %s %d: %v\n", o.Kind, o.ID, errno)
				failed = true
			}
		}
	}
	if failed {
		return 1
	}
	return 0
}
