//go:build !linux && !darwin

package tcpstate

// closedState is false on a system whose state of a connection this
// package does not read: Reset is then false.
func closedState(uintptr) bool { return false }
