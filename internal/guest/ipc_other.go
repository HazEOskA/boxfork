//go:build !(linux && (amd64 || arm64))

package guest

import (
	"fmt"
	"io"
)

// runIPCRemove is the process isolation mode's alone, and that mode runs on
// Linux.
func runIPCRemove(_ []string, errOut io.Writer) int {
	fmt.Fprintln(errOut, "guest ipcrm: only on Linux on amd64 and arm64")
	return 1
}
