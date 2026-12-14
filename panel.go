package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
)

type panelAnswer struct {
	text string
	err  error
}

var lastRequest atomic.Uint64

// ask runs send on the main thread and waits for the answer that it gives.
func ask(ctx context.Context, send func(answer func(panelAnswer))) (string, error) {
	ch := make(chan panelAnswer, 1)
	onMain(func() {
		send(func(a panelAnswer) {
			select {
			case ch <- a:
			default: // answered before
			}
		})
	})
	select {
	case a := <-ch:
		return a.text, a.err
	case <-ctx.Done():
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
	text, err := ask(ctx, func(answer func(panelAnswer)) { navigate(url, answer) })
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
	return ask(ctx, func(answer func(panelAnswer)) { evaluate(body, answer) })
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

// fullAddress gives text as an address with a scheme: text with none is
// https, or http when it is on this computer. Empty text stays empty.
func fullAddress(text string) string {
	t := strings.TrimSpace(text)
	if t == "" || strings.Contains(t, "://") || strings.HasPrefix(t, "about:") {
		return t
	}
	if strings.HasPrefix(t, "localhost") || strings.HasPrefix(t, "127.0.0.1") {
		return "http://" + t
	}
	return "https://" + t
}
