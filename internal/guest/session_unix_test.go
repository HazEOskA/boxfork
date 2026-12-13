//go:build linux || darwin

package guest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A program that asks for a terminal gets one of the helper, of the size
// of the spec: the exec has no terminal of its own. Its bytes go in frames
// like those of a program without one, and the terminal does what a
// terminal does: it echoes what is typed and turns a line end into two
// characters.
func TestASessionGivesItsProgramATerminalOfTheSpecsSize(t *testing.T) {
	d := startSession(t, SessionSpec{
		Argv: []string{"sh", "-c", `stty size; read line; echo "got:$line"; exit 6`},
		Env:  map[string]string{"TERM": "xterm"},
		Term: &TermSize{Cols: 111, Rows: 33},
	})
	d.send(FrameStdin, []byte("hello\n"))
	out, errOut, code := d.untilExit()
	if code != 6 {
		t.Fatalf("the status is %d, want 6; the terminal showed %q", code, out)
	}
	if errOut != "" {
		t.Fatalf("a terminal joins the two outputs, but the error output got %q", errOut)
	}
	for _, want := range []string{"33 111\r\n", "hello\r\n", "got:hello\r\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the terminal showed %q, without %q", out, want)
		}
	}
	d.send(FrameExitRead, nil)
	if got := statusOf(t, d.waitEnd(5 * time.Second)); got != 6 {
		t.Fatalf("the command ended with %d", got)
	}
}

// A resize reaches the terminal of the program, which reads its new size.
func TestASessionResizesTheTerminalOfItsProgram(t *testing.T) {
	d := startSession(t, SessionSpec{
		Argv: []string{"sh", "-c", `stty size; read line; stty size`},
		Term: &TermSize{Cols: 80, Rows: 24},
	})
	before := d.shown("24 80\r\n")
	size, _ := json.Marshal(TermSize{Cols: 100, Rows: 30})
	d.send(FrameResize, size)
	d.send(FrameStdin, []byte("\n"))
	out, _, code := d.untilExit()
	if code != 0 || !strings.Contains(out, "30 100\r\n") {
		out = before + out
		t.Fatalf("the terminal showed %q with status %d, want the size after the resize", out, code)
	}
}

// The end of the input is no end on a terminal: that is a character, which
// the client types. The program reads on.
func TestASessionOnATerminalIgnoresTheEndOfTheInput(t *testing.T) {
	d := startSession(t, SessionSpec{
		Argv: []string{"sh", "-c", `read line; echo "got:$line"`},
		Term: &TermSize{Cols: 80, Rows: 24},
	})
	d.send(FrameStdinEOF, nil)
	d.send(FrameStdin, []byte("after\n"))
	out, _, code := d.untilExit()
	if code != 0 || !strings.Contains(out, "got:after") {
		t.Fatalf("the terminal showed %q with status %d", out, code)
	}
}
