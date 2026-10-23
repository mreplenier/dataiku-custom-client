package window

import (
	"encoding/json"
	"fmt"
	"log"
	neturl "net/url"
	"strings"
	"time"
)

// The native windows have no title bar: the page draws the window's controls in
// its own top bar, and the gaps between the bar's islands are where the window
// is moved from. What follows is the one contract between the page and the
// three hosts, so that each host only translates it into its own toolkit.
//
// The host injects hostScript before any of the page's own scripts. It defines
// window.dkuHost, which internal/ui/assets/window.js reads; the page answers
// with short text messages:
//
//	min, max, close    the window's three buttons (max toggles)
//	stay               a close was asked and the page is answering it: asking
//	                   about unsaved work, or keeping the window
//	drag               a press in the bar that the host should turn into a move
//	resize:<edge>      the same for an edge the host has no border on
//	menu               the window menu, at the pointer
//	region:<json>      where a press moves the window (hosts that hit-test themselves)
//	open:<url>         a link meant for another window: the default browser's
//	theme:<dark|light> the page changed theme
//	ready              the page is wired; the host sends it the window's state

// hitTest says who decides that a press in the bar moves the window.
type hitTest string

const (
	// The host catches presses before the page sees them, from the region the
	// page reports. GTK: a move started from a press WebKit has already seen
	// leaves WebKit believing the button is still down.
	hitTestRegion hitTest = "region"
	// The page sees the press and asks for the move. WebView2 and WKWebView let
	// the host take a press over after the page has had it.
	hitTestPage hitTest = "page"
)

// host is what a platform tells the page about itself.
type host struct {
	Platform string  `json:"platform"`
	HitTest  hitTest `json:"hitTest"`
	// Edges the page has to offer resizing from, because the host keeps no
	// border there: Windows loses its top one with the title bar.
	Edges []string `json:"edges,omitempty"`
}

// hostScript is the script a host injects at document start. send is the
// expression of a function taking one string, in the engine's own bridge.
//
// The closing defined here is only the fallback for a page whose modules did
// not load: window.js replaces it with the page's own questions. It runs the
// beforeunload listeners there are, as a browser does before a tab goes, and
// answers nothing when it keeps the window, so that the host's second close
// still gets through (closeGate).
func hostScript(h host, send string) string {
	desc, _ := json.Marshal(h)
	return fmt.Sprintf(`(() => {
  const post = %s;
  const host = Object.assign(%s, {
    state: { maximized: false },
    onState: null,
    send(m) { try { Promise.resolve(post(m)).catch(() => {}); } catch {} },
    setState(s) { host.state = s; if (host.onState) host.onState(s); },
    closing() {
      const ev = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(ev);
      if (ev.defaultPrevented && !confirm("Des modifications ne sont pas enregistrées. Fermer quand même ?")) return;
      host.send("close");
    },
  });
  window.dkuHost = host;
})();`, send, desc)
}

// stateScript tells the page the window's state, once it is listening.
func stateScript(maximized bool) string {
	return fmt.Sprintf("window.dkuHost && window.dkuHost.setState({maximized: %t})", maximized)
}

// closingScript asks the page whether the window may close.
const closingScript = `window.dkuHost && window.dkuHost.closing()`

// splitMessage parses one message from the page.
func splitMessage(m string) (kind, arg string) {
	kind, arg, _ = strings.Cut(m, ":")
	return kind, arg
}

// rect is a box in the page's CSS pixels.
type rect [4]float64

func (r rect) contains(x, y float64) bool {
	return x >= r[0] && x < r[0]+r[2] && y >= r[1] && y < r[1]+r[3]
}

// dragRegion is where a press moves the window: the band of the top bar, minus
// every surface that lies over it.
type dragRegion struct {
	Band  rect   `json:"band"`
	Holes []rect `json:"holes"`
}

func parseRegion(s string) (dragRegion, error) {
	var r dragRegion
	err := json.Unmarshal([]byte(s), &r)
	return r, err
}

func (r dragRegion) contains(x, y float64) bool {
	if !r.Band.contains(x, y) {
		return false
	}
	for _, h := range r.Holes {
		if h.contains(x, y) {
			return false
		}
	}
	return true
}

// externalURL checks that a link the page hands over is one for a browser. The
// message comes from a page this process serves, but a link is still data, and
// the default browser is not where a file: or javascript: address should land.
func externalURL(raw string) (string, error) {
	u, err := neturl.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("lien %q : seuls http et https s'ouvrent dans le navigateur", raw)
	}
	return u.String(), nil
}

// openOutside hands a link from the page to the default browser.
func openOutside(raw string) {
	u, err := externalURL(raw)
	if err == nil {
		err = OpenBrowser(u)
	}
	if err != nil {
		log.Printf("dku: lien non ouvert : %v", err)
	}
}

// pageBackground is the page's --bg, which a host paints where the page has
// not yet: under the first paint, and behind a reload.
func pageBackground(dark bool) (r, g, b uint8) {
	if dark {
		return 0x0e, 0x0f, 0x11
	}
	return 0xfa, 0xfa, 0xfa
}

// forceCloseWithin is how soon a second close from the system closes the
// window without asking the page again. It is the way out of a page that never
// answers — a module that failed, a script stuck in a loop — since the window
// has no frame of its own left to close it by.
const forceCloseWithin = 3 * time.Second

// closeGate decides what a close asked by the system does: ask the page, which
// may hold unsaved work, or close at once.
type closeGate struct {
	asked time.Time
	now   func() time.Time
}

// request reports whether the window should close now. When it does not, the
// caller asks the page, which answers close or stay.
func (g *closeGate) request() bool {
	now := time.Now()
	if g.now != nil {
		now = g.now()
	}
	if !g.asked.IsZero() && now.Sub(g.asked) < forceCloseWithin {
		return true
	}
	g.asked = now
	return false
}

// stay records that the page kept the window: the next close asks again.
func (g *closeGate) stay() { g.asked = time.Time{} }
