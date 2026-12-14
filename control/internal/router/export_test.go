package router

import (
	"time"

	"boxfork/internal/api"
)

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

// SetAnswerWait sets the bound of the wait for the answer of a cluster to the
// opening of a session, for one test.
func SetAnswerWait(d time.Duration) (restore func()) {
	was := answerWait
	answerWait = d
	return func() { answerWait = was }
}

// TunnelCut is the reason that the client of a terminal session gets for a
// tunnel that ended with err.
func TunnelCut(cluster string, err error) string { return tunnelCut(cluster, err) }
