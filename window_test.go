package main

// Tests of the real window: they open it, load pages from a server in this
// test, and use the panel through the MCP tools as a chat's AI does. They need
// a Mac with a screen session. `go test -short` leaves them out.

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var windowUp bool

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		os.Exit(m.Run())
	}
	// The app has the main thread, which this is, and the tests run beside it.
	go func() {
		select {
		case <-windowReady:
			windowUp = true
		case <-time.After(20 * time.Second):
			fmt.Fprintln(os.Stderr, "the window did not open in 20 seconds: its tests are skipped")
		}
		os.Exit(m.Run())
	}()
	RunApp("GoPage test", shimJS, "<p>test</p>", "")
}

const testPage = `<!doctype html><title>Test page</title>
<body><h1>Hello from the test page</h1><p id="out">nothing yet</p>
<script>
window.runs = 0;
window.add = (a, b) => a + b;
window.later = (v) => new Promise((done) => setTimeout(() => done(v), 30));
document.modelContext.registerTool({
  name: "add_numbers",
  description: "Adds two numbers. The second sentence is detail that a brief list leaves out.",
  inputSchema: { type: "object", properties: { a: { type: "number" }, b: { type: "number" } }, required: ["a", "b"] },
  execute: async ({ a, b }) => ({ sum: a + b }),
});
const gone = new AbortController();
document.modelContext.registerTool({ name: "removed_tool", description: "Is removed.", execute: () => 1 }, { signal: gone.signal });
gone.abort();
navigator.modelContext.registerTool({ name: "no_schema", description: "Has no schema", execute: () => "plain text" });
</script>`

// panel gives a client of the tools and the address of a server of test pages.
func panel(t *testing.T) (*mcp.ClientSession, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("the window's tests are left out with -short")
	}
	if !windowUp {
		t.Skip("there is no window")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, testPage)
	})
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><title>Plain</title><p>No tools here.</p>")
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return connect(t), server.URL
}

// call calls a tool and gives its text, and whether the tool reported an error.
func call(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return resultText(t, result), result.IsError
}

// ok calls a tool that must not fail.
func ok(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	text, failed := call(t, session, name, args)
	if failed {
		t.Fatalf("%s failed: %s", name, text)
	}
	return text
}

func eval(t *testing.T, session *mcp.ClientSession, script string) string {
	t.Helper()
	return ok(t, session, "browser_eval", map[string]any{"script": script})
}

func TestWindowOpenAndRead(t *testing.T) {
	session, base := panel(t)
	if got, want := ok(t, session, "browser_open", map[string]any{"url": base + "/page"}), "Opened "+base+"/page\nTitle: Test page"; got != want {
		t.Errorf("browser_open said %q, want %q", got, want)
	}
	text := ok(t, session, "browser_read", nil)
	for _, want := range []string{"Address: " + base + "/page", "Title: Test page", "Hello from the test page", "nothing yet"} {
		if !strings.Contains(text, want) {
			t.Errorf("browser_read lacks %q in:\n%s", want, text)
		}
	}
	short := ok(t, session, "browser_read", map[string]any{"max_chars": 5})
	if !strings.Contains(short, "\n\nHello\n[cut: ") {
		t.Errorf("browser_read with max_chars 5 gave:\n%s", short)
	}
}

func TestWindowOpenByName(t *testing.T) {
	session, base := panel(t)
	withSites(t, map[string]string{"testsite": base + "/plain"})
	if got := ok(t, session, "browser_open", map[string]any{"url": "TestSite"}); !strings.Contains(got, "Title: Plain") {
		t.Errorf("opening a site by name said %q", got)
	}
}

func TestWindowOpenFails(t *testing.T) {
	session, _ := panel(t)
	// A port that nothing listens on.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + listener.Addr().String() + "/"
	listener.Close()
	if text, failed := call(t, session, "browser_open", map[string]any{"url": address}); !failed || !strings.Contains(text, "could not open "+address) {
		t.Errorf("a refused connection: failed %v, %q", failed, text)
	}
	if text, failed := call(t, session, "browser_open", map[string]any{"url": "http://not an address"}); !failed || !strings.Contains(text, "Not a valid address") {
		t.Errorf("text that is no address: failed %v, %q", failed, text)
	}
}

