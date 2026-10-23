//go:build darwin

package window

import (
	"fmt"
	"os"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The macOS window is an NSWindow holding a WKWebView, reached through the
// Objective-C runtime with purego: no cgo, and the frameworks are the system's.
//
// Its content runs under a transparent title bar whose three buttons are
// hidden: the page draws its own at the right end of its top bar (window.js),
// where they are on the other platforms, so that the window is one surface and
// the same one everywhere.

type nsPoint struct{ X, Y float64 }
type nsRect struct{ X, Y, W, H float64 }

const (
	nsWindowStyleTitled         = 1 << 0
	nsWindowStyleClosable       = 1 << 1
	nsWindowStyleMiniaturizable = 1 << 2
	nsWindowStyleResizable      = 1 << 3
	nsWindowStyleFullSizeView   = 1 << 15
	nsBackingStoreBuffered      = 2
	nsWindowTitleHidden         = 1
	nsActivationPolicyRegular   = 0
	nsEventTypeAppDefined       = 15
	nsAlertFirstButtonReturn    = 1000
	wkInjectAtDocumentStart     = 0
)

var selectors = map[string]objc.SEL{}

func sel(name string) objc.SEL {
	s, ok := selectors[name]
	if !ok {
		s = objc.RegisterName(name)
		selectors[name] = s
	}
	return s
}

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func nsString(s string) objc.ID {
	return class("NSString").Send(sel("stringWithUTF8String:"), s)
}

func goString(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, sel("UTF8String"))
}

// cocoaWindow is the one window of the process, found again by the methods of
// the delegate class, which the runtime calls with nothing but the object.
type cocoaWindow struct {
	app, win, view objc.ID
	maximized      bool
	gate           closeGate
	closing        bool
}

var cocoa *cocoaWindow

// Open shows the interface in a native window and returns once it is closed.
func Open(url string) error {
	for _, fw := range []string{
		"/System/Library/Frameworks/AppKit.framework/AppKit",
		"/System/Library/Frameworks/WebKit.framework/WebKit",
	} {
		if _, err := purego.Dlopen(fw, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			return fmt.Errorf("%w : %v", ErrNoNativeWindow, err)
		}
	}
	delegate, err := delegateClass()
	if err != nil {
		return fmt.Errorf("%w : %v", ErrNoNativeWindow, err)
	}
	w := &cocoaWindow{}
	cocoa = w
	w.build(url, objc.ID(delegate).Send(sel("new")))
	w.app.Send(sel("run"))
	return nil
}

// delegateClass is the window's delegate, the page's message handler and the
// WebView's UI delegate in one class, made once.
func delegateClass() (objc.Class, error) {
	if c := objc.GetClass("DKUWindowHost"); c != 0 {
		return c, nil
	}
	var protocols []*objc.Protocol
	for _, name := range []string{"NSWindowDelegate", "WKScriptMessageHandler", "WKUIDelegate"} {
		// A protocol nothing in the process referenced may not be registered;
		// conforming to it is a declaration, and the methods are what matter.
		if p := objc.GetProtocol(name); p != nil {
			protocols = append(protocols, p)
		}
	}
	return objc.RegisterClass("DKUWindowHost", objc.GetClass("NSObject"), protocols, nil, []objc.MethodDef{
		{Cmd: sel("userContentController:didReceiveScriptMessage:"), Fn: func(_ objc.ID, _ objc.SEL, _, message objc.ID) {
			cocoa.onMessage(goString(message.Send(sel("body"))))
		}},
		{Cmd: sel("windowShouldClose:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) bool {
			return cocoa.shouldClose()
		}},
		{Cmd: sel("windowWillClose:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
			cocoa.stop()
		}},
		{Cmd: sel("windowDidResize:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
			cocoa.sendStateIfChanged()
		}},
		// Without a UI delegate, WKWebView answers alert() with nothing and
		// confirm() with false, silently: the settings ask before dropping edits.
		{Cmd: sel("webView:runJavaScriptAlertPanelWithMessage:initiatedByFrame:completionHandler:"),
			Fn: func(_ objc.ID, _ objc.SEL, _, message, _, done objc.ID) {
				runAlert(goString(message), false)
				callBlock(done)
			}},
		{Cmd: sel("webView:runJavaScriptConfirmPanelWithMessage:initiatedByFrame:completionHandler:"),
			Fn: func(_ objc.ID, _ objc.SEL, _, message, _, done objc.ID) {
				ok := runAlert(goString(message), true)
				var arg uintptr
				if ok {
					arg = 1
				}
				callBlock(done, arg)
			}},
		// A page asking for a second window gets the default browser instead:
		// window.js already sends its links there, and this is what is left.
		{Cmd: sel("webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:"),
			Fn: func(_ objc.ID, _ objc.SEL, _, _, action, _ objc.ID) objc.ID {
				u := action.Send(sel("request")).Send(sel("URL")).Send(sel("absoluteString"))
				openOutside(goString(u))
				return 0
			}},
	})
}

