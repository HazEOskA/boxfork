//go:build !unix

package sandbox

import "os"

// Lock takes no lock where the system has no flock(2).
func Lock(path string) (*os.File, error) { return nil, nil }
