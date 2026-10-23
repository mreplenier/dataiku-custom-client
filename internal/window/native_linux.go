//go:build linux

package window

import (
	"fmt"
	"log"
	"os"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The Linux window is GTK 4 with WebKitGTK 6, reached through purego: the
// libraries are opened when the window is, so the binary builds and runs
// without cgo, and a machine without them falls back to the Chromium window.
//
// It has no title bar. GTK keeps drawing its client-side frame around the page
// — the shadow, the rounded corners, the resize edges — and the page draws the
// window's buttons in its top bar (frame.go).

// gtkLib is the slice of GLib, GTK and WebKit the window uses, resolved from
// WebKit's library, which links the other three.
type gtkLib struct {
	gSetPrgname        func(string)
	gMainLoopNew       func(ctx uintptr, running bool) uintptr
	gMainLoopRun       func(loop uintptr)
	gMainLoopQuit      func(loop uintptr)
	gSignalConnectData func(instance uintptr, signal string, handler, data, destroy uintptr, flags int32) uint64
	gFree              func(p *byte)
	gValueInit         func(v *gValue, t uintptr) *gValue
	gValueSetBoolean   func(v *gValue, b bool)
	gObjectSetProperty func(obj uintptr, name string, v *gValue)

	gtkInitCheck                 func() bool
	gtkSettingsGetDefault        func() uintptr
	gtkWindowNew                 func() uintptr
	gtkWindowSetTitle            func(w uintptr, title string)
	gtkWindowSetDefaultSize      func(w uintptr, width, height int32)
	gtkWindowSetTitlebar         func(w, bar uintptr)
	gtkWindowSetChild            func(w, child uintptr)
	gtkWindowPresent             func(w uintptr)
	gtkWindowMinimize            func(w uintptr)
	gtkWindowMaximize            func(w uintptr)
	gtkWindowUnmaximize          func(w uintptr)
	gtkWindowIsMaximized         func(w uintptr) bool
	gtkWindowDestroy             func(w uintptr)
	gtkBoxNew                    func(orientation, spacing int32) uintptr
	gtkWidgetAddCSSClass         func(w uintptr, class string)
	gtkWidgetAddController       func(w, controller uintptr)
	gtkWidgetComputePoint        func(w, target uintptr, p, out *graphenePoint) bool
	gtkCSSProviderNew            func() uintptr
	gtkCSSProviderLoadFromData   func(p uintptr, data string, length int)
	gtkStyleContextAddForDisplay func(display, provider uintptr, priority uint32)
	gdkDisplayGetDefault         func() uintptr
	gtkGestureClickNew           func() uintptr
	gtkGestureDragNew            func() uintptr
	gtkGestureSingleSetButton    func(g uintptr, button uint32)
	gtkGestureSingleGetButton    func(g uintptr) uint32
	gtkGestureSetState           func(g uintptr, state int32) bool
	gtkGestureGroup              func(g, other uintptr)
	gtkGestureGetDevice          func(g uintptr) uintptr
	gtkControllerSetPhase        func(c uintptr, phase int32)
	gtkControllerGetEvent        func(c uintptr) uintptr
	gtkControllerGetEventTime    func(c uintptr) uint32
	gtkNativeGetSurface          func(n uintptr) uintptr
	gtkNativeGetSurfaceTransform func(n uintptr, x, y *float64)
	gdkToplevelBeginMove         func(s, device uintptr, button int32, x, y float64, time uint32)
	gdkToplevelShowWindowMenu    func(s, event uintptr) bool

	webkitWebViewNew               func() uintptr
	webkitWebViewGetContentManager func(v uintptr) uintptr
	webkitWebViewLoadURI           func(v uintptr, uri string)
	webkitWebViewEvaluate          func(v uintptr, script string, length int, world, source, cancellable, cb, data uintptr)
	webkitWebViewSetBackground     func(v uintptr, rgba *gdkRGBA)
	webkitWebViewGetTitle          func(v uintptr) string
	webkitWebViewGetSettings       func(v uintptr) uintptr
	webkitWebViewReload            func(v uintptr)
	webkitSettingsSetDevExtras     func(s uintptr, on bool)
	webkitUserScriptNew            func(source string, frames, when int32, allow, block uintptr) uintptr
	webkitUserScriptUnref          func(s uintptr)
	webkitContentManagerAddScript  func(m, s uintptr)
	webkitContentManagerRegister   func(m uintptr, name string, world uintptr) bool
	webkitHitTestIsEditable        func(h uintptr) bool
	webkitHitTestIsSelection       func(h uintptr) bool
	jscValueToString               func(v uintptr) *byte
}

type gValue struct {
	gType uintptr
	data  [2]uint64
}

type graphenePoint struct{ x, y float32 }

type gdkRGBA struct{ r, g, b, a float32 }

const (
	gTypeBoolean = 5 << 2 // G_TYPE_BOOLEAN, a fundamental type: its number is fixed

	gtkPhaseCapture    = 1
	gtkSequenceClaimed = 1
	gtkSequenceDenied  = 2

	webkitInjectTopFrame     = 1
	webkitInjectAtDocStart   = 0
	gtkStyleProviderPriority = 600 // GTK_STYLE_PROVIDER_PRIORITY_APPLICATION

	// GTK's own drag threshold (gtk-dnd-drag-threshold), squared.
	dragThreshold2 = 8 * 8
)

func loadGTK() (lib *gtkLib, err error) {
	h, err := purego.Dlopen("libwebkitgtk-6.0.so.4", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	// RegisterLibFunc panics on a symbol the library does not have: an older
	// GTK than the one this was written against is a missing window, not a crash.
	defer func() {
		if r := recover(); r != nil {
			lib, err = nil, fmt.Errorf("%v", r)
		}
	}()
	l := &gtkLib{}
	for name, fn := range map[string]any{
		"g_set_prgname":         &l.gSetPrgname,
		"g_main_loop_new":       &l.gMainLoopNew,
		"g_main_loop_run":       &l.gMainLoopRun,
		"g_main_loop_quit":      &l.gMainLoopQuit,
		"g_signal_connect_data": &l.gSignalConnectData,
		"g_free":                &l.gFree,
		"g_value_init":          &l.gValueInit,
		"g_value_set_boolean":   &l.gValueSetBoolean,
		"g_object_set_property": &l.gObjectSetProperty,

		"gtk_init_check":                              &l.gtkInitCheck,
		"gtk_settings_get_default":                    &l.gtkSettingsGetDefault,
		"gtk_window_new":                              &l.gtkWindowNew,
		"gtk_window_set_title":                        &l.gtkWindowSetTitle,
		"gtk_window_set_default_size":                 &l.gtkWindowSetDefaultSize,
		"gtk_window_set_titlebar":                     &l.gtkWindowSetTitlebar,
		"gtk_window_set_child":                        &l.gtkWindowSetChild,
		"gtk_window_present":                          &l.gtkWindowPresent,
		"gtk_window_minimize":                         &l.gtkWindowMinimize,
		"gtk_window_maximize":                         &l.gtkWindowMaximize,
		"gtk_window_unmaximize":                       &l.gtkWindowUnmaximize,
		"gtk_window_is_maximized":                     &l.gtkWindowIsMaximized,
		"gtk_window_destroy":                          &l.gtkWindowDestroy,
		"gtk_box_new":                                 &l.gtkBoxNew,
		"gtk_widget_add_css_class":                    &l.gtkWidgetAddCSSClass,
		"gtk_widget_add_controller":                   &l.gtkWidgetAddController,
		"gtk_widget_compute_point":                    &l.gtkWidgetComputePoint,
		"gtk_css_provider_new":                        &l.gtkCSSProviderNew,
		"gtk_css_provider_load_from_data":             &l.gtkCSSProviderLoadFromData,
		"gtk_style_context_add_provider_for_display":  &l.gtkStyleContextAddForDisplay,
		"gdk_display_get_default":                     &l.gdkDisplayGetDefault,
		"gtk_gesture_click_new":                       &l.gtkGestureClickNew,
		"gtk_gesture_drag_new":                        &l.gtkGestureDragNew,
		"gtk_gesture_single_set_button":               &l.gtkGestureSingleSetButton,
		"gtk_gesture_single_get_current_button":       &l.gtkGestureSingleGetButton,
		"gtk_gesture_set_state":                       &l.gtkGestureSetState,
		"gtk_gesture_group":                           &l.gtkGestureGroup,
		"gtk_gesture_get_device":                      &l.gtkGestureGetDevice,
		"gtk_event_controller_set_propagation_phase":  &l.gtkControllerSetPhase,
		"gtk_event_controller_get_current_event":      &l.gtkControllerGetEvent,
		"gtk_event_controller_get_current_event_time": &l.gtkControllerGetEventTime,
		"gtk_native_get_surface":                      &l.gtkNativeGetSurface,
		"gtk_native_get_surface_transform":            &l.gtkNativeGetSurfaceTransform,
		"gdk_toplevel_begin_move":                     &l.gdkToplevelBeginMove,
		"gdk_toplevel_show_window_menu":               &l.gdkToplevelShowWindowMenu,

		"webkit_web_view_new":                                         &l.webkitWebViewNew,
		"webkit_web_view_get_user_content_manager":                    &l.webkitWebViewGetContentManager,
		"webkit_web_view_load_uri":                                    &l.webkitWebViewLoadURI,
		"webkit_web_view_evaluate_javascript":                         &l.webkitWebViewEvaluate,
		"webkit_web_view_set_background_color":                        &l.webkitWebViewSetBackground,
		"webkit_web_view_get_title":                                   &l.webkitWebViewGetTitle,
		"webkit_web_view_get_settings":                                &l.webkitWebViewGetSettings,
		"webkit_web_view_reload":                                      &l.webkitWebViewReload,
		"webkit_settings_set_enable_developer_extras":                 &l.webkitSettingsSetDevExtras,
		"webkit_user_script_new":                                      &l.webkitUserScriptNew,
		"webkit_user_script_unref":                                    &l.webkitUserScriptUnref,
		"webkit_user_content_manager_add_script":                      &l.webkitContentManagerAddScript,
		"webkit_user_content_manager_register_script_message_handler": &l.webkitContentManagerRegister,
		"webkit_hit_test_result_context_is_editable":                  &l.webkitHitTestIsEditable,
		"webkit_hit_test_result_context_is_selection":                 &l.webkitHitTestIsSelection,
		"jsc_value_to_string":                                         &l.jscValueToString,
	} {
		purego.RegisterLibFunc(fn, h, name)
	}
	return l, nil
}

// gtkWindow is the one window of the process. GTK calls back into C function
// pointers, which purego can only make a limited number of, so the callbacks
// are made once and find the window here.
type gtkWindow struct {
	lib      *gtkLib
	win      uintptr
	view     uintptr
	loop     uintptr
	devtools bool

	region  dragRegion
	press   struct{ x, y float64 }
	moving  bool
	gate    closeGate
	closing bool
}

var (
	current   *gtkWindow
	callbacks struct {
		once                                            sync.Once
		message, pressed, dragBegin, dragUpdate         uintptr
		closeRequest, maximized, title, menu, terminate uintptr
	}
)

// Open shows the interface in a GTK window and returns once it is closed.
func Open(url string) error {
	lib, err := loadGTK()
	if err != nil {
		return fmt.Errorf("%w : WebKitGTK 6 indisponible (%v)", ErrNoNativeWindow, err)
	}
	// The program name is the window's Wayland app id, which is how the desktop
	// matches a window to a launcher; the Chromium window goes by the same one.
	lib.gSetPrgname("dku")
	if !lib.gtkInitCheck() {
		return fmt.Errorf("%w : pas d'affichage", ErrNoNativeWindow)
	}
	w := &gtkWindow{lib: lib, devtools: os.Getenv("DKU_DEVTOOLS") != ""}
	current = w
	makeCallbacks()
	w.build(url)
	lib.gMainLoopRun(w.loop)
	return nil
}

func makeCallbacks() {
	callbacks.once.Do(func() {
		callbacks.message = purego.NewCallback(func(_, value, _ uintptr) {
			current.onMessage(value)
		})
		callbacks.pressed = purego.NewCallback(func(g uintptr, n int32, x, y float64, _ uintptr) {
			current.onPressed(g, n, x, y)
		})
		callbacks.dragBegin = purego.NewCallback(func(g uintptr, x, y float64, _ uintptr) {
			current.onDragBegin(g, x, y)
		})
		callbacks.dragUpdate = purego.NewCallback(func(g uintptr, dx, dy float64, _ uintptr) {
			current.onDragUpdate(g, dx, dy)
		})
		callbacks.closeRequest = purego.NewCallback(func(_, _ uintptr) uintptr {
			return current.onCloseRequest()
		})
		callbacks.maximized = purego.NewCallback(func(_, _, _ uintptr) {
			current.sendState()
		})
		callbacks.title = purego.NewCallback(func(_, _, _ uintptr) {
			current.lib.gtkWindowSetTitle(current.win, current.lib.webkitWebViewGetTitle(current.view))
		})
		callbacks.menu = purego.NewCallback(func(_, _, hit, _ uintptr) uintptr {
			return current.onContextMenu(hit)
		})
		callbacks.terminate = purego.NewCallback(func(view uintptr, _ int32, _ uintptr) {
			// A web process that crashed or was killed for its memory leaves a blank
			// window behind; the page reloads from the server, which kept its state.
			log.Printf("dku: le processus web de la fenêtre s'est arrêté, rechargement")
			current.lib.webkitWebViewReload(view)
		})
	})
}

func (w *gtkWindow) connect(instance uintptr, signal string, cb uintptr) {
	w.lib.gSignalConnectData(instance, signal, cb, 0, 0, 0)
}

func (w *gtkWindow) build(url string) {
	l := w.lib
	w.loop = l.gMainLoopNew(0, false)
	w.win = l.gtkWindowNew()
	l.gtkWindowSetTitle(w.win, "Dataiku")
	l.gtkWindowSetDefaultSize(w.win, 1440, 900)

	// An empty title bar widget rather than an undecorated window: undecorated,
	// GTK would also drop the shadow and the edges the window is resized from.
	// The theme gives a title bar a height and a background, taken back here.
	bar := l.gtkBoxNew(0, 0)
	l.gtkWidgetAddCSSClass(bar, "dku-no-titlebar")
	l.gtkWindowSetTitlebar(w.win, bar)
	// GTK only rounds a window's top corners, the title bar's. Windows 11 and
	// macOS round all four, and the window should look the same on all three.
	l.gtkWidgetAddCSSClass(w.win, "dku-window")
	css := l.gtkCSSProviderNew()
	l.gtkCSSProviderLoadFromData(css, ".dku-no-titlebar { min-height: 0; padding: 0; margin: 0; border: none; background: none; box-shadow: none; }"+
		" window.dku-window.csd:not(.maximized):not(.tiled):not(.tiled-top):not(.tiled-bottom):not(.tiled-left):not(.tiled-right):not(.fullscreen) { border-radius: 10px; }", -1)
	l.gtkStyleContextAddForDisplay(l.gdkDisplayGetDefault(), css, gtkStyleProviderPriority)

	w.view = l.webkitWebViewNew()
	if w.devtools {
		l.webkitSettingsSetDevExtras(l.webkitWebViewGetSettings(w.view), true)
	}
	w.setTheme(false)
	ucm := l.webkitWebViewGetContentManager(w.view)
	script := l.webkitUserScriptNew(
		hostScript(host{Platform: "linux", HitTest: hitTestRegion}, "m => window.webkit.messageHandlers.dku.postMessage(m)"),
		webkitInjectTopFrame, webkitInjectAtDocStart, 0, 0)
	l.webkitContentManagerAddScript(ucm, script)
	l.webkitUserScriptUnref(script)
	l.webkitContentManagerRegister(ucm, "dku", 0)
	w.connect(ucm, "script-message-received::dku", callbacks.message)
	w.connect(w.view, "notify::title", callbacks.title)
	w.connect(w.view, "context-menu", callbacks.menu)
	w.connect(w.view, "web-process-terminated", callbacks.terminate)

	// Presses in the bar are caught on the window, in the capture phase, before
	// WebKit sees them. A click gesture for the double-click and the window
	// menu, a drag gesture for the move, grouped so that claiming one claims
	// both: the move only starts once the press has travelled, like
	// GtkWindowHandle's, because a move started on the press hands its release
	// to the compositor, and the second press of a double-click would then
	// arrive as a first one.
	click := l.gtkGestureClickNew()
	l.gtkGestureSingleSetButton(click, 0)
	l.gtkControllerSetPhase(click, gtkPhaseCapture)
	w.connect(click, "pressed", callbacks.pressed)
	drag := l.gtkGestureDragNew()
	l.gtkGestureSingleSetButton(drag, 1)
	l.gtkControllerSetPhase(drag, gtkPhaseCapture)
	w.connect(drag, "drag-begin", callbacks.dragBegin)
	w.connect(drag, "drag-update", callbacks.dragUpdate)
	l.gtkGestureGroup(click, drag)
	l.gtkWidgetAddController(w.win, click)
	l.gtkWidgetAddController(w.win, drag)

	w.connect(w.win, "close-request", callbacks.closeRequest)
	w.connect(w.win, "notify::maximized", callbacks.maximized)

	l.gtkWindowSetChild(w.win, w.view)
	l.webkitWebViewLoadURI(w.view, url)
	l.gtkWindowPresent(w.win)
}

// inBar says whether a press at (x, y), in the window's coordinates, moves it.
func (w *gtkWindow) inBar(x, y float64) bool {
	var p graphenePoint
	if !w.lib.gtkWidgetComputePoint(w.win, w.view, &graphenePoint{float32(x), float32(y)}, &p) {
		return false
	}
	return w.region.contains(float64(p.x), float64(p.y))
}

func (w *gtkWindow) onPressed(g uintptr, n int32, x, y float64) {
	l := w.lib
	if !w.inBar(x, y) {
		l.gtkGestureSetState(g, gtkSequenceDenied)
		return
	}
	l.gtkGestureSetState(g, gtkSequenceClaimed)
	switch button := l.gtkGestureSingleGetButton(g); {
	case button == 3:
		l.gdkToplevelShowWindowMenu(l.gtkNativeGetSurface(w.win), l.gtkControllerGetEvent(g))
	case button == 1 && n == 2:
		w.toggleMaximized()
	}
}

func (w *gtkWindow) onDragBegin(g uintptr, x, y float64) {
	if !w.inBar(x, y) {
		w.lib.gtkGestureSetState(g, gtkSequenceDenied)
		return
	}
	w.press.x, w.press.y, w.moving = x, y, false
}

func (w *gtkWindow) onDragUpdate(g uintptr, dx, dy float64) {
	if w.moving || dx*dx+dy*dy < dragThreshold2 {
		return
	}
	w.moving = true
	l := w.lib
	// begin_move wants the surface's coordinates, which start at the shadow
	// around the window rather than at the window itself.
	var tx, ty float64
	l.gtkNativeGetSurfaceTransform(w.win, &tx, &ty)
	l.gdkToplevelBeginMove(l.gtkNativeGetSurface(w.win), l.gtkGestureGetDevice(g), 1,
		w.press.x+tx, w.press.y+ty, l.gtkControllerGetEventTime(g))
}

func (w *gtkWindow) onContextMenu(hit uintptr) uintptr {
	// WebKit's own menu offers Back, Forward and Reload, which mean nothing in a
	// window of one page; it stays where it edits, for cut and paste.
	if w.devtools || w.lib.webkitHitTestIsEditable(hit) || w.lib.webkitHitTestIsSelection(hit) {
		return 0
	}
	return 1
}

func (w *gtkWindow) onCloseRequest() uintptr {
	if w.closing || w.gate.request() {
		w.shut()
		return 1
	}
	w.eval(closingScript)
	return 1
}

func (w *gtkWindow) shut() {
	if w.closing {
		return
	}
	w.closing = true
	w.lib.gtkWindowDestroy(w.win)
	w.lib.gMainLoopQuit(w.loop)
}

func (w *gtkWindow) toggleMaximized() {
	if w.lib.gtkWindowIsMaximized(w.win) {
		w.lib.gtkWindowUnmaximize(w.win)
	} else {
		w.lib.gtkWindowMaximize(w.win)
	}
}

func (w *gtkWindow) sendState() {
	w.eval(stateScript(w.lib.gtkWindowIsMaximized(w.win)))
}

func (w *gtkWindow) eval(js string) {
	w.lib.webkitWebViewEvaluate(w.view, js, -1, 0, 0, 0, 0, 0)
}

// setTheme paints what shows before the page does, and has GTK draw the
// window menu in the page's theme.
func (w *gtkWindow) setTheme(dark bool) {
	r, g, b := pageBackground(dark)
	w.lib.webkitWebViewSetBackground(w.view, &gdkRGBA{float32(r) / 255, float32(g) / 255, float32(b) / 255, 1})
	var v gValue
	w.lib.gValueInit(&v, gTypeBoolean)
	w.lib.gValueSetBoolean(&v, dark)
	w.lib.gObjectSetProperty(w.lib.gtkSettingsGetDefault(), "gtk-application-prefer-dark-theme", &v)
}

func (w *gtkWindow) onMessage(value uintptr) {
	p := w.lib.jscValueToString(value)
	if p == nil {
		return
	}
	m := cString(p)
	w.lib.gFree(p)

	kind, arg := splitMessage(m)
	switch kind {
	case "region":
		if r, err := parseRegion(arg); err == nil {
			w.region = r
		}
	case "min":
		w.lib.gtkWindowMinimize(w.win)
	case "max":
		w.toggleMaximized()
	case "close":
		w.shut()
	case "stay":
		w.gate.stay()
	case "open":
		openOutside(arg)
	case "theme":
		w.setTheme(arg == "dark")
	case "ready":
		w.sendState()
	}
}

// cString copies a NUL-terminated C string.
func cString(p *byte) string {
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}