func TestWindowEval(t *testing.T) {
	session, base := panel(t)
	ok(t, session, "browser_open", map[string]any{"url": base + "/page"})
	for script, want := range map[string]string{
		"1 + 1":                    "2",
		"add(40, 2);":              "42",
		"await later('done')":      "done",
		"document.title":           "Test page",
		"({a: [1, 'x'], b: null})": `{"a":[1,"x"],"b":null}`,
		"undefined":                "undefined",
		"'héllo ✓ 日本'":             "héllo ✓ 日本",
		"const a = 40; const b = 2; return a + b;":                                       "42",
		"if (add(1, 1) === 2) { return 'yes'; }\nreturn 'no';":                           "yes",
		"const v = await later(7); return {v};":                                          `{"v":7}`,
		"document.getElementById('out').textContent = 'changed'; return out.textContent": "changed",
	} {
		if got := eval(t, session, script); got != want {
			t.Errorf("%s\n  gave %q, want %q", script, got, want)
		}
	}
}

func TestWindowEvalErrors(t *testing.T) {
	session, base := panel(t)
	ok(t, session, "browser_open", map[string]any{"url": base + "/page"})
	if text, failed := call(t, session, "browser_eval", map[string]any{"script": "nosuchthing.go()"}); !failed || !strings.Contains(text, "ReferenceError") {
		t.Errorf("a script that throws: failed %v, %q", failed, text)
	}
	if text, failed := call(t, session, "browser_eval", map[string]any{"script": "this is not javascript ("}); !failed || !strings.Contains(text, "SyntaxError") {
		t.Errorf("a script that does not parse: failed %v, %q", failed, text)
	}
	// A script that throws a SyntaxError while it runs must run once, not
	// again as statements.
	if text, failed := call(t, session, "browser_eval", map[string]any{"script": "(runs++, JSON.parse('{'))"}); !failed || !strings.Contains(text, "SyntaxError") {
		t.Errorf("JSON.parse of bad text: failed %v, %q", failed, text)
	}
	if got := eval(t, session, "runs"); got != "1" {
		t.Errorf("the script ran %s times, want 1", got)
	}
}

func TestWindowWebTools(t *testing.T) {
	session, base := panel(t)
	ok(t, session, "browser_open", map[string]any{"url": base + "/page"})
	want := `[{"name":"add_numbers","does":"Adds two numbers.","inputs":["a","b"]},{"name":"no_schema","does":"Has no schema","inputs":[]}]`
	if got := ok(t, session, "list_web_tools", nil); got != want {
		t.Errorf("list_web_tools gave\n  %s, want\n  %s", got, want)
	}
	full := ok(t, session, "list_web_tools", map[string]any{"name": "add_numbers"})
	for _, part := range []string{"The second sentence is detail", `"required":["a","b"]`} {
		if !strings.Contains(full, part) {
			t.Errorf("one tool in full lacks %q: %s", part, full)
		}
	}
	if got := ok(t, session, "call_web_tool", map[string]any{"name": "add_numbers", "arguments": map[string]any{"a": 40, "b": 2}}); got != `{"sum":42}` {
		t.Errorf("add_numbers gave %q", got)
	}
	if got := ok(t, session, "call_web_tool", map[string]any{"name": "no_schema"}); got != "plain text" {
		t.Errorf("a tool called with no arguments gave %q", got)
	}
	for _, name := range []string{"removed_tool", "never_there"} {
		text, failed := call(t, session, "call_web_tool", map[string]any{"name": name})
		if !failed || !strings.Contains(text, "No WebMCP tool named "+name) || !strings.Contains(text, "add_numbers, no_schema") {
			t.Errorf("calling %s: failed %v, %q", name, failed, text)
		}
	}
	if text, failed := call(t, session, "list_web_tools", map[string]any{"name": "never_there"}); !failed || !strings.Contains(text, "No WebMCP tool named never_there") {
		t.Errorf("asking for a tool that is not there: failed %v, %q", failed, text)
	}
}

func TestWindowPageWithoutTools(t *testing.T) {
	session, base := panel(t)
	ok(t, session, "browser_open", map[string]any{"url": base + "/plain"})
	if got := ok(t, session, "list_web_tools", nil); got != "[]" {
		t.Errorf("a page with no tools listed %q", got)
	}
	// The page's script sees modelContext in both places, as GoCoder looks for it.
	if got := eval(t, session, "['modelContext' in document, 'modelContext' in navigator]"); got != "[true,true]" {
		t.Errorf("modelContext in document and navigator: %s", got)
	}
}

func TestWindowNewerOpenReplacesOlder(t *testing.T) {
	session, base := panel(t)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer slow.Close()
	first := make(chan string, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := Navigate(ctx, slow.URL)
		first <- fmt.Sprint(err)
	}()
	time.Sleep(300 * time.Millisecond)
	ok(t, session, "browser_open", map[string]any{"url": base + "/plain"})
	select {
	case got := <-first:
		if !strings.Contains(got, "Replaced by a newer navigation") {
			t.Errorf("the older navigation ended with %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the older navigation never got an answer")
	}
}
