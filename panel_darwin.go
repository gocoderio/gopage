package main

// The window: a split view with the chat on the left and, on the right, an
// address field above the browser panel. It is made with Apple's frameworks,
// which are called through purego, so that the program builds without cgo.
// Objects made here live as long as the program, or are autoreleased.

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type nsPoint struct {
	_    structs.HostLayout
	X, Y float64
}

type nsSize struct {
	_             structs.HostLayout
	Width, Height float64
}

type nsRect struct {
	_      structs.HostLayout
	Origin nsPoint
	Size   nsSize
}

func rect(x, y, w, h float64) nsRect {
	return nsRect{Origin: nsPoint{X: x, Y: y}, Size: nsSize{Width: w, Height: h}}
}

var selectors sync.Map // name -> objc.SEL

func sel(name string) objc.SEL {
	if s, ok := selectors.Load(name); ok {
		return s.(objc.SEL)
	}
	s := objc.RegisterName(name)
	selectors.Store(name, s)
	return s
}

// class gives the class of that name. A wrong name stops the program here,
// with the name, and not later with a call on nothing.
func class(name string) objc.ID {
	c := objc.GetClass(name)
	if c == 0 {
		log.Fatalf("window: there is no class %s", name)
	}
	return objc.ID(c)
}

// send calls a method that returns an object or nothing. A method that the
// object does not have stops the program here with its name.
func send(id objc.ID, name string, args ...any) objc.ID {
	return id.Send(checked(id, name), args...)
}

func sendTo[T any](id objc.ID, name string, args ...any) T {
	return objc.Send[T](id, checked(id, name), args...)
}

func checked(id objc.ID, name string) objc.SEL {
	s := sel(name)
	if id == 0 {
		log.Panicf("window: %s was sent to nothing", name)
	}
	if !objc.Send[bool](id, sel("respondsToSelector:"), s) {
		log.Panicf("window: the object does not have the method %s", name)
	}
	return s
}

func create(className string) objc.ID { return send(send(class(className), "alloc"), "init") }

// nsString gives s as an autoreleased NSString.
func nsString(s string) objc.ID {
	if s == "" {
		return send(class("NSString"), "string")
	}
	const utf8 = 4
	str := send(send(class("NSString"), "alloc"), "initWithBytes:length:encoding:", unsafe.StringData(s), len(s), utf8)
	if str == 0 { // not UTF-8
		return nsString(strings.ToValidUTF8(s, "�"))
	}
	return send(str, "autorelease")
}

func goString(str objc.ID) string {
	if str == 0 {
		return ""
	}
	return strings.Clone(sendTo[string](str, "UTF8String"))
}

// nsURL gives the address that text is, or 0.
func nsURL(text string) objc.ID {
	t := fullAddress(text)
	if t == "" {
		return 0
	}
	return send(class("NSURL"), "URLWithString:", nsString(t))
}

func load(webView, url objc.ID) {
	send(webView, "loadRequest:", send(class("NSURLRequest"), "requestWithURL:", url))
}

// The window's state. It is read and changed on the main thread only.
var (
	app, controller, window, split objc.ID
	chatView, panelView, urlField  objc.ID
	titleText, shimText, waitText  string
	homeAddress, chatAddress       string
	pendingNav                     func(panelAnswer) // the navigation that waits for its page
)

// windowReady is closed when the window is there.
var windowReady = make(chan struct{})

var (
	jobsMu sync.Mutex
	jobs   []func()
)

// onMain runs fn on the main thread, after the calls made before it.
func onMain(fn func()) {
	jobsMu.Lock()
	jobs = append(jobs, fn)
	jobsMu.Unlock()
	controller.Send(sel("performSelectorOnMainThread:withObject:waitUntilDone:"), sel("runJobs:"), objc.ID(0), false)
}

func runJobs(self objc.ID, cmd objc.SEL, _ objc.ID) {
	jobsMu.Lock()
	todo := jobs
	jobs = nil
	jobsMu.Unlock()
	for _, job := range todo {
		job()
	}
}

// LoadChat shows url in the left pane.
func LoadChat(url string) {
	onMain(func() {
		chatAddress = url // the window may not be there yet
		if target := nsURL(url); target != 0 && chatView != 0 {
			load(chatView, target)
		}
	})
}

func panelAddress() string {
	url := send(panelView, "URL")
	if url == 0 {
		return ""
	}
	return goString(send(url, "absoluteString"))
}

