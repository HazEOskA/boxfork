//go:build !linux

package tcpstate

import "time"

// setUserTimeout does nothing on a system without TCP_USER_TIMEOUT.
func setUserTimeout(uintptr, time.Duration) {}
