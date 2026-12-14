//go:build linux && (amd64 || arm64)

package process

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"boxfork/internal/guest"
)

// check reports whether this machine can keep sandboxes apart this way,
// and says what is missing where it cannot.
func check() (Facts, error) {
	var f Facts
	if uid := os.Geteuid(); uid != 0 {
		return f, fmt.Errorf("the process isolation mode needs this daemon to be root in its container, because it gives each sandbox a Linux user of its own; it runs as user %d", uid)
	}
	abi, err := guest.LandlockABI()
	if err != nil {
		return f, fmt.Errorf("the process isolation mode needs Landlock, which keeps each sandbox to its own folder: %w", err)
	}
	if err := guest.SeccompOK(); err != nil {
		return f, fmt.Errorf("the process isolation mode needs a seccomp filter, which refuses the system calls a sandbox does not need: %w", err)
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		return f, fmt.Errorf("the process isolation mode needs /proc mounted, which is how it finds a sandbox's processes again: %w", err)
	}
	// Measured, not read off the ABI: a kernel can report an ABI, take a
	// ruleset without a word and hold nothing to it.
	held, err := guest.Enforces()
	if err != nil {
		return f, err
	}
	if !held.Files {
		why := held.Why
		if why == "" {
			why = "a read of a path no rule allowed was not refused"
		}
		return f, fmt.Errorf("this kernel reports Landlock ABI %d but does not hold a process to it: %s. The process isolation mode rests on Landlock to keep each sandbox to its own folder, so it will not start here", abi, why)
	}
	f.LandlockABI = abi
	f.Ports = held.Ports
	f.PortsWhy = held.Why
	f.Kernel = kernelRelease()
	return f, nil
}

// becomeSubreaper has the kernel give this daemon the processes of a
// sandbox that lose their parent, instead of the first process of the
// container.
//
// A command of a sandbox is a child of the daemon, so a program it leaves
// running behind it is an orphan the moment the command ends. Such a
// process would wait to be collected for as long as something holds its
// place, and a process waiting to be collected still counts against the
// sandbox's limit of processes: a sandbox that ran many commands would
// stop being able to start one. The daemon collects them; see reapStrays.
func becomeSubreaper() error {
	if _, _, errno := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0, 0, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// prSetChildSubreaper asks the kernel for that; Go's syscall package
// leaves the number out.
const prSetChildSubreaper = 36

func kernelRelease() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(b))
}

// machineArch is the architecture of the machine, named as a container
// image names it, so that the right sandbox helper is chosen for it.
func machineArch() string { return runtime.GOARCH }

// uidMap is how the container the daemon runs in maps users. A container
// outside a user namespace maps them all.
func uidMap() (string, error) {
	b, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return "", fmt.Errorf("reading which users this container maps: %w", err)
	}
	return string(b), nil
}

// proc is one process of the machine.
type proc struct {
	pid int
	uid int
	// started is the moment the kernel says the process started, in its own
	// ticks. A pid alone names no process for long: the kernel gives the
	// number again once the process is gone.
	started uint64
	zombie  bool
}

// readProc reads one process. A process that ended between the listing and
// the read is not there.
func readProc(pid int) (proc, error) {
	p := proc{pid: pid}
	st, err := os.Stat("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return p, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return p, errors.New("this system does not say who a process belongs to")
	}
	p.uid = int(sys.Uid)
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return p, err
	}
	p.started, p.zombie, err = statFields(stat)
	return p, err
}

// statFields reads the moment a process started and whether it has ended
// and only waits to be collected. The name of the program is in brackets
// and may hold anything, brackets and spaces included, so the fields are
// counted from the last bracket.
func statFields(stat []byte) (started uint64, zombie bool, err error) {
	end := strings.LastIndex(string(stat), ")")
	if end < 0 {
		return 0, false, errors.New("this process's entry in /proc is not what /proc writes")
	}
	f := strings.Fields(string(stat[end+1:]))
	// After the brackets the fields are the state, and then the rest; the
	// moment it started is the twentieth of them.
	if len(f) < 20 {
		return 0, false, errors.New("this process's entry in /proc is too short to say when it started")
	}
	started, err = strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("reading when this process started: %w", err)
	}
	return started, f[0] == "Z", nil
}

