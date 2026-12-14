package guest

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// A kill to -1 from root would stop every process of the container, the
// daemon too. The command is for the user of one sandbox, and it refuses
// root before it sends anything.
func TestTheSignalToEachProcessRefusesRoot(t *testing.T) {
	if err := mayStopAll(0); err == nil {
		t.Fatal("root may send a signal to each process")
	}
	if err := mayStopAll(40001); err != nil {
		t.Fatalf("the user of a sandbox may not: %v", err)
	}
	if os.Geteuid() != 0 {
		return
	}
	// As root, the command itself: it must say why and send nothing. A
	// signal that went out would stop this test with the other processes.
	var said bytes.Buffer
	if rc := runSignal([]string{"CONT"}, &said); rc == 0 || !strings.Contains(said.String(), "refused as root") {
		t.Fatalf("as root the command gave %d and said %q", rc, said.String())
	}
}
