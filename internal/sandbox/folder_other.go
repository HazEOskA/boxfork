//go:build !linux && !darwin

package sandbox

// folderID gives no identity here: the mark of a daemon then stays with its
// state file, also in a copy.
func folderID(string) string { return "" }
