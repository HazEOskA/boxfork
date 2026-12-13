package router

import "boxfork/internal/api"

// DieAsAProcess closes the connections of each session as the system does
// for a control service that is killed: with no word from the service, and
// with what each connection was set to do at its close.
func (s *Server) DieAsAProcess() {
	s.smu.Lock()
	defer s.smu.Unlock()
	for ss := range s.sessions {
		api.Under(ss.client).Close()
		api.Under(ss.tunnel).Close()
	}
}