func finishNav(err error) {
	answer := pendingNav
	if answer == nil {
		return
	}
	pendingNav = nil
	if err != nil {
		answer(panelAnswer{err: err})
		return
	}
	// The page is asked for its title: the web view's own copy of it can
	// still be empty when the page has just loaded.
	info := PageInfo{URL: panelAddress(), Title: goString(send(panelView, "title"))}
	evaluate("return document.title", func(title panelAnswer) {
		if title.err == nil {
			info.Title = title.text
		}
		data, _ := json.Marshal(info)
		answer(panelAnswer{text: string(data)})
	})
}

// navigate is the AI's navigation: one at a time, a newer one replaces the older.
func navigate(text string, answer func(panelAnswer)) {
	finishNav(errors.New("Replaced by a newer navigation."))
	url := nsURL(text)
	if url == 0 {
		answer(panelAnswer{err: errors.New("Not a valid address: " + text)})
		return
	}
	pendingNav = answer
	load(panelView, url)
}

// evaluate runs body, the inside of an async function, in the panel's page.
func evaluate(body string, answer func(panelAnswer)) {
	var done objc.Block
	done = objc.NewBlock(func(_ objc.Block, result, failure objc.ID) {
		defer done.Release()
		if failure != 0 {
			message := send(send(failure, "userInfo"), "objectForKey:", nsString("WKJavaScriptExceptionMessage"))
			if message == 0 || !sendTo[bool](message, "isKindOfClass:", class("NSString")) {
				message = send(failure, "localizedDescription")
			}
			answer(panelAnswer{err: errors.New(goString(message))})
			return
		}
		if result != 0 && !sendTo[bool](result, "isKindOfClass:", class("NSString")) {
			result = send(result, "description")
		}
		answer(panelAnswer{text: goString(result)})
	})
	send(panelView, "callAsyncJavaScript:arguments:inFrame:inContentWorld:completionHandler:",
		nsString(body), objc.ID(0), objc.ID(0), send(class("WKContentWorld"), "pageWorld"), done)
}

func addMenuItem(menu objc.ID, title, action, key string, target objc.ID) {
	item := send(menu, "addItemWithTitle:action:keyEquivalent:", nsString(title), sel(action), nsString(key))
	if target != 0 {
		send(item, "setTarget:", target)
	}
}

func addMenu(bar objc.ID, title string) objc.ID {
	item := create("NSMenuItem")
	menu := send(send(class("NSMenu"), "alloc"), "initWithTitle:", nsString(title))
	send(item, "setSubmenu:", menu)
	send(bar, "addItem:", item)
	return menu
}

func buildMenu() {
	bar := create("NSMenu")
	addMenuItem(addMenu(bar, ""), "Quit "+titleText, "terminate:", "q", 0)

	edit := addMenu(bar, "Edit")
	addMenuItem(edit, "Undo", "undo:", "z", 0)
	addMenuItem(edit, "Redo", "redo:", "Z", 0)
	send(edit, "addItem:", send(class("NSMenuItem"), "separatorItem"))
	addMenuItem(edit, "Cut", "cut:", "x", 0)
	addMenuItem(edit, "Copy", "copy:", "c", 0)
	addMenuItem(edit, "Paste", "paste:", "v", 0)
	addMenuItem(edit, "Select All", "selectAll:", "a", 0)

	view := addMenu(bar, "View")
	addMenuItem(view, "Reload Panel", "reloadPanel:", "r", controller)
	addMenuItem(view, "Reload Chat", "reloadChat:", "R", controller)
	addMenuItem(view, "Open Address", "focusAddress:", "l", controller)

	send(app, "setMainMenu:", bar)
}

// pin adds to constraints: edge of view is gap from toEdge of the view to.
func pin(constraints, view objc.ID, edge string, to objc.ID, toEdge string, gap float64) {
	send(constraints, "addObject:", send(send(view, edge), "constraintEqualToAnchor:constant:", send(to, toEdge), gap))
}

