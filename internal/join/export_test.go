package join

// Hold runs f with the hub locked: the tunnels that arrive in f join the
// hub together once f returns, as on a busy machine.
func (h *Hub) Hold(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f()
}
