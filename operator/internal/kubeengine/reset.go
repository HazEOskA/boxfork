package kubeengine

// NoTrusted says that the API service on Kubernetes has no trusted level:
// a pod of a sandbox runs under one RuntimeClass, and nothing has decided
// what a trusted one would be.
func (e *Engine) NoTrusted() string {
	return "the API service on Kubernetes has no trusted level: a trusted sandbox, a plain container without gVisor, exists only on a daemon with a container engine that its administrator starts with --allow-trusted. Leave isolation out"
}

// NoReset says that a sandbox on Kubernetes cannot be reset to a snapshot.
// The reset of a daemon swaps the container under the sandbox's id; on
// Kubernetes that is a new pod under the same Sandbox, which is not built
// (issue #13).
func (e *Engine) NoReset() string {
	return "a reset to a snapshot is not available on Kubernetes yet; kill the sandbox and create one from the snapshot instead"
}
