package join

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Hub is the control service's half: it takes the tunnels of the daemons
// that join and sends each request for a cluster down one of them.
type Hub struct {
	Log *slog.Logger
	// Valid, if set, reports whether the join token whose SHA-256 is sum is
	// still the one of the cluster. A tunnel opened with a token that is no
	// longer valid, after a new token or a forget, is closed, not used.
	Valid func(cluster string, sum [32]byte) bool

	started time.Time
	mu      sync.Mutex
	links   map[string]*link
}

// link is what the hub knows of one cluster.
type link struct {
	name  string
	hello Hello
	// helloAt is when the last Hello came; zero if none came since the
	// hub started.
	helloAt time.Time
	idle    []*idleConn
	// open counts the tunnels of the cluster that are open: idle ones and
	// those that carry a request.
	open int
	// lostSince is when open last fell to zero, or when the hub started if
	// the cluster never connected.
	lostSince time.Time
	// changed is closed, and replaced, when a tunnel arrives.
	changed chan struct{}
	// ordinary and sessions are the requests that wait for a tunnel, each
	// kind in the order it came (see handOut).
	ordinary, sessions []*waiter
}

// waiter is a request that waits for a tunnel. A tunnel that handOut gives
// it arrives on got, which holds one.
type waiter struct {
	session bool
	got     chan *idleConn
}

// handOut gives the idle tunnels of the link to the requests that wait,
// with the hub locked. The first ordinary call that waits gets a tunnel
// before any session. A session gets one only while no ordinary call waits
// and sessionReserve tunnels stay idle, for the ordinary call that comes
// next; sessions get theirs in the order they came. A session thus waits
// as long as ordinary calls wait, and at most its own wait (see take).
func (l *link) handOut() {
	for len(l.idle) > 0 {
		var w *waiter
		switch {
		case len(l.ordinary) > 0:
			w, l.ordinary = l.ordinary[0], l.ordinary[1:]
		case len(l.sessions) > 0 && len(l.idle) > sessionReserve:
			w, l.sessions = l.sessions[0], l.sessions[1:]
		default:
			return
		}
		w.got <- l.takeIdle()
	}
}

// takeIdle takes the newest idle tunnel, with the hub locked: the one least
// likely to have been cut by something between the two ends.
func (l *link) takeIdle() *idleConn {
	n := len(l.idle)
	ic := l.idle[n-1]
	l.idle = l.idle[:n-1]
	ic.taken = true
	return ic
}

// leave takes w out of the line of the link, with the hub locked. A tunnel
// that handOut gave it meanwhile goes back to the idle ones, for the next.
func (l *link) leave(w *waiter) {
	l.ordinary = slices.DeleteFunc(l.ordinary, func(o *waiter) bool { return o == w })
	l.sessions = slices.DeleteFunc(l.sessions, func(o *waiter) bool { return o == w })
	select {
	case ic := <-w.got:
		ic.taken = false
		l.idle = append(l.idle, ic)
		l.handOut()
	default:
	}
}

// signal wakes each request that waits for a tunnel of the link.
func (l *link) signal() {
	close(l.changed)
	l.changed = make(chan struct{})
}

type idleConn struct {
	net.Conn
	// token is the SHA-256 of the join token that opened it.
	token [32]byte
	// hello is what the daemon said when it opened it.
	hello Hello
	// taken is set, with the hub locked, by the request that takes it.
	taken bool
	// done is closed when the read that watches the connection returns,
	// with n and err.
	done chan struct{}
	n    int
	err  error
}

// NewHub returns a hub with no clusters.
func NewHub(log *slog.Logger) *Hub {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Hub{Log: log, started: time.Now(), links: map[string]*link{}}
}

func (h *Hub) linkLocked(name string) *link {
	l := h.links[name]
	if l == nil {
		l = &link{name: name, lostSince: h.started, changed: make(chan struct{})}
		h.links[name] = l
	}
	return l
}

