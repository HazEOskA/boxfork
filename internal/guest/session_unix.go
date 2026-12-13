//go:build linux || darwin

package guest

import (
	"os"
	"syscall"
	"unsafe"
)

// openTerminal opens a new terminal of size: the end that the helper reads
// and writes, and the end that the program gets.
func openTerminal(size TermSize) (master, slave *os.File, err error) {
	master, slave, err = openPTY()
	if err != nil {
		return nil, nil, err
	}
	// After the open of the second end: macOS gives no size to a terminal
	// that is open at one end only.
	if err := resizeTerminal(master, size); err != nil {
		master.Close()
		slave.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// terminalAttr makes the program the leader of a session of its own, with
// its terminal as the terminal of that session, as a login gives it.
func terminalAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
}

// resizeTerminal sets the size of the terminal that t is an end of. The
// program gets SIGWINCH.
func resizeTerminal(t *os.File, size TermSize) error {
	ws := struct{ Row, Col, X, Y uint16 }{Row: size.Rows, Col: size.Cols}
	return control(t, func(fd uintptr) error {
		return ioctl(fd, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
	})
}

// control runs f on the descriptor of t. It does not take the descriptor
// out of the poller, as Fd does, so a close still ends a read or a write
// that waits on it.
func control(t *os.File, f func(fd uintptr) error) error {
	rc, err := t.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := rc.Control(func(fd uintptr) { ferr = f(fd) }); err != nil {
		return err
	}
	return ferr
}

func ioctl(fd, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}
