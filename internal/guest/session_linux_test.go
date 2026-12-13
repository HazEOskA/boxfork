//go:build linux

package guest

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// openPTY gives the two ends of a new terminal: the one a program of the
// sandbox gets, and the one the engine reads and writes.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("this machine gives no terminal: %v", err)
	}
	var unlock int32
	if err := ioctl(m.Fd(), syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		t.Fatal(err)
	}
	var n uint32
	if err := ioctl(m.Fd(), syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		t.Fatal(err)
	}
	s, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(); s.Close() })
	return m, s
}

// On a terminal, the spec is not echoed to the screen of the person, the
// terminal has its echo back before the program starts, and the program
// reads the size that the engine set after the start of the exec, not a
// terminal without a size.
func TestASessionOnATerminalHidesItsSpecAndWaitsForTheSize(t *testing.T) {
	if _, err := exec.LookPath("stty"); err != nil {
		t.Fatal("this test needs stty, which every Linux machine of the tests has")
	}
	master, slave := openPTY(t)
	cmd := sessionCmd(t)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	out := bufio.NewReader(master)
	if got := line(t, out); got != SessionReady {
		t.Fatalf("the first line is %q", got)
	}
	frame := specFrame(t, SessionSpec{Argv: []string{"sh", "-c", "stty size; stty -a"}})
	start := time.Now()
	if _, err := master.Write(frame); err != nil {
		t.Fatal(err)
	}
	// The size comes late, as the size of an exec of Kubernetes does.
	time.Sleep(300 * time.Millisecond)
	ws := struct{ Row, Col, X, Y uint16 }{Row: 33, Col: 111}
	if err := ioctl(master.Fd(), syscall.TIOCSWINSZ, unsafe.Pointer(&ws)); err != nil {
		t.Fatal(err)
	}
	// Nothing of the frame comes back before the second line.
	if got := line(t, out); got != SessionStart {
		t.Fatalf("after the frame the terminal showed %q, want only %q", got, SessionStart)
	}
	if waited := time.Since(start); waited < 250*time.Millisecond {
		t.Fatalf("the program started after %v, before the terminal had a size", waited)
	}
	var shown bytes.Buffer
	shown.ReadFrom(out) // until the program ends and the terminal closes
	cmd.Wait()
	text := shown.String()
	if !strings.Contains(text, "33 111") {
		t.Fatalf("the program read another size: %q", text)
	}
	fields := strings.Fields(text)
	echo := false
	for _, f := range fields {
		if f == "echo" {
			echo = true
		}
		if f == "-echo" || f == "-icanon" {
			t.Fatalf("the program got a terminal that is still raw: %q", text)
		}
	}
	if !echo {
		t.Fatalf("stty -a does not show the echo on: %q", text)
	}
}
