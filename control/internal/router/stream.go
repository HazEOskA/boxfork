package router

// A port bridge and a terminal session through the control service.
//
// Each is one upgraded connection of the client, which the control service
// splices to one tunnel of the cluster of the sandbox. A tunnel is a
// connection that the daemon opened to the control service; this one then
// carries the session and nothing else, and the daemon opens a new idle one
// at once, as it does for every request (internal/join). So no machine opens
// a port for a session, and an open session holds up no other call.
//
// The splice keeps what the end of a stream says (decision 26). A port
// bridge carries raw bytes, so its end is all it can say: an ordinary end
// of the stream is the end that the program in the sandbox made, and each
// other end is a reset. The daemon ends the tunnel that way, and it resets
// it when it is killed as well; the control service passes each end on to
// the client as it came, and it resets each leg when it is killed itself,
// with a linger of 0 on both from the start. A terminal session carries
// frames, and its last frame says how it ended: the control service passes
// whole frames, so where the tunnel breaks it can add the frame that says
// why.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"boxfork/control/internal/store"
	"boxfork/internal/api"
)

// DefaultMaxSessions bounds the port bridges and terminal sessions open
// through the control service at once. Each holds two connections and
// three goroutines here, and a tunnel of its cluster.
const DefaultMaxSessions = 1024

// DefaultMaxOpening bounds the sessions that wait at one time for the answer
// of one cluster to their opening. A cluster that stalls thus holds at most
// that many places of MaxSessions, and the other clusters keep the rest.
const DefaultMaxOpening = 32

// answerWait bounds the wait for the answer of a cluster to the opening of a
// session, from the moment the request is on its tunnel. A daemon answers at
// once; one that does not is stalled or gone. A test makes it shorter.
var answerWait = 10 * time.Second

// sessionRetry is what the answer at the limit says to wait: a place comes
// back when a session ends, which the control service cannot foresee.
const sessionRetry = 5 * time.Second

// sessionLinger is how long the control service reads away what a client
// still sends after the end of its session, as a daemon does (api.shellLinger).
const sessionLinger = 10 * time.Second

// stopWait bounds the last frame that a stopping control service writes to
// a client that reads nothing.
const stopWait = 2 * time.Second

// piece is how much of a stream the control service carries at one time,
// as a daemon does.
const piece = 32 << 10

// session is one port bridge or terminal session that the control service
// carries.
type session struct {
	cluster, id string
	framed      bool
	// client is the connection of the client, and cin what it sent, with
	// what arrived with its request.
	client net.Conn
	cin    *bufio.Reader
	// tunnel is the tunnel of the cluster, and tin what the daemon sent,
	// with what arrived with its answer.
	tunnel net.Conn
	tin    *bufio.Reader

	mu sync.Mutex
	// why is set when the control service itself ends the session.
	why string
	// clientBroke is set when the connection of the client broke, and
	// clientErr, set before it, is the error of that.
	clientBroke atomic.Bool
	clientErr   error
	// wmu is held for each write to the tunnel; tunnelErr is the failure
	// of one. See toTunnel.
	wmu       sync.Mutex
	tunnelErr error
}

