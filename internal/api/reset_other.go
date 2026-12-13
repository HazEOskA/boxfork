//go:build !linux && !darwin

package api

// closedState is false on a system whose state of a connection this
// package does not read: ResetSeen is then false.
func closedState(uintptr) bool { return false }