// procsOf returns the processes of a user, the ones that only wait to be
// collected included: such a process still holds the user, so the user is
// not free.
func procsOf(uid int) ([]proc, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []proc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		p, err := readProc(pid)
		if err != nil || p.uid != uid {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// userBusy reports whether any process of the machine runs as this user. A
// user is never given to a sandbox while one does: that process would get
// the new sandbox's files and signals.
func userBusy(uid int) (bool, error) {
	ps, err := procsOf(uid)
	if err != nil || len(ps) > 0 {
		return len(ps) > 0, err
	}
	// An object of System V IPC that its last sandbox left holds the user
	// too: see dropIPC.
	objs, err := guest.IPCOf(uid)
	return len(objs) > 0, err
}

// alive reports whether the box's first process is the one that was
// started and still runs.
func (b *Box) alive() bool {
	n := b.now()
	return n.alive(b.UID)
}

// alive reports whether the first process of a box of user uid, as it was
// at that moment, is the one that was started and still runs.
func (n boxNow) alive(uid int) bool {
	if n.pid == 0 {
		return false
	}
	p, err := readProc(n.pid)
	if err != nil {
		return false
	}
	return !p.zombie && p.uid == uid && p.started == n.started
}

// signalUser sends a signal to every process of a user. It reports how
// many got it.
func signalUser(uid int, sig syscall.Signal) (int, error) {
	ps, err := procsOf(uid)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range ps {
		if p.zombie {
			continue
		}
		if err := syscall.Kill(p.pid, sig); err == nil {
			n++
		}
	}
	return n, nil
}

// runningOf describes each process of a user that is not stopped and has
// not ended: its number, its name and the state that /proc gives it.
func runningOf(uid int) ([]string, error) {
	ps, err := procsOf(uid)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range ps {
		if p.zombie {
			continue
		}
		name, state := procNameState(p.pid)
		if state == "" || state == "T" || state == "t" || state == "Z" || state == "X" {
			continue
		}
		// A process in the kernel's uninterruptible wait, such as the
		// parent of a vfork whose child stopped, runs no code of its own
		// until the wait ends, and it then stops before it does: the stop
		// is pending.
		if state == "D" && stopPending(p.pid) {
			continue
		}
		out = append(out, fmt.Sprintf("%d (%s) in state %s", p.pid, name, state))
	}
	return out, nil
}

// stopPending reports whether SIGSTOP waits to be delivered to a process:
// its bit is set in the signals pending for the process or for its group.
func stopPending(pid int) bool {
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(status), "\n") {
		name, mask, ok := strings.Cut(line, ":")
		if !ok || (name != "SigPnd" && name != "ShdPnd") {
			continue
		}
		bits, err := strconv.ParseUint(strings.TrimSpace(mask), 16, 64)
		if err == nil && bits&(1<<(uint(syscall.SIGSTOP)-1)) != 0 {
			return true
		}
	}
	return false
}

// procNameState reads the name and the state of a process from /proc, or
// two empty strings for a process that is gone.
func procNameState(pid int) (name, state string) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", ""
	}
	open, end := strings.Index(string(stat), "("), strings.LastIndex(string(stat), ")")
	if open < 0 || end < open {
		return "", ""
	}
	f := strings.Fields(string(stat[end+1:]))
	if len(f) == 0 {
		return "", ""
	}
	return string(stat[open+1 : end]), f[0]
}