// openSession is the route of a port bridge (framed is false) and of a
// terminal session (framed is true).
func (s *Server) openSession(framed bool) http.HandlerFunc {
	upgrade, what := api.PortUpgrade, "port bridge"
	if framed {
		upgrade, what = api.ShellUpgrade, "terminal session"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		path := idPath[store.Sandbox] + url.PathEscape(id) + "/shell"
		if !framed {
			path = idPath[store.Sandbox] + url.PathEscape(id) + "/ports/" + url.PathEscape(r.PathValue("port"))
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		release, err := s.admit()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		opened := false
		defer func() {
			if !opened {
				release()
			}
		}()
		cluster, err := s.owner(r.Context(), store.Sandbox, id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		// From here until the cluster answers, the session waits for that
		// cluster, in a number that has a limit of its own.
		answered, err := s.waitFor(cluster)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		defer answered()
		tunnel, hello, err := s.Hub.Take(r.Context(), cluster, s.Wait, answerWait)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !hello.Sessions {
			// Unused, so it goes as an ordinary close.
			tunnel.Close()
			runs := "an earlier build of boxfork"
			if hello.Version != "" {
				runs = "boxfork " + hello.Version
			}
			s.fail(w, r, &apiError{http.StatusNotImplemented, "unsupported", fmt.Sprintf(
				"the cluster %s runs %s, which cannot carry a %s through a control service: its tunnel ends in the same way for a session that ended and for one that was cut. "+
					"Upgrade the daemon or the API service of that cluster to %s, the version of this control service", cluster, runs, what, s.Version)})
			return
		}
		// From here a control service that is killed resets the tunnel, and
		// the daemon reads a client that is gone, not the end of an input.
		lingerZero(tunnel, true)
		res, tin, err := s.ask(r, tunnel, cluster, path, upgrade, body)
		answered()
		if err != nil {
			reset(tunnel)
			if errors.Is(err, os.ErrDeadlineExceeded) {
				err = &apiError{http.StatusGatewayTimeout, "cluster_not_answering", fmt.Sprintf(
					"the cluster %s did not answer the opening of the %s in %s; it is stalled or busy. Try again, or look at the daemon or the API service of that cluster", cluster, what, answerWait)}
			}
			s.fail(w, r, err)
			return
		}
		if res.StatusCode != http.StatusSwitchingProtocols {
			s.relayRefusal(w, res, id, cluster)
			lingerZero(tunnel, false)
			tunnel.Close()
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			reset(tunnel)
			s.fail(w, r, errors.New("this server cannot hand over a connection"))
			return
		}
		client, cbuf, err := hj.Hijack()
		if err != nil {
			reset(tunnel)
			s.Log.Error("a session could not take the connection of its client", "id", id, "cluster", cluster, "error", err)
			return
		}
		// The same for the client: a control service that is killed now is
		// a reset, never the end of the program's stream.
		lingerZero(client, true)
		// The session is counted before its client learns that it is open:
		// a client that has its answer and then reads the clusters finds
		// its session there.
		ss := &session{cluster: cluster, id: id, framed: framed, client: client, cin: cbuf.Reader, tunnel: tunnel, tin: tin}
		if !s.track(ss) {
			// The control service stops: it ends the session before it began.
			ss.why = stoppedWhy
		}
		defer s.untrack(ss)
		cbuf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + upgrade + "\r\nConnection: Upgrade\r\n\r\n")
		if err := cbuf.Flush(); err != nil {
			reset(tunnel)
			reset(client)
			return
		}
		opened = true
		defer release()
		s.splice(ss)
	}
}

// stoppedWhy is the reason that a stopping control service gives.
const stoppedWhy = "the control service stopped, and it ended the session; the sandbox keeps running in its cluster"

// ask writes the request of a session on the tunnel and reads the answer.
// The client that goes away ends the wait: the daemon then reads a reset.
func (s *Server) ask(r *http.Request, tunnel net.Conn, cluster, path, upgrade string, body []byte) (*http.Response, *bufio.Reader, error) {
	out, err := http.NewRequest(http.MethodPost, "http://"+cluster+path, nil)
	if err != nil {
		return nil, nil, err
	}
	// Only what the daemon needs: the key of the control service, and each
	// header of the client that is not about the request itself, stay here.
	if api.Upgraded(r, upgrade) {
		out.Header.Set("Connection", "Upgrade")
		out.Header.Set("Upgrade", upgrade)
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		out.Header.Set("Content-Type", ct)
	}
	out.Header.Set("User-Agent", "boxfork-control/"+s.Version)
	out.ContentLength = int64(len(body))
	if len(body) > 0 {
		out.Body = io.NopCloser(bytes.NewReader(body))
	}
	// A daemon that is stalled answers nothing, and the wait must not hold
	// the place of the session for as long as the client waits. This bound
	// comes first: set after the AfterFunc, it would undo the deadline in
	// the past that a client which already left set.
	tunnel.SetDeadline(time.Now().Add(answerWait))
	stop := context.AfterFunc(r.Context(), func() { tunnel.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if err := out.Write(tunnel); err != nil {
		return nil, nil, &url.Error{Op: "POST", URL: out.URL.String(), Err: err}
	}
	tin := bufio.NewReaderSize(tunnel, piece)
	res, err := http.ReadResponse(tin, out)
	if err != nil {
		if r.Context().Err() != nil {
			return nil, nil, r.Context().Err()
		}
		return nil, nil, &url.Error{Op: "POST", URL: out.URL.String(), Err: err}
	}
	if !stop() {
		return nil, nil, context.Canceled
	}
	tunnel.SetDeadline(time.Time{})
	if res.StatusCode == http.StatusSwitchingProtocols && res.Header.Get("Upgrade") != upgrade {
		return nil, nil, &url.Error{Op: "POST", URL: out.URL.String(), Err: fmt.Errorf("the daemon upgraded the connection to %q, not to %s", res.Header.Get("Upgrade"), upgrade)}
	}
	return res, tin, nil
}

// relayRefusal gives the client the answer of a daemon that did not open
// the session, such as a port with nothing on it or a sandbox at its limit
// of sessions, with its status, its code and its Retry-After.
func (s *Server) relayRefusal(w http.ResponseWriter, res *http.Response, id, cluster string) {
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		s.Log.Warn("the answer of a cluster to the opening of a session broke", "id", id, "cluster", cluster, "error", err)
		api.WriteError(w, http.StatusBadGateway, "cluster_unavailable", "the connection to the cluster "+cluster+" broke")
		return
	}
	a := answer{res.StatusCode, raw}
	if a.code() == notFound[store.Sandbox].code {
		s.drop(store.Sandbox, id, cluster)
	}
	for _, h := range []string{"Retry-After", "Content-Type"} {
		if v := res.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(a.status)
	w.Write(a.body)
}

// waitFor counts a session that waits for the answer of its cluster, or
// refuses it where MaxOpening of them wait already. done ends the wait; a
// second call of it does nothing.
func (s *Server) waitFor(cluster string) (done func(), err error) {
	s.smu.Lock()
	defer s.smu.Unlock()
	most := s.MaxOpening
	if most <= 0 {
		most = DefaultMaxOpening
	}
	if s.opening[cluster] >= most {
		return nil, &busyError{fmt.Sprintf("%d sessions wait for the answer of the cluster %s, the most that may wait for one cluster (--max-opening); "+
			"the cluster answers slowly or not at all. Try again later", s.opening[cluster], cluster)}
	}
	if s.opening == nil {
		s.opening = map[string]int{}
	}
	s.opening[cluster]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.smu.Lock()
			s.opening[cluster]--
			if s.opening[cluster] == 0 {
				delete(s.opening, cluster)
			}
			s.smu.Unlock()
		})
	}, nil
}

