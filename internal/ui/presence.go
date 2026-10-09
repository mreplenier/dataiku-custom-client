package ui

import (
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A window owns its process: closing it ends the server. A browser tab does not
// — closing it tells the server nothing — so a dku started by double-click and
// shown in a browser outlived its page and kept running until someone found it
// in the task manager. The page therefore holds a connection open for as long as
// it lives, and the server watches those connections instead of a window.
//
// The connection is a WebSocket rather than a request left pending. A browser
// gives an origin six HTTP/1.1 connections, and one held for the whole session
// would take a sixth of the parallel reads the panels rely on; WebSockets come
// out of a separate allowance. Nothing is ever sent over it: the page has nothing
// to say, and the server only needs to notice when the socket closes.

// presence counts the pages holding the session, and closes gone once none has
// for long enough.
type presence struct {
	mu   sync.Mutex
	held bool // Abandoned was called: pages are asked to hold the session
	open map[net.Conn]struct{}

	grace time.Duration
	// gen invalidates a countdown that was already firing when a page arrived
	// and left again: only the latest countdown may close gone.
	gen  int
	gone chan struct{}
	shut bool
}

// Abandoned asks every page served from now on to hold the session, and returns
// a channel that closes once no page has held it: none arriving within first of
// the call, or none coming back within grace of the last one leaving. grace is
// what lets a reload through, since it closes the old socket before the new
// page opens its own.
//
// It must be called before the page is opened, because the page learns whether
// to hold the session from its own HTML.
func (s *Server) Abandoned(first, grace time.Duration) <-chan struct{} {
	p := &s.presence
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone == nil {
		p.gone = make(chan struct{})
		p.open = map[net.Conn]struct{}{}
	}
	p.held, p.grace = true, grace
	p.countdown(first)
	return p.gone
}

func (p *presence) holding() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.held
}

// countdown starts the wait for a page; the caller holds mu.
func (p *presence) countdown(d time.Duration) {
	p.gen++
	gen := p.gen
	time.AfterFunc(d, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if gen == p.gen && len(p.open) == 0 && !p.shut {
			p.shut = true
			close(p.gone)
		}
	})
}

func (p *presence) arrive(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open[c] = struct{}{}
	// Moving the generation on is what cancels a countdown in progress.
	p.gen++
}

func (p *presence) leave(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.open, c)
	if len(p.open) == 0 && !p.shut {
		p.countdown(p.grace)
	}
}

// closeAll drops every held socket, so that a server stopped by Ctrl+C tells
// its pages so rather than leaving them talking to a closed port.
func (p *presence) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.open {
		c.Close()
	}
}

// wsGUID is the constant RFC 6455 mixes into the handshake's key.
const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// handleSession is the page's end of the session: a WebSocket upgrade, then a
// socket read until it closes. A WebSocket cannot carry a custom header, so the
// token comes in the query string; the origin check is guard's.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) != 1 {
		http.Error(w, "invalid or missing session token", http.StatusForbidden)
		return
	}
	// A WebSocket handshake always carries Origin, and unlike fetch it is not
	// subject to CORS: this check is the whole of the cross-origin defence.
	origin := r.Header.Get("Origin")
	if !strings.HasPrefix(origin, "http://127.0.0.1:") && !strings.HasPrefix(origin, "http://localhost:") {
		http.Error(w, "cross-origin requests are not allowed", http.StatusForbidden)
		return
	}
	if !s.presence.holding() {
		// A server that ends with its window, or never, has no use for the
		// socket. Refusing it keeps one count of what holds the process.
		http.Error(w, "session not held", http.StatusNotFound)
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || key == "" {
		http.Error(w, "websocket upgrade expected", http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "connection cannot be upgraded", http.StatusInternalServerError)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	// The server's header timeout may still be armed on the connection, and
	// would cut the session ten seconds in.
	conn.SetDeadline(time.Time{})

	sum := sha1.Sum([]byte(key + wsGUID))
	rw.WriteString("HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
	if err := rw.Flush(); err != nil {
		conn.Close()
		return
	}

	s.presence.arrive(conn)
	defer s.presence.leave(conn)
	defer conn.Close()
	// Whatever the page sends — nothing, then a close frame as it unloads — is
	// read and dropped; the read ends when the socket does.
	io.Copy(io.Discard, rw)
}