// killUser ends every process of a user and waits until none of them can
// run. The folder of a sandbox is only deleted once this has answered: a
// process that ran on would write into the next sandbox's folder.
//
// The kill is killAll: one kill to every process of the user in one step
// that a fork cannot race (signalAs). A list of the processes and a kill to
// each one is a step behind a program that starts a new process at each
// step and lets the old one end. The list then holds the old one, which has
// ended, and the new one runs on. So a pass that sees no process running is
// only an answer after a killAll that worked. Where killAll cannot start,
// as where the table of processes is full, each pass also kills what the
// list shows, and the wait ends with an error.
//
// A process that has ended and only waits to be collected may remain, and
// this does not wait for it: its parent collects it, and where that parent
// is this daemon the collecting is a moment away. Such a process cannot
// write anything, so the folder is safe to delete. It does still hold its
// user, which userBusy says and nextUID respects, so the user goes to a
// later sandbox only once it is really gone.
//
// One that this daemon did not start itself is collected here at once. One
// that it did start is left to the wait where it was started, which reads
// its exit status: a reset kills a sandbox's processes while its commands
// are still waited for, and each of them has to be told it was killed.
func killUser(uid int, wait time.Duration, tick func() <-chan time.Time, killAll func() error) error {
	deadline := time.Now().Add(wait)
	for {
		failed := killAll()
		if failed != nil {
			if _, err := signalUser(uid, syscall.SIGKILL); err != nil {
				return err
			}
		}
		ps, err := procsOf(uid)
		if err != nil {
			return err
		}
		live := 0
		for _, p := range ps {
			if !p.zombie {
				live++
				continue
			}
			collect(p.pid)
		}
		if live == 0 && failed == nil {
			return nil
		}
		if time.Now().After(deadline) {
			if failed != nil {
				return fmt.Errorf("the processes of user %d could not be ended in one step, so a process of it may still run: %w", uid, failed)
			}
			return fmt.Errorf("%d processes of user %d would not end", live, uid)
		}
		<-tick()
	}
}

// machineAccounts are the users and the groups of the accounts in the
// machine's own lists; see accounts. A list that is not there names no
// account. A list that is there and cannot be read is a refusal: the
// daemon cannot tell which users are an account's, and a sandbox given one
// would own that account's files.
func machineAccounts() (map[int]bool, error) {
	var lists [2]string
	for i, path := range []string{"/etc/passwd", "/etc/group"} {
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("reading %s, which says which users and groups the accounts of this machine have: %w", path, err)
		}
		lists[i] = string(b)
	}
	return accounts(lists[0], lists[1]), nil
}

// addUser puts a sandbox's user in the machine's own lists, so that a
// program in the sandbox that asks who it is gets an answer. The processes
// need no entry to run as the user: the kernel takes a number. A machine
// whose lists cannot be written is reported and carried on with.
func addUser(name string, uid, gid int, dir string) error {
	if err := appendLine("/etc/group", name+":", fmt.Sprintf("%s:x:%d:\n", name, gid)); err != nil {
		return err
	}
	return appendLine("/etc/passwd", name+":", fmt.Sprintf("%s:x:%d:%d:boxfork sandbox:%s:/usr/sbin/nologin\n", name, uid, gid, dir))
}

// delUser takes the user out of those lists again.
func delUser(name string) error {
	if err := appendLine("/etc/group", name+":", ""); err != nil {
		return err
	}
	return appendLine("/etc/passwd", name+":", "")
}

// appendLine rewrites one of the machine's lists: every line that does not
// start with prefix, and then line. An empty line only takes the old one
// out. The file is written anew and moved into place, so a daemon that
// stops in the middle of it leaves the list it had.
func appendLine(path, prefix, line string) error {
	old, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	var b strings.Builder
	for _, l := range strings.Split(string(old), "\n") {
		if l == "" || strings.HasPrefix(l, prefix) {
			continue
		}
		b.WriteString(l)
		b.WriteString("\n")
	}
	b.WriteString(line)
	st, err := os.Stat(path)
	mode := fs.FileMode(0o644)
	if err == nil {
		mode = st.Mode().Perm()
	}
	tmp := path + ".boxfork"
	if err := os.WriteFile(tmp, []byte(b.String()), mode); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("putting %s in place: %w", path, err)
	}
	return nil
}

