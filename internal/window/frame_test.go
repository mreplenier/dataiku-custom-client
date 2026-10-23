package window

import (
	"strings"
	"testing"
	"time"
)

func TestAPressInTheBandButOffTheIslandsMovesTheWindow(t *testing.T) {
	r, err := parseRegion(`{"band":[0,0,1280,47],"holes":[[10,10,196,35],[1172,10,98,35]]}`)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		x, y float64
		want bool
	}{
		{"a gap between islands", 640, 20, true},
		{"above the islands", 100, 4, true},
		{"on an island", 100, 20, false},
		{"on the window's own buttons", 1200, 25, false},
		{"under the bar, on the canvas", 640, 60, false},
		{"the band's bottom edge belongs to the canvas", 640, 47, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := r.contains(c.x, c.y); got != c.want {
				t.Errorf("contains(%v, %v) = %v, want %v", c.x, c.y, got, c.want)
			}
		})
	}
}

// A region the host has not been told yet must move nothing: until the page has
// spoken, every press is the page's.
func TestNoRegionMovesNothing(t *testing.T) {
	if (dragRegion{}).contains(10, 10) {
		t.Error("an empty region took a press")
	}
}

func TestOnlyWebLinksReachTheBrowser(t *testing.T) {
	for _, ok := range []string{"https://dss.example.com/projects/P/flow/", "http://127.0.0.1:11200/"} {
		if _, err := externalURL(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "/relative", "smb://share/x"} {
		if _, err := externalURL(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestASecondCloseSoonAfterTheFirstClosesWithoutAsking(t *testing.T) {
	now := time.Unix(1000, 0)
	g := closeGate{now: func() time.Time { return now }}
	if g.request() {
		t.Fatal("the first close did not ask the page")
	}
	now = now.Add(time.Second)
	if !g.request() {
		t.Error("a second close within the delay asked again")
	}
}

func TestACloseLongAfterAnUnansweredOneAsksAgain(t *testing.T) {
	now := time.Unix(1000, 0)
	g := closeGate{now: func() time.Time { return now }}
	g.request()
	now = now.Add(forceCloseWithin + time.Second)
	if g.request() {
		t.Error("a close long after the first one forced the window shut")
	}
}

// Someone who cancelled the page's question and closes again right away is
// asked again: they said to keep the window, not that the page is stuck.
func TestACloseAfterThePageKeptTheWindowAsksAgain(t *testing.T) {
	now := time.Unix(1000, 0)
	g := closeGate{now: func() time.Time { return now }}
	g.request()
	g.stay()
	now = now.Add(time.Second)
	if g.request() {
		t.Error("a close after stay forced the window shut")
	}
}

func TestAMessageSplitsOnItsFirstColon(t *testing.T) {
	kind, arg := splitMessage("open:https://dss/x?a=b:c")
	if kind != "open" || arg != "https://dss/x?a=b:c" {
		t.Errorf("got %q, %q", kind, arg)
	}
	if kind, arg := splitMessage("min"); kind != "min" || arg != "" {
		t.Errorf("got %q, %q", kind, arg)
	}
}

func TestTheHostScriptDescribesItsHost(t *testing.T) {
	js := hostScript(host{Platform: "windows", HitTest: hitTestPage, Edges: []string{"top"}}, "m => window.dkuHostSend(m)")
	for _, want := range []string{
		`"platform":"windows"`, `"hitTest":"page"`, `"edges":["top"]`,
		"const post = m => window.dkuHostSend(m);", "window.dkuHost = host",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("host script lacks %s", want)
		}
	}
}