// openingOf counts the sessions that wait for the answer of a cluster.
func (s *Server) openingOf(cluster string) int {
	s.smu.Lock()
	defer s.smu.Unlock()
	return s.opening[cluster]
}

// busyError is the answer where too many sessions wait for one cluster: 503
// with Retry-After.
type busyError struct{ msg string }

func (e *busyError) Error() string { return e.msg }

// admit counts a session that opens, or refuses it at the limit. release
// gives its place back.
func (s *Server) admit() (release func(), err error) {
	s.smu.Lock()
	defer s.smu.Unlock()
	if s.stopping {
		return nil, &apiError{http.StatusServiceUnavailable, "control_stopping", "the control service is stopping and opens no session; open it again when the service is back"}
	}
	if s.open >= s.maxSessions() {
		return nil, &limitError{fmt.Sprintf("the control service has %d port bridges and terminal sessions open, the most it may carry at once (--max-sessions); close one first, or try again when one ends", s.open)}
	}
	s.open++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.smu.Lock()
			s.open--
			s.smu.Unlock()
		})
	}, nil
}

func (s *Server) maxSessions() int {
	if s.MaxSessions > 0 {
		return s.MaxSessions
	}
	return DefaultMaxSessions
}

// limitError is the answer at the limit of sessions: 429 with Retry-After.
type limitError struct{ msg string }

func (e *limitError) Error() string { return e.msg }

// track records a session that runs, for Close and for the count of each
// cluster. It is false once the control service stops.
func (s *Server) track(ss *session) bool {
	s.smu.Lock()
	defer s.smu.Unlock()
	if s.sessions == nil {
		s.sessions = map[*session]struct{}{}
	}
	s.sessions[ss] = struct{}{}
	s.swg.Add(1)
	return !s.stopping
}

func (s *Server) untrack(ss *session) {
	s.smu.Lock()
	delete(s.sessions, ss)
	s.smu.Unlock()
	s.swg.Done()
}

// sessionsOf counts the sessions open to a cluster.
func (s *Server) sessionsOf(cluster string) int {
	s.smu.Lock()
	defer s.smu.Unlock()
	n := 0
	for ss := range s.sessions {
		if ss.cluster == cluster {
			n++
		}
	}
	return n
}

