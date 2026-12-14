package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
#include "panel.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

type panelAnswer struct {
	text string
	err  error
}

var (
	lastRequest atomic.Uint64
	waiting     sync.Map // request id -> chan panelAnswer
)

//export goPanelResult
func goPanelResult(reqID C.ulonglong, result *C.char, errText *C.char) {
	ch, ok := waiting.LoadAndDelete(uint64(reqID))
	if !ok {
		return // the caller gave up
	}
	var answer panelAnswer
	if errText != nil {
		answer.err = errors.New(C.GoString(errText))
	} else if result != nil {
		answer.text = C.GoString(result)
	}
	ch.(chan panelAnswer) <- answer
}

// ask sends one request to the panel and waits for its answer.
func ask(ctx context.Context, send func(reqID C.ulonglong)) (string, error) {
	reqID := lastRequest.Add(1)
	ch := make(chan panelAnswer, 1)
	waiting.Store(reqID, ch)
	send(C.ulonglong(reqID))
	select {
	case answer := <-ch:
		return answer.text, answer.err
	case <-ctx.Done():
		waiting.Delete(reqID)
		return "", ctx.Err()
	}
}

// PageInfo is what the panel shows after a navigation.
type PageInfo struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// Navigate loads url in the panel and waits until the page has loaded.
func Navigate(ctx context.Context, url string) (PageInfo, error) {
	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cURL))
	text, err := ask(ctx, func(reqID C.ulonglong) { C.panelNavigate(cURL, reqID) })
	if err != nil {
		return PageInfo{}, err
	}
	var info PageInfo
	if err := json.Unmarshal([]byte(text), &info); err != nil {
		return PageInfo{}, err
	}
	return info, nil
}

func evalBody(ctx context.Context, body string) (string, error) {
	cBody := C.CString(body)
	defer C.free(unsafe.Pointer(cBody))
	return ask(ctx, func(reqID C.ulonglong) { C.panelEval(cBody, reqID) })
}

// A string comes back as it is, anything else as JSON.
const formatValue = `
if (typeof __v === "string") return __v;
if (__v === undefined) return "undefined";
let __s;
try { __s = JSON.stringify(__v); } catch (e) {}
return __s === undefined ? String(__v) : __s;`

// Eval runs script in the panel's page and returns its value. The script may
// be one expression, such as `await gocoder.run(src)`, or statements that end
// with `return`. Promises are awaited.
func Eval(ctx context.Context, script string) (string, error) {
	marker := fmt.Sprint(lastRequest.Add(1))
	expression := strings.TrimRight(strings.TrimSpace(script), ";")
	text, err := evalBody(ctx, "globalThis.__bpRan = "+marker+";\nconst __v = await (\n"+expression+"\n);"+formatValue)
	if err == nil || !strings.Contains(err.Error(), "SyntaxError") {
		return text, err
	}
	// It did not parse as an expression, unless the script itself threw a
	// SyntaxError while it ran: then it must not run a second time.
	if ran, _ := evalBody(ctx, "return String(globalThis.__bpRan === "+marker+")"); ran == "true" {
		return text, err
	}
	return evalBody(ctx, "const __v = await (async () => {\n"+script+"\n})();"+formatValue)
}

//export goAppWillTerminate
func goAppWillTerminate() { stopChat() }

// LoadChat shows url in the left pane.
func LoadChat(url string) {
	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cURL))
	C.panelLoadChat(cURL)
}

// RunApp shows the window and runs the app. It must be called on the main
// thread and does not return.
func RunApp(title, shimJS, waitHTML, homeURL string) {
	C.panelRun(C.CString(title), C.CString(shimJS), C.CString(waitHTML), C.CString(homeURL))
}