// windowClass is an NSWindow that stays silent. A key the page does not use
// (I, F… on the canvas) travels up the responder chain to the window, whose
// default is to beep; the page has already had its chance by then, so there is
// nothing left to say.
func windowClass() objc.Class {
	if c := objc.GetClass("DKUWindow"); c != 0 {
		return c
	}
	c, err := objc.RegisterClass("DKUWindow", objc.GetClass("NSWindow"), nil, nil, []objc.MethodDef{
		{Cmd: sel("noResponderFor:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.SEL) {}},
		{Cmd: sel("keyDown:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {}},
	})
	if err != nil {
		return objc.GetClass("NSWindow")
	}
	return c
}

// callBlock runs an Objective-C block handed in by the system. purego's own
// Block.Invoke only knows blocks made in Go; a block is a structure whose third
// word, after isa and flags, is the function it stands for.
func callBlock(b objc.ID, args ...uintptr) {
	if b == 0 {
		return
	}
	p := *(*unsafe.Pointer)(unsafe.Pointer(&b))
	invoke := *(*uintptr)(unsafe.Add(p, 16))
	purego.SyscallN(invoke, append([]uintptr{uintptr(b)}, args...)...)
}

// runAlert asks with the system's alert, which is what a browser does too.
func runAlert(message string, confirm bool) bool {
	alert := class("NSAlert").Send(sel("new"))
	alert.Send(sel("setMessageText:"), nsString(message))
	alert.Send(sel("addButtonWithTitle:"), nsString("OK"))
	if confirm {
		alert.Send(sel("addButtonWithTitle:"), nsString("Annuler"))
	}
	return objc.Send[int](alert, sel("runModal")) == nsAlertFirstButtonReturn
}

func (w *cocoaWindow) build(url string, delegate objc.ID) {
	w.app = class("NSApplication").Send(sel("sharedApplication"))
	w.app.Send(sel("setActivationPolicy:"), nsActivationPolicyRegular)
	w.app.Send(sel("setMainMenu:"), mainMenu())

	frame := nsRect{0, 0, 1440, 900}
	w.win = objc.ID(windowClass()).Send(sel("alloc")).Send(sel("initWithContentRect:styleMask:backing:defer:"),
		frame,
		uint(nsWindowStyleTitled|nsWindowStyleClosable|nsWindowStyleMiniaturizable|nsWindowStyleResizable|nsWindowStyleFullSizeView),
		uint(nsBackingStoreBuffered), false)
	w.win.Send(sel("setTitle:"), nsString(Title))
	w.win.Send(sel("setTitlebarAppearsTransparent:"), true)
	w.win.Send(sel("setTitleVisibility:"), nsWindowTitleHidden)
	for i := 0; i < 3; i++ { // close, miniaturize, zoom
		w.win.Send(sel("standardWindowButton:"), i).Send(sel("setHidden:"), true)
	}
	w.win.Send(sel("center"))
	// The window comes back where it was left, which the system remembers
	// under this name.
	w.win.Send(sel("setFrameAutosaveName:"), nsString(AppName))
	w.win.Send(sel("setDelegate:"), delegate)

	config := class("WKWebViewConfiguration").Send(sel("new"))
	ucc := config.Send(sel("userContentController"))
	script := class("WKUserScript").Send(sel("alloc")).Send(sel("initWithSource:injectionTime:forMainFrameOnly:"),
		nsString(hostScript(host{Platform: "darwin", HitTest: hitTestPage}, "m => window.webkit.messageHandlers.dku.postMessage(m)")),
		wkInjectAtDocumentStart, true)
	ucc.Send(sel("addUserScript:"), script)
	ucc.Send(sel("addScriptMessageHandler:name:"), delegate, nsString("dku"))

	w.view = class("WKWebView").Send(sel("alloc")).Send(sel("initWithFrame:configuration:"), frame, config)
	w.view.Send(sel("setUIDelegate:"), delegate)
	if os.Getenv("DKU_DEVTOOLS") != "" {
		w.view.Send(sel("setInspectable:"), true)
	}
	// The window's own background shows until the page has painted.
	w.view.Send(sel("setValue:forKey:"), class("NSNumber").Send(sel("numberWithBool:"), false), nsString("drawsBackground"))
	w.setTheme(false)
	w.win.Send(sel("setContentView:"), w.view)

	request := class("NSURLRequest").Send(sel("requestWithURL:"), class("NSURL").Send(sel("URLWithString:"), nsString(url)))
	w.view.Send(sel("loadRequest:"), request)
	w.win.Send(sel("makeKeyAndOrderFront:"), objc.ID(0))
	w.app.Send(sel("activateIgnoringOtherApps:"), true)
}

// mainMenu is the menu bar a Mac application must have: without its Edit menu
// the WebView receives no copy or paste, since those keys are menu shortcuts.
// Quitting goes through the window's close, which asks the page first.
func mainMenu() objc.ID {
	bar := class("NSMenu").Send(sel("new"))
	add := func(menu objc.ID, title, action, key string) {
		item := class("NSMenuItem").Send(sel("alloc")).Send(sel("initWithTitle:action:keyEquivalent:"),
			nsString(title), sel(action), nsString(key))
		menu.Send(sel("addItem:"), item)
	}
	sub := func(title string) objc.ID {
		menu := class("NSMenu").Send(sel("alloc")).Send(sel("initWithTitle:"), nsString(title))
		item := class("NSMenuItem").Send(sel("new"))
		item.Send(sel("setSubmenu:"), menu)
		bar.Send(sel("addItem:"), item)
		return menu
	}
	app := sub(AppName)
	add(app, "Masquer "+AppName, "hide:", "h")
	add(app, "Quitter "+AppName, "performClose:", "q")
	edit := sub("Édition")
	add(edit, "Annuler", "undo:", "z")
	add(edit, "Rétablir", "redo:", "Z")
	add(edit, "Couper", "cut:", "x")
	add(edit, "Copier", "copy:", "c")
	add(edit, "Coller", "paste:", "v")
	add(edit, "Tout sélectionner", "selectAll:", "a")
	win := sub("Fenêtre")
	add(win, "Réduire", "performMiniaturize:", "m")
	add(win, "Fermer", "performClose:", "w")
	return bar
}

func (w *cocoaWindow) shouldClose() bool {
	if w.closing || w.gate.request() {
		w.closing = true
		return true
	}
	w.eval(closingScript)
	return false
}

// stop ends the run loop once the window has gone. stop: only takes effect
// after the event being handled, so an empty one is posted behind it.
func (w *cocoaWindow) stop() {
	w.app.Send(sel("stop:"), objc.ID(0))
	event := class("NSEvent").Send(sel("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:"),
		uint(nsEventTypeAppDefined), nsPoint{}, uint(0), float64(0), 0, objc.ID(0), int16(0), 0, 0)
	w.app.Send(sel("postEvent:atStart:"), event, true)
}

func (w *cocoaWindow) isZoomed() bool { return objc.Send[bool](w.win, sel("isZoomed")) }

func (w *cocoaWindow) sendStateIfChanged() {
	if z := w.isZoomed(); z != w.maximized {
		w.maximized = z
		w.eval(stateScript(z))
	}
}

func (w *cocoaWindow) eval(js string) {
	w.view.Send(sel("evaluateJavaScript:completionHandler:"), nsString(js), objc.ID(0))
}

// setTheme paints the window's background, which shows until the page does,
// and draws the menus and alerts in the page's theme.
func (w *cocoaWindow) setTheme(dark bool) {
	r, g, b := pageBackground(dark)
	color := class("NSColor").Send(sel("colorWithSRGBRed:green:blue:alpha:"),
		float64(r)/255, float64(g)/255, float64(b)/255, float64(1))
	w.win.Send(sel("setBackgroundColor:"), color)
	name := "NSAppearanceNameAqua"
	if dark {
		name = "NSAppearanceNameDarkAqua"
	}
	w.app.Send(sel("setAppearance:"), class("NSAppearance").Send(sel("appearanceNamed:"), nsString(name)))
}

func (w *cocoaWindow) onMessage(m string) {
	kind, arg := splitMessage(m)
	switch kind {
	case "min":
		w.win.Send(sel("miniaturize:"), objc.ID(0))
	case "max":
		w.win.Send(sel("zoom:"), objc.ID(0))
	case "close":
		w.closing = true
		w.win.Send(sel("close"))
	case "stay":
		w.gate.stay()
	case "drag":
		// The press is still the event being handled: the system takes the
		// move over from it, with the snapping and the spaces it does for a
		// title bar.
		w.win.Send(sel("performWindowDragWithEvent:"), w.app.Send(sel("currentEvent")))
	case "open":
		openOutside(arg)
	case "theme":
		w.setTheme(arg == "dark")
	case "ready":
		w.maximized = w.isZoomed()
		w.eval(stateScript(w.maximized))
	}
}