// copyTree copies a directory and everything under it, and gives what it
// writes to a user. It is how a snapshot of a sandbox is taken and how a
// sandbox is made from one: in this mode a snapshot is a copy of a folder.
// A fork, a reset, a suspension and the copy that Tag makes are snapshots
// too, so each copy of a tree that this engine makes is this one.
//
// A socket or a device file is left out: neither holds anything to copy,
// and a sandbox may make neither.
//
// The source can be the folder of a sandbox, whose programs change it while
// the copy runs. The stop before a snapshot holds each process of the
// sandbox, and a process can still slip past it. So the copy reads no path
// of the source twice: it opens the top directory one time, and each name
// below through the descriptor of its own directory, with O_NOFOLLOW. A
// directory or a file that a program swapped for a link is a link when the
// copy opens it, and the copy follows no link: it copies the link as a link.
// So the copy reads nothing outside the tree, whatever the source does, and
// a file of the daemon, such as its API key, cannot get into a snapshot.
func copyTree(from, to string, uid, gid int) error {
	fd, err := syscall.Open(from, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return &fs.PathError{Op: "open", Path: from, Err: err}
	}
	top := os.NewFile(uintptr(fd), from)
	defer top.Close()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return &fs.PathError{Op: "stat", Path: from, Err: err}
	}
	if err := os.MkdirAll(to, fs.FileMode(st.Mode).Perm()); err != nil {
		return err
	}
	if err := os.Lchown(to, uid, gid); err != nil {
		return err
	}
	if err := copyDir(top, to, uid, gid); err != nil {
		return err
	}
	// Last, as for each directory: each file made in it changed its time.
	return setTimes(to, &st, false)
}

