package ui

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// holdSession opens the page's socket on a live server and returns it once the
// handshake has been answered.
func holdSession(t *testing.T, ts *httptest.Server, token, origin string) (net.Conn, int) {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	req := "GET /api/session?token=" + token + " HTTP/1.1\r\n" +
		"Host: " + strings.TrimPrefix(ts.URL, "http://") + "\r\n" +
		"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n" +
		"Origin: " + origin + "\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	if resp.StatusCode == http.StatusSwitchingProtocols {
		// The accept value for this key is the one RFC 6455 gives as its example.
		if got := resp.Header.Get("Sec-WebSocket-Accept"); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
			t.Errorf("Sec-WebSocket-Accept = %q", got)
		}
	}
	return conn, resp.StatusCode
}

func closedWithin(ch <-chan struct{}, d time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

func liveServer(t *testing.T) (*Server, *httptest.Server) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, ts
}

// A browser tab says nothing when it closes; the socket is what tells the
// server its page is gone.
func TestTheLastPageLeavingEndsTheSession(t *testing.T) {
	s, ts := liveServer(t)
	left := s.Abandoned(5*time.Second, 100*time.Millisecond)

	conn, code := holdSession(t, ts, s.Token(), ts.URL)
	if code != http.StatusSwitchingProtocols {
		t.Fatalf("handshake status %d, want 101", code)
	}
	if closedWithin(left, 300*time.Millisecond) {
		t.Fatal("the session ended while a page still held it")
	}
	conn.Close()
	if !closedWithin(left, 2*time.Second) {
		t.Fatal("the session outlived its last page")
	}
}

// A reload closes the old socket before the new page opens its own.
func TestAReloadKeepsTheSession(t *testing.T) {
	s, ts := liveServer(t)
	left := s.Abandoned(5*time.Second, 300*time.Millisecond)

	first, _ := holdSession(t, ts, s.Token(), ts.URL)
	first.Close()
	time.Sleep(50 * time.Millisecond)
	second, _ := holdSession(t, ts, s.Token(), ts.URL)
	defer second.Close()
	if closedWithin(left, 600*time.Millisecond) {
		t.Fatal("a page coming back within the grace still ended the session")
	}
}

// A browser that never shows the page must not leave the process behind.
func TestASessionNoPageReachesEnds(t *testing.T) {
	s, _ := liveServer(t)
	left := s.Abandoned(100*time.Millisecond, time.Hour)
	if !closedWithin(left, 2*time.Second) {
		t.Fatal("the session waited forever for a first page")
	}
}

func TestTheSessionRefusesStrangers(t *testing.T) {
	s, ts := liveServer(t)
	s.Abandoned(time.Hour, time.Hour)

	if _, code := holdSession(t, ts, strings.Repeat("0", 64), ts.URL); code != http.StatusForbidden {
		t.Errorf("wrong token: status %d, want 403", code)
	}
	// A WebSocket is not subject to CORS, so any page on the web could open
	// one: the origin is checked here or nowhere.
	if _, code := holdSession(t, ts, s.Token(), "https://evil.example.com"); code != http.StatusForbidden {
		t.Errorf("foreign origin: status %d, want 403", code)
	}
}

// holdFlag reads the page's flag; html/template pads a value it puts in a
// script with spaces.
var holdFlag = regexp.MustCompile(`window\.DKU_HOLD =\s*(\w+)`)

// Only a server started for a browser tab asks its page to hold it: a window
// ends the process itself, and the demo and `dku serve` run until stopped.
func TestOnlyABrowserSessionAsksThePageToHoldIt(t *testing.T) {
	s, ts := liveServer(t)
	if body := request(t, s, "/").Body.String(); !holdFlag.MatchString(body) || holdFlag.FindStringSubmatch(body)[1] != "false" {
		t.Error("a page with no session to hold was asked to hold one")
	}
	if _, code := holdSession(t, ts, s.Token(), ts.URL); code != http.StatusNotFound {
		t.Errorf("socket on a server that holds nothing: status %d, want 404", code)
	}

	s.Abandoned(time.Hour, time.Hour)
	if body := request(t, s, "/").Body.String(); !holdFlag.MatchString(body) || holdFlag.FindStringSubmatch(body)[1] != "true" {
		t.Error("the page was not asked to hold the session")
	}
}