func didFinishLaunching(self objc.ID, cmd objc.SEL, _ objc.ID) {
	buildMenu()

	const titled, closable, miniaturizable, resizable = 1, 2, 4, 8
	const buffered = 2
	frame := rect(0, 0, 1440, 900)
	window = send(send(class("NSWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		frame, titled|closable|miniaturizable|resizable, buffered, false)
	send(window, "setReleasedWhenClosed:", false)
	send(window, "setTitle:", nsString(titleText))
	sendTo[bool](window, "setFrameAutosaveName:", nsString("GoPageMain"))

	split = send(send(class("NSSplitView"), "alloc"), "initWithFrame:", frame)
	send(split, "setVertical:", true)
	const thinDivider = 2
	send(split, "setDividerStyle:", thinDivider)

	// Left: the chat.
	chatView = send(send(class("WKWebView"), "alloc"), "initWithFrame:configuration:", rect(0, 0, 620, 900), create("WKWebViewConfiguration"))
	send(chatView, "setNavigationDelegate:", controller)
	send(chatView, "setUIDelegate:", controller)

	// Right: an address field above the browser panel.
	right := send(send(class("NSView"), "alloc"), "initWithFrame:", rect(0, 0, 820, 900))
	urlField = send(send(class("NSTextField"), "alloc"), "initWithFrame:", rect(0, 0, 0, 0))
	send(urlField, "setTranslatesAutoresizingMaskIntoConstraints:", false)
	send(urlField, "setPlaceholderString:", nsString("Address"))
	send(urlField, "setTarget:", controller)
	send(urlField, "setAction:", sel("addressEntered:"))
	send(send(urlField, "cell"), "setScrollable:", true)
	send(send(urlField, "cell"), "setWraps:", false)

	config := create("WKWebViewConfiguration")
	send(config, "setApplicationNameForUserAgent:", nsString("Version/18.0 Safari/605.1.15"))
	send(send(config, "preferences"), "setJavaScriptCanOpenWindowsAutomatically:", true)
	const atDocumentStart = 0
	shim := send(send(class("WKUserScript"), "alloc"), "initWithSource:injectionTime:forMainFrameOnly:", nsString(shimText), atDocumentStart, true)
	send(send(config, "userContentController"), "addUserScript:", shim)
	panelView = send(send(class("WKWebView"), "alloc"), "initWithFrame:configuration:", rect(0, 0, 0, 0), config)
	send(panelView, "setTranslatesAutoresizingMaskIntoConstraints:", false)
	send(panelView, "setNavigationDelegate:", controller)
	send(panelView, "setUIDelegate:", controller)
	send(panelView, "setAllowsBackForwardNavigationGestures:", true)
	for _, view := range []objc.ID{panelView, chatView} { // macOS 13.3 and newer
		if objc.Send[bool](view, sel("respondsToSelector:"), sel("setInspectable:")) {
			send(view, "setInspectable:", true)
		}
	}
	send(right, "addSubview:", urlField)
	send(right, "addSubview:", panelView)
	// Constraints, not autoresizing: the split view resizes its panes before
	// the first layout, and autoresizing does not recover from that.
	constraints := send(class("NSMutableArray"), "array")
	pin(constraints, urlField, "topAnchor", right, "topAnchor", 6)
	pin(constraints, urlField, "leadingAnchor", right, "leadingAnchor", 8)
	pin(constraints, urlField, "trailingAnchor", right, "trailingAnchor", -8)
	pin(constraints, panelView, "topAnchor", urlField, "bottomAnchor", 6)
	pin(constraints, panelView, "leadingAnchor", right, "leadingAnchor", 0)
	pin(constraints, panelView, "trailingAnchor", right, "trailingAnchor", 0)
	pin(constraints, panelView, "bottomAnchor", right, "bottomAnchor", 0)
	send(class("NSLayoutConstraint"), "activateConstraints:", constraints)

	send(split, "addSubview:", chatView)
	send(split, "addSubview:", right)
	send(window, "setContentView:", split)
	send(window, "center")
	send(window, "makeKeyAndOrderFront:", objc.ID(0))
	send(app, "activateIgnoringOtherApps:", true)
	// The chat gets 40% of the window, once the window has its size.
	onMain(func() {
		send(split, "layoutSubtreeIfNeeded")
		send(split, "setPosition:ofDividerAtIndex:", sendTo[nsRect](split, "bounds").Size.Width*0.40, 0)
	})

	if target := nsURL(chatAddress); target != 0 {
		load(chatView, target)
	} else {
		send(chatView, "loadHTMLString:baseURL:", nsString(waitText), objc.ID(0))
	}
	if home := nsURL(homeAddress); home != 0 {
		load(panelView, home)
	}
	close(windowReady)
}

func showAddress() {
	send(urlField, "setStringValue:", nsString(panelAddress()))
}

// navigationFailed is for both ways that a navigation fails.
func navigationFailed(self objc.ID, cmd objc.SEL, webView, navigation, failure objc.ID) {
	if webView != panelView {
		return
	}
	const cancelled = -999 // a newer navigation took its place
	if goString(send(failure, "domain")) == "NSURLErrorDomain" && sendTo[int](failure, "code") == cancelled {
		return
	}
	finishNav(errors.New(goString(send(failure, "localizedDescription"))))
}

// RunApp shows the window and runs the app. It must be called on the main
// thread and does not return.
func RunApp(title, shimJS, waitHTML, homeURL string) {
	for _, framework := range []string{"Cocoa", "WebKit"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+framework+".framework/"+framework, purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
			log.Fatalf("window: %v", err)
		}
	}
	titleText, shimText, waitText, homeAddress = title, shimJS, waitHTML, homeURL

	controllerClass, err := objc.RegisterClass("GoPageController", objc.GetClass("NSObject"),
		[]*objc.Protocol{objc.GetProtocol("NSApplicationDelegate"), objc.GetProtocol("WKNavigationDelegate"), objc.GetProtocol("WKUIDelegate")},
		nil,
		[]objc.MethodDef{
			{Cmd: sel("runJobs:"), Fn: runJobs},
			{Cmd: sel("applicationDidFinishLaunching:"), Fn: didFinishLaunching},
			{Cmd: sel("applicationShouldTerminateAfterLastWindowClosed:"), Fn: func(self objc.ID, cmd objc.SEL, _ objc.ID) bool { return true }},
			{Cmd: sel("applicationWillTerminate:"), Fn: func(self objc.ID, cmd objc.SEL, _ objc.ID) { stopChat() }},
			{Cmd: sel("reloadPanel:"), Fn: func(self objc.ID, cmd objc.SEL, _ objc.ID) { send(panelView, "reload") }},
			{Cmd: sel("reloadChat:"), Fn: func(self objc.ID, cmd objc.SEL, _ objc.ID) { send(chatView, "reload") }},
			{Cmd: sel("focusAddress:"), Fn: func(self objc.ID, cmd objc.SEL, _ objc.ID) {
				sendTo[bool](window, "makeFirstResponder:", urlField)
			}},
			{Cmd: sel("addressEntered:"), Fn: func(self objc.ID, cmd objc.SEL, _ objc.ID) {
				if url := nsURL(goString(send(urlField, "stringValue"))); url != 0 {
					load(panelView, url)
				}
			}},
			{Cmd: sel("webView:didCommitNavigation:"), Fn: func(self objc.ID, cmd objc.SEL, webView, navigation objc.ID) {
				if webView == panelView {
					showAddress()
				}
			}},
			{Cmd: sel("webView:didFinishNavigation:"), Fn: func(self objc.ID, cmd objc.SEL, webView, navigation objc.ID) {
				if webView == panelView {
					showAddress()
					finishNav(nil)
				}
			}},
			{Cmd: sel("webView:didFailProvisionalNavigation:withError:"), Fn: navigationFailed},
			{Cmd: sel("webView:didFailNavigation:withError:"), Fn: navigationFailed},
			{Cmd: sel("webViewWebContentProcessDidTerminate:"), Fn: func(self objc.ID, cmd objc.SEL, webView objc.ID) {
				if webView == panelView {
					finishNav(errors.New("The page's process stopped."))
				}
			}},
			// A link or script that asks for a new window opens in the panel instead.
			{Cmd: sel("webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:"),
				Fn: func(self objc.ID, cmd objc.SEL, webView, configuration, action, features objc.ID) objc.ID {
					if request := send(action, "request"); request != 0 && send(request, "URL") != 0 {
						send(panelView, "loadRequest:", request)
					}
					return 0
				}},
		})
	if err != nil {
		log.Fatalf("window: %v", err)
	}

	pool := create("NSAutoreleasePool")
	app = send(class("NSApplication"), "sharedApplication")
	const regular = 0
	sendTo[bool](app, "setActivationPolicy:", regular)
	controller = send(send(objc.ID(controllerClass), "alloc"), "init")
	send(app, "setDelegate:", controller)
	send(pool, "drain")
	send(app, "run")
}