// Close ends each session that the control service carries, as a daemon
// that stops ends its own: a terminal session gets the frame that says why,
// and a port bridge a reset. The daemon of each one reads a client that is
// gone, and it ends what the session runs in the sandbox. Close opens no
// new session, and it returns when each one ended, or when ctx ends.
func (s *Server) Close(ctx context.Context) {
	s.smu.Lock()
	s.stopping = true
	all := slices.Collect(func(yield func(*session) bool) {
		for ss := range s.sessions {
			if !yield(ss) {
				return
			}
		}
	})
	s.smu.Unlock()
	for _, ss := range all {
		ss.stop(stoppedWhy)
	}
	done := make(chan struct{})
	go func() {
		s.swg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// stop ends a session from the control service: the daemon gets a reset,
// and the client the reason, or a reset for a bridge.
func (ss *session) stop(why string) {
	ss.mu.Lock()
	if ss.why == "" {
		ss.why = why
	}
	ss.mu.Unlock()
	// A client that reads nothing must not hold the stop up: the last
	// frame gets a moment, and then the client gets a reset.
	ss.client.SetWriteDeadline(time.Now().Add(stopWait))
	ss.client.SetReadDeadline(time.Now().Add(stopWait))
	reset(ss.tunnel)
}

func (ss *session) reason() string {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.why
}

// The ends of what the daemon sends.
type end int

const (
	// ended is the end that the session made itself: the end of the stream
	// of the program of a bridge, or the last frame of a terminal session.
	ended end = iota
	// cut is each other end of the tunnel: a reset, a break, or a terminal
	// session whose tunnel ended before its last frame.
	cut
	// gone is a client that took no more: its connection broke.
	gone
)

// splice carries the session until both of its directions end.
func (s *Server) splice(ss *session) {
	if why := ss.reason(); why != "" {
		ss.stop(why)
	}
	up := make(chan struct{})
	go func() {
		defer close(up)
		ss.up()
	}()
	var how end
	var err error
	if ss.framed {
		how, err = ss.downFrames()
	} else {
		how, err = ss.downBytes()
	}
	switch {
	case how == ended:
		// The client gets an ordinary end after the last byte, and what it
		// still sends goes on to the daemon, which reads it away, until the
		// client closes its side or the linger runs out.
		ss.endClient(up)
		lingerZero(ss.tunnel, ss.clientBroke.Load())
		ss.tunnel.Close()
	case how == gone || ss.clientBroke.Load():
		// The daemon must read a client that is gone, not the end of an
		// input: it then ends what the session runs in the sandbox.
		cerr := err
		if how != gone {
			cerr = ss.clientErr
		}
		if api.TimedOut(cerr) {
			s.Log.Info("the connection of the client of a session timed out: the system got no answer from the client in its time",
				"id", ss.id, "cluster", ss.cluster, "framed", ss.framed, "error", cerr)
		} else {
			s.Log.Info("the client of a session went away", "id", ss.id, "cluster", ss.cluster, "framed", ss.framed, "error", cerr)
		}
		reset(ss.tunnel)
		reset(ss.client)
		<-up
	case ss.framed:
		why := ss.reason()
		if why == "" {
			why = tunnelCut(ss.cluster, err)
		}
		s.Log.Info("a terminal session was cut", "id", ss.id, "cluster", ss.cluster, "reason", why, "error", err)
		reset(ss.tunnel)
		if api.WriteShellFrame(ss.client, api.ShellCut, []byte(why)) != nil {
			reset(ss.client)
			<-up
			return
		}
		ss.endClient(up)
	default:
		why := ss.reason()
		ss.wmu.Lock()
		terr := ss.tunnelErr
		ss.wmu.Unlock()
		switch {
		case why != "":
		case api.TimedOut(err) || api.TimedOut(terr):
			why = fmt.Sprintf("the tunnel of the cluster %s timed out: the system got no answer from the cluster in its time: %v", ss.cluster, err)
		default:
			why = fmt.Sprintf("the tunnel of the cluster %s ended without the end of the program's stream: %v", ss.cluster, err)
		}
		s.Log.Info("a port bridge was cut; its client gets a reset", "id", ss.id, "cluster", ss.cluster, "reason", why)
		reset(ss.tunnel)
		reset(ss.client)
		<-up
	}
}

// tunnelCut is the reason that the client of a terminal session gets for a
// tunnel that ended before the session. Each kind of end has a fixed one:
// the error itself names the addresses of the machines on the way, and it
// goes to the log alone.
func tunnelCut(cluster string, err error) string {
	if api.TimedOut(err) {
		return fmt.Sprintf("the connection between the control service and the cluster %s timed out: the system got no answer from the cluster in its time. "+
			"The program of the session was ended where the cluster still runs it", cluster)
	}
	return fmt.Sprintf("the connection between the control service and the cluster %s ended before the session did; the program of the session was ended", cluster)
}

// endClient ends the client's side in an order that is not a reset: the
// write half first, so the client reads the last of the session and then
// the end of the stream; then what it still sends is read away until it
// closes as well, or the linger runs out, because a close with input unread
// is a reset that drops what the client did not read yet.
func (ss *session) endClient(up <-chan struct{}) {
	lingerZero(ss.client, false)
	api.CloseWrite(ss.client)
	if ss.reason() == "" {
		ss.client.SetReadDeadline(time.Now().Add(sessionLinger))
	}
	<-up
	ss.client.Close()
}

// up carries what the client sends to the daemon until the client's side
// ends. The end of it is the end of the client's input, which the daemon
// gets as the end of its own: for a bridge that is the end of the input of
// the program, for a terminal session a client that left. A client whose
// connection breaks is a client that is gone, and the daemon gets a reset.
func (ss *session) up() {
	in := make([]byte, piece)
	// full is set once the daemon takes nothing more: what the client sends
	// then is read and dropped.
	full := false
	for {
		n, rerr := ss.cin.Read(in)
		if n > 0 && !full {
			full = ss.toTunnel(func() error {
				_, err := ss.tunnel.Write(in[:n])
				return err
			})
		}
		if rerr == nil {
			continue
		}
		switch {
		case errors.Is(rerr, io.EOF):
			if !full {
				ss.toTunnel(func() error { return api.CloseWrite(ss.tunnel) })
			}
		case errors.Is(rerr, os.ErrDeadlineExceeded), errors.Is(rerr, net.ErrClosed):
			// The session is ending: the linger after its end ran out, or
			// the control service closed the connection itself.
		default:
			ss.clientErr = rerr
			ss.clientBroke.Store(true)
			reset(ss.tunnel)
		}
		return
	}
}

// toTunnel does a write to the tunnel, and reports whether it failed. A
// failure is kept for downBytes, under the lock that a reader of the tunnel
// takes before it believes an end.
//
// The system gives the reset of a connection to the first call that comes
// after it, a read or a write, and the calls after that read an ordinary
// end. So where the client sends while the daemon resets the tunnel, this
// write can take the reset, and the read of downBytes then gets the end of
// the stream for a bridge that the daemon cut.
func (ss *session) toTunnel(write func() error) (failed bool) {
	ss.wmu.Lock()
	defer ss.wmu.Unlock()
	if err := write(); err != nil {
		if ss.tunnelErr == nil {
			ss.tunnelErr = err
		}
		return true
	}
	return false
}

// downBytes carries what the port sends to the client, for a bridge.
func (ss *session) downBytes() (end, error) {
	out := make([]byte, piece)
	for {
		n, rerr := ss.tin.Read(out)
		if n > 0 {
			if _, werr := ss.client.Write(out[:n]); werr != nil {
				return gone, werr
			}
		}
		switch {
		case rerr == nil:
		case errors.Is(rerr, io.EOF):
			// The end of the stream is the program's own end only if no
			// write to the tunnel failed before it: a daemon that ended the
			// bridge in the ordinary way still reads what the client sends.
			// A write that is under way ends first, at once after a reset.
			ss.wmu.Lock()
			failed := ss.tunnelErr
			ss.wmu.Unlock()
			if failed != nil {
				return cut, fmt.Errorf("a write to the tunnel failed before its end: %w", failed)
			}
			return ended, nil
		default:
			return cut, rerr
		}
	}
}

// downFrames carries the frames of a terminal session to the client, each
// whole, so that a frame of its own can follow where the tunnel breaks.
func (ss *session) downFrames() (end, error) {
	for {
		typ, p, rerr := api.ReadShellFrame(ss.tin)
		if rerr != nil {
			return cut, rerr
		}
		if werr := api.WriteShellFrame(ss.client, typ, p); werr != nil {
			return gone, werr
		}
		if typ == api.ShellExit || typ == api.ShellCut {
			// The last frame: the daemon made the end, and it ends the
			// tunnel after it.
			return ended, nil
		}
	}
}

// lingerZero makes the close of the system's connection under conn a reset,
// also the close that the system does for a process that is gone; off makes
// it an ordinary close again.
func lingerZero(conn net.Conn, on bool) {
	sec := -1
	if on {
		sec = 0
	}
	if l, ok := api.Under(conn).(interface{ SetLinger(int) error }); ok {
		l.SetLinger(sec)
	}
}

// reset ends a connection with a reset: the connection under TLS closes,
// so no goodbye of TLS goes first.
func reset(conn net.Conn) {
	lingerZero(conn, true)
	api.Under(conn).Close()
	// The wrapper counts the tunnel as gone.
	conn.Close()
}

// retryAfter is the Retry-After of the answer at the limit, in seconds.
var retryAfter = strconv.Itoa(int(sessionRetry / time.Second))