// copyDir copies what a directory of the source holds, by its descriptor.
func copyDir(dir *os.File, to string, uid, gid int) error {
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir.Name(), err)
	}
	for _, name := range names {
		if err := copyEntry(dir, name, filepath.Join(to, name), uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// copyEntry copies one name of a directory of the source. A name that is
// gone, or that is no longer what it was a moment before, is left out: a
// sandbox's own files change under a copy of them, and what is gone is
// gone.
func copyEntry(dir *os.File, name, target string, uid, gid int) error {
	dfd := int(dir.Fd())
	at := filepath.Join(dir.Name(), name)
	// What the name is now, without following it.
	pfd, err := syscall.Openat(dfd, name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err == syscall.ENOENT {
		return nil
	}
	if err != nil {
		return &fs.PathError{Op: "open", Path: at, Err: err}
	}
	var st syscall.Stat_t
	err = syscall.Fstat(pfd, &st)
	syscall.Close(pfd)
	if err != nil {
		return &fs.PathError{Op: "stat", Path: at, Err: err}
	}
	perm := fs.FileMode(st.Mode).Perm()
	switch st.Mode & syscall.S_IFMT {
	case syscall.S_IFDIR:
		sfd, err := syscall.Openat(dfd, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if gone(err) {
			return nil
		}
		if err != nil {
			return &fs.PathError{Op: "open", Path: at, Err: err}
		}
		sub := os.NewFile(uintptr(sfd), at)
		defer sub.Close()
		if err := os.MkdirAll(target, perm); err != nil {
			return err
		}
		if err := copyDir(sub, target, uid, gid); err != nil {
			return err
		}
	case syscall.S_IFLNK:
		dest, err := readlinkat(dfd, name)
		if gone(err) || err == syscall.EINVAL {
			// Gone, or no longer a link.
			return nil
		}
		if err != nil {
			return &fs.PathError{Op: "readlink", Path: at, Err: err}
		}
		os.Remove(target)
		if err := os.Symlink(dest, target); err != nil {
			return err
		}
	case syscall.S_IFREG:
		ffd, err := syscall.Openat(dfd, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if gone(err) {
			return nil
		}
		if err != nil {
			return &fs.PathError{Op: "open", Path: at, Err: err}
		}
		in := os.NewFile(uintptr(ffd), at)
		defer in.Close()
		// The type of what was opened, which a swap since the look above
		// can have changed: a pipe here would hold the copy for ever.
		if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
			return nil
		}
		if err := copyFile(in, target, perm); err != nil {
			return err
		}
	default:
		return nil
	}
	if err := os.Lchown(target, uid, gid); err != nil {
		return err
	}
	return setTimes(target, &st, st.Mode&syscall.S_IFMT == syscall.S_IFLNK)
}

// setTimes gives a file of the copy the time of access and the time of
// change of its source, as a build tool that reads them expects. A link
// gets them itself, and the file that it names keeps its own.
func setTimes(path string, st *syscall.Stat_t, link bool) error {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	times := [2]syscall.Timespec{st.Atim, st.Mtim}
	flags := 0
	if link {
		flags = atSymlinkNofollow
	}
	dirfd := atFdcwd
	if _, _, errno := syscall.Syscall6(syscall.SYS_UTIMENSAT, uintptr(dirfd), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&times[0])), uintptr(flags), 0, 0); errno != 0 {
		return &fs.PathError{Op: "utimensat", Path: path, Err: errno}
	}
	return nil
}

// gone reports whether an open failed because the name is gone or is no
// longer what it was: a link where a directory or a file was, or a file
// where a directory was.
func gone(err error) bool {
	return err == syscall.ENOENT || err == syscall.ELOOP || err == syscall.ENOTDIR
}

// readlinkat reads a link by the descriptor of its directory.
func readlinkat(dirfd int, name string) (string, error) {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 4096)
	n, _, errno := syscall.Syscall6(syscall.SYS_READLINKAT, uintptr(dirfd), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	if errno != 0 {
		return "", errno
	}
	return string(buf[:n]), nil
}

// atSymlinkNofollow is AT_SYMLINK_NOFOLLOW of utimensat: the times of the
// link itself.
const atSymlinkNofollow = 0x100

// atFdcwd is AT_FDCWD: a path that is not below a descriptor.
const atFdcwd = -100

// oPath is O_PATH: a descriptor that names a file without opening it, so
// that the copy can ask what a name is without following it.
const oPath = 0x200000

func copyFile(in *os.File, to string, mode fs.FileMode) error {
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// chownTree gives a directory and everything under it to a user.
func chownTree(dir string, uid, gid int) error {
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if err := os.Lchown(path, uid, gid); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	})
}

// reapStrays collects the processes that lost their parent and were given
// to this daemon, which happens where the daemon is the first process of
// its container. Only a process this daemon did not start itself is
// collected here (see collect): one it started is waited for where it was
// started, and collecting it here would take that answer away.
//
// The pass over /proc holds no lock: a start of a process waits for the
// look-up and the wait of one process that has ended, and not for a read of
// the whole table of processes.
func reapStrays() {
	self := os.Getpid()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self || started.has(pid) {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		if _, zombie, err := statFields(stat); err != nil || !zombie {
			continue
		}
		if ppidOf(stat) != self {
			continue
		}
		collect(pid)
	}
}

// ppidOf reads a process's parent out of its entry in /proc.
func ppidOf(stat []byte) int {
	end := strings.LastIndex(string(stat), ")")
	if end < 0 {
		return 0
	}
	f := strings.Fields(string(stat[end+1:]))
	if len(f) < 2 {
		return 0
	}
	ppid, err := strconv.Atoi(f[1])
	if err != nil {
		return 0
	}
	return ppid
}