// Accept takes a tunnel from a daemon. allow checks the join token for the
// cluster the Hello names; an error from it refuses the daemon with 401.
func (h *Hub) Accept(w http.ResponseWriter, r *http.Request, allow func(hello Hello, token string) error) {
	if r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), Protocol) || !hasToken(r.Header.Get("Connection"), "upgrade") {
		refuse(w, http.StatusBadRequest, "invalid_request", "this address takes the tunnels of daemons that join: a GET with Connection: Upgrade and Upgrade: "+Protocol)
		return
	}
	hello, err := decodeHello(r.Header.Get(HelloHeader))
	if err != nil {
		refuse(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if err := allow(hello, token); err != nil {
		refuse(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		refuse(w, http.StatusInternalServerError, "internal", "this server cannot take over a connection")
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	// A daemon sends nothing after its request until it has the answer.
	if rw.Reader.Buffered() > 0 {
		conn.Close()
		return
	}
	// The server's time limits stay on a connection it hands over.
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, err = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+Protocol+"\r\n\r\n")
	conn.SetDeadline(time.Time{})
	if err != nil {
		conn.Close()
		return
	}
	h.add(hello, sha256.Sum256([]byte(token)), conn)
}

func hasToken(header, token string) bool {
	for _, t := range strings.Split(header, ",") {
		if strings.EqualFold(strings.TrimSpace(t), token) {
			return true
		}
	}
	return false
}

func refuse(w http.ResponseWriter, status int, code, msg string) {
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	body.Error.Code, body.Error.Message = code, msg
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func (h *Hub) add(hello Hello, token [32]byte, c net.Conn) {
	ic := &idleConn{Conn: c, token: token, hello: hello, done: make(chan struct{})}
	h.mu.Lock()
	l := h.linkLocked(hello.Cluster)
	if l.open == 0 {
		h.Log.Info("a cluster connected", "cluster", hello.Cluster)
	}
	l.hello, l.helloAt = hello, time.Now()
	l.open++
	l.idle = append(l.idle, ic)
	l.handOut()
	l.signal()
	h.mu.Unlock()
	go h.watch(l, ic)
}

// watch reads from an idle tunnel. A daemon writes nothing on one, so the
// read returns only when the daemon closes it, or breaks the protocol, or a
// request takes the tunnel and ends the read with a deadline.
func (h *Hub) watch(l *link, ic *idleConn) {
	var b [1]byte
	n, err := ic.Conn.Read(b[:])
	h.mu.Lock()
	ic.n, ic.err = n, err
	taken := ic.taken
	if !taken {
		l.idle = slices.DeleteFunc(l.idle, func(c *idleConn) bool { return c == ic })
	}
	h.mu.Unlock()
	close(ic.done)
	if !taken {
		h.drop(l, ic.Conn)
	}
}

// drop closes a tunnel and counts it as gone.
func (h *Hub) drop(l *link, c net.Conn) {
	c.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	l.open--
	if l.open == 0 {
		l.lostSince = time.Now()
		h.Log.Warn("a cluster has no connection open; calls for it wait for it to come back", "cluster", l.name)
	}
}

// UnavailableError means no tunnel of a cluster came in time.
type UnavailableError struct {
	Cluster string
	// Lost is true when the cluster had no tunnel open at all.
	Lost bool
	// Kept is true for a session that found only the idle tunnels that a
	// session leaves for the ordinary requests (sessionReserve).
	Kept bool
}

func (e *UnavailableError) Error() string {
	switch {
	case e.Lost:
		return fmt.Sprintf("the cluster %s is not connected to the control service", e.Cluster)
	case e.Kept:
		return fmt.Sprintf("the cluster %s has one free connection to the control service, and it is kept for the ordinary calls; "+
			"a port bridge or a terminal session needs a second one, and none came", e.Cluster)
	}
	return fmt.Sprintf("the cluster %s has no free connection to the control service", e.Cluster)
}

// sessionReserve is how many idle tunnels of a cluster a port bridge or a
// terminal session leaves for the ordinary requests: a session takes a
// tunnel for as long as it lasts, and a burst of them would otherwise take
// each tunnel that the daemon opens, while a create or a get waits.
const sessionReserve = 1

// take returns a tunnel of the cluster for one request. It waits at most
// wait for one. For a cluster with no tunnel open the wait counts from the
// moment it lost its last one: a cluster that is gone for longer fails at
// once, and one that is coming back, such as after the control service
// restarted, is waited for.
//
// The requests that wait are in a line (see handOut): an ordinary request
// gets the next free tunnel before any session, and a session (session is
// true) takes one only while no ordinary request waits, and leaves
// sessionReserve tunnels idle. So an ordinary request waits only where no
// tunnel is idle at all, and then the next tunnel that arrives is its own.
// A session that finds only the kept tunnels idle, for kept in a row, gives
// up: a cluster that holds one tunnel at a time never opens a second one.
func (h *Hub) take(ctx context.Context, name string, wait, kept time.Duration, session bool) (*usedConn, error) {
	// net/http dials with a context that the end of the request does not
	// cancel, as a later request can use the connection. Here no later
	// request can: a wait that outlives its request would take the next
	// tunnel for nobody. The request's own context comes as a value.
	if rc, ok := ctx.Value(requestKey{}).(context.Context); ok {
		ctx = rc
	}
	began := time.Now()
	// keptSince is when the kept tunnels became the only idle ones, for as
	// long as they are: a tunnel that arrives first of a few is not that.
	var keptSince time.Time
	// w is this request in the line of the link, once it waits; it keeps
	// its place there until it has a tunnel or gives up.
	var w *waiter
	var l *link
	defer func() {
		if w != nil {
			h.mu.Lock()
			l.leave(w)
			h.mu.Unlock()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h.mu.Lock()
		l = h.linkLocked(name)
		var ic *idleConn
		if w == nil {
			// One that does not wait yet takes an idle tunnel where the
			// line allows it, and goes to the end of the line otherwise.
			free := len(l.idle)
			if session {
				free -= sessionReserve
			}
			if free > 0 && len(l.ordinary) == 0 && (!session || len(l.sessions) == 0) {
				ic = l.takeIdle()
			} else {
				w = &waiter{session: session, got: make(chan *idleConn, 1)}
				if session {
					l.sessions = append(l.sessions, w)
				} else {
					l.ordinary = append(l.ordinary, w)
				}
				l.handOut()
			}
		}
		if ic == nil && w != nil {
			select {
			case ic = <-w.got:
				w = nil
			default:
			}
		}
		if ic != nil {
			h.mu.Unlock()
			if u := h.use(l, name, ic); u != nil {
				return u, nil
			}
			continue
		}
		deadline := began.Add(wait)
		lost := l.open == 0
		if lost && l.lostSince.Add(wait).Before(deadline) {
			deadline = l.lostSince.Add(wait)
		}
		onlyKept := session && len(l.idle) > 0
		switch {
		case !onlyKept:
			keptSince = time.Time{}
		case keptSince.IsZero():
			keptSince = time.Now()
		}
		if onlyKept && keptSince.Add(kept).Before(deadline) {
			deadline = keptSince.Add(kept)
		}
		left := time.Until(deadline)
		if left <= 0 {
			h.mu.Unlock()
			return nil, &UnavailableError{Cluster: name, Lost: lost, Kept: onlyKept}
		}
		changed, got := l.changed, w.got
		h.mu.Unlock()
		t := time.NewTimer(left)
		select {
		case ic := <-got:
			t.Stop()
			h.mu.Lock()
			w = nil
			h.mu.Unlock()
			if u := h.use(l, name, ic); u != nil {
				return u, nil
			}
			continue
		case <-changed:
		case <-t.C:
		case <-ctx.Done():
		}
		t.Stop()
	}
}

// use makes an idle tunnel that a request took its own: the watch of the
// tunnel ends, and a tunnel that the daemon closed meanwhile, or whose token
// is no longer the cluster's, is dropped (nil).
func (h *Hub) use(l *link, name string, ic *idleConn) *usedConn {
	ic.Conn.SetReadDeadline(time.Unix(1, 0))
	<-ic.done
	if ic.n == 0 && errors.Is(ic.err, os.ErrDeadlineExceeded) && h.valid(name, ic) {
		ic.Conn.SetReadDeadline(time.Time{})
		return &usedConn{Conn: ic.Conn, hello: ic.hello, release: func() { h.drop(l, ic.Conn) }}
	}
	h.drop(l, ic.Conn)
	return nil
}

// valid reports whether the token that opened the tunnel is still valid.
func (h *Hub) valid(cluster string, ic *idleConn) bool {
	if h.Valid == nil || h.Valid(cluster, ic.token) {
		return true
	}
	h.Log.Warn("closed a tunnel opened with a join token that is no longer the cluster's", "cluster", cluster)
	return false
}

// Prune closes the idle tunnels that Valid refuses, such as those of a
// cluster that has a new token, or that was removed, since they opened.
func (h *Hub) Prune() {
	type tunnel struct {
		cluster string
		ic      *idleConn
	}
	var idle []tunnel
	h.mu.Lock()
	for name, l := range h.links {
		for _, ic := range l.idle {
			idle = append(idle, tunnel{name, ic})
		}
	}
	h.mu.Unlock()
	for _, t := range idle {
		if !h.valid(t.cluster, t.ic) {
			// The watch sees the close and counts the tunnel as gone.
			t.ic.Conn.Close()
		}
	}
}

// usedConn counts the tunnel as gone when the request is done with it.
type usedConn struct {
	net.Conn
	hello   Hello
	once    sync.Once
	release func()
}

func (u *usedConn) Close() error {
	u.once.Do(u.release)
	return nil
}

// NetConn gives the connection under the tunnel: a session ends its stream
// with it, the write half alone or with a reset.
func (u *usedConn) NetConn() net.Conn { return u.Conn }

// Take returns a tunnel of the cluster for a stream that lasts longer than
// a request and its answer: a port bridge or a terminal session. It waits
// as a request of Transport does, at most wait, and it stops when ctx ends.
// The caller writes the request on the tunnel, reads the answer and owns
// the connection after it; Close counts the tunnel as gone. The Hello is
// the one that the daemon sent when it opened this tunnel.
//
// A session leaves one idle tunnel of its cluster for the ordinary requests.
// While that one is all that is idle, it waits at most kept, and then gives
// an UnavailableError whose Kept is true.
func (h *Hub) Take(ctx context.Context, cluster string, wait, kept time.Duration) (net.Conn, Hello, error) {
	u, err := h.take(ctx, cluster, wait, kept, true)
	if err != nil {
		return nil, Hello{}, err
	}
	return u, u.hello, nil
}

type (
	waitKey    struct{}
	requestKey struct{}
)

// WithWait sets how long a request made with Transport waits for a tunnel.
// Without it, a request waits DefaultWait.
func WithWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, waitKey{}, d)
}

// DefaultWait is how long a request waits for a tunnel of its cluster.
const DefaultWait = 30 * time.Second

// Transport sends each request to the cluster that the host of its URL
// names, on a tunnel of its own: http://<cluster>/v1/... Use it with
// http:// addresses only; the tunnel carries the TLS, if any.
func (h *Hub) Transport() http.RoundTripper {
	return withRequest{&http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			wait, ok := ctx.Value(waitKey{}).(time.Duration)
			if !ok {
				wait = DefaultWait
			}
			u, err := h.take(ctx, host, wait, 0, false)
			if err != nil {
				// Not a nil *usedConn in the interface: the transport would
				// take that for a connection.
				return nil, err
			}
			return u, nil
		},
		// One request for each tunnel, as the daemon serves them.
		DisableKeepAlives: true,
		// The bytes go through as the daemon sent them.
		DisableCompression: true,
	}}
}

