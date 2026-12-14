//go:build linux && (amd64 || arm64)

package guest

import (
	"bytes"
	"strings"
	"syscall"
	"testing"

	"boxfork/internal/kerneltest"
)

// As root, ipcrm would remove the objects of root, which are the machine's
// and not a sandbox's. It refuses, and it removes nothing.
func TestTheRemovalOfIPCObjectsRefusesRoot(t *testing.T) {
	needsRoot(t)
	const ipcCreat = 0o1000
	id, _, errno := syscall.RawSyscall(syscall.SYS_SHMGET, 0, 4096, ipcCreat|0o600)
	if errno != 0 {
		kerneltest.Absent(t, "this kernel makes no System V shared memory segment: %v", errno)
	}
	t.Cleanup(func() { syscall.Syscall(syscall.SYS_SHMCTL, id, ipcRmid, 0) })
	var said bytes.Buffer
	if rc := runIPCRemove(nil, &said); rc == 0 || !strings.Contains(said.String(), "refused as root") {
		t.Fatalf("as root the command gave %d and said %q", rc, said.String())
	}
	objs, err := IPCOf(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		if o.Kind == "shm" && o.ID == int(id) {
			return
		}
	}
	t.Fatalf("the segment %d of root is gone after the command refused: %v", id, objs)
}