// withRequest puts the context of each request into it as a value, for
// take to see the end of the request.
type withRequest struct{ *http.Transport }

func (t withRequest) RoundTrip(r *http.Request) (*http.Response, error) {
	return t.Transport.RoundTrip(r.WithContext(context.WithValue(r.Context(), requestKey{}, r.Context())))
}

// Link is the state of one cluster.
type Link struct {
	Cluster string
	// Hello is the last one the cluster sent; zero if none came since the
	// hub started.
	Hello   Hello
	HelloAt time.Time
	// Open counts the tunnels that are open, Idle those of them that wait.
	Open, Idle int
	// Waiting counts the ordinary requests that wait for a tunnel, and
	// WaitingSessions the sessions.
	Waiting, WaitingSessions int
	// LostSince is when the cluster lost its last tunnel, if Open is 0.
	LostSince time.Time
}

// Links returns the state of each cluster that connected since the hub
// started, in the order of their names.
func (h *Hub) Links() []Link {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Link
	for _, l := range h.links {
		if l.helloAt.IsZero() {
			continue
		}
		out = append(out, l.state())
	}
	slices.SortFunc(out, func(a, b Link) int { return strings.Compare(a.Cluster, b.Cluster) })
	return out
}

// State returns the state of one cluster.
func (h *Hub) State(name string) Link {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.linkLocked(name).state()
}

func (l *link) state() Link {
	s := Link{Cluster: l.name, Hello: l.hello, HelloAt: l.helloAt, Open: l.open, Idle: len(l.idle),
		Waiting: len(l.ordinary), WaitingSessions: len(l.sessions)}
	if l.open == 0 {
		s.LostSince = l.lostSince
	}
	return s
}

// Close closes every idle tunnel. The daemons dial again until a control
// service takes them.
func (h *Hub) Close() {
	h.mu.Lock()
	var idle []*idleConn
	for _, l := range h.links {
		idle = append(idle, l.idle...)
	}
	h.mu.Unlock()
	for _, ic := range idle {
		// The watch sees the close and counts the tunnel as gone.
		ic.Conn.Close()
	}
}
