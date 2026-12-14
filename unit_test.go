package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFullAddress(t *testing.T) {
	for text, want := range map[string]string{
		"":                       "",
		"   ":                    "",
		"gocoder.io/app/":        "https://gocoder.io/app/",
		" example.com ":          "https://example.com",
		"localhost:3080/x":       "http://localhost:3080/x",
		"127.0.0.1:1234":         "http://127.0.0.1:1234",
		"http://example.com":     "http://example.com",
		"https://example.com/a":  "https://example.com/a",
		"about:blank":            "about:blank",
		"file:///tmp/index.html": "file:///tmp/index.html",
	} {
		if got := fullAddress(text); got != want {
			t.Errorf("fullAddress(%q) = %q, want %q", text, got, want)
		}
	}
}

func withSites(t *testing.T, s map[string]string) {
	old := sites
	sites = s
	t.Cleanup(func() { sites = old })
}

func TestSiteAddress(t *testing.T) {
	withSites(t, map[string]string{"gocoder": "https://gocoder.io/app/", "gocoder.io": "https://gocoder.io/app/"})
	for text, want := range map[string]string{
		"gocoder":                "https://gocoder.io/app/",
		" GoCoder ":              "https://gocoder.io/app/",
		"https://gocoder.io/":    "https://gocoder.io/app/",
		"http://gocoder.io":      "https://gocoder.io/app/",
		"gocoder.io/docs":        "gocoder.io/docs",
		"https://example.com/":   "https://example.com/",
		"https://gocoder.io/app": "https://gocoder.io/app",
	} {
		if got := siteAddress(text); got != want {
			t.Errorf("siteAddress(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestSiteList(t *testing.T) {
	withSites(t, map[string]string{})
	if got := siteList(); got != "" {
		t.Errorf("with no sites: %q, want nothing", got)
	}
	withSites(t, map[string]string{"b": "https://b.example", "a": "https://a.example"})
	want := " The user's sites, which can be opened by name: a = https://a.example; b = https://b.example."
	if got := siteList(); got != want {
		t.Errorf("siteList() = %q, want %q", got, want)
	}
}

func resultText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) != 1 {
		t.Fatalf("result has %d parts, want 1", len(result.Content))
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("result is %T, want text", result.Content[0])
	}
	return text.Text
}

func TestTextResultCutsLongText(t *testing.T) {
	if got := resultText(t, textResult("short")); got != "short" {
		t.Errorf("short text came back as %q", got)
	}
	long := strings.Repeat("é", maxResult+7)
	got := resultText(t, textResult(long))
	if !strings.HasPrefix(got, strings.Repeat("é", maxResult)) || !strings.HasSuffix(got, "\n[cut: 7 more characters]") {
		t.Errorf("long text was not cut at %d characters: ends %q", maxResult, got[len(got)-40:])
	}
}

func TestLocalOnly(t *testing.T) {
	handler := localOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, c := range []struct {
		host, origin string
		want         int
	}{
		{"127.0.0.1:7331", "", http.StatusNoContent},
		{"localhost:7331", "", http.StatusNoContent},
		{"[::1]:7331", "", http.StatusNoContent},
		{"127.0.0.1:7331", "http://127.0.0.1:3080", http.StatusNoContent},
		{"127.0.0.1:7331", "http://localhost:3080", http.StatusNoContent},
		{"127.0.0.1:7331", "https://evil.example", http.StatusForbidden},
		{"127.0.0.1:7331", "null", http.StatusForbidden},
		{"evil.example", "", http.StatusForbidden}, // DNS rebinding
		{"127.0.0.1.evil.example", "", http.StatusForbidden},
		{"192.168.1.5:7331", "", http.StatusForbidden},
	} {
		r := httptest.NewRequest("POST", "/mcp", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("Host %q, Origin %q: status %d, want %d", c.host, c.origin, w.Code, c.want)
		}
	}
}

// connect gives a client of the panel's MCP server.
func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := newServer().Connect(ctx, serverSide, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func TestToolsHaveFullSchemas(t *testing.T) {
	withSites(t, map[string]string{"gocoder": "https://gocoder.io/app/"})
	list, err := connect(t).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"browser_open": true, "browser_read": true, "browser_eval": true, "list_web_tools": true, "call_web_tool": true}
	for _, tool := range list.Tools {
		if !want[tool.Name] {
			t.Errorf("tool %s was not expected", tool.Name)
		}
		delete(want, tool.Name)
		// LM Studio refuses a tool whose schema has no properties.
		data, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(data, &schema); err != nil || schema.Type != "object" || len(schema.Properties) == 0 || string(schema.Properties) == "null" {
			t.Errorf("tool %s: inputSchema must be an object with properties, got %s", tool.Name, data)
		}
		if tool.Name == "browser_open" && !strings.Contains(tool.Description, "gocoder = https://gocoder.io/app/") {
			t.Errorf("browser_open does not name the user's sites: %q", tool.Description)
		}
	}
	for name := range want {
		t.Errorf("tool %s is missing", name)
	}
}

func TestPrintedURL(t *testing.T) {
	for line, want := range map[string]string{
		"dsh web: http://127.0.0.1:3080/?token=abc_DEF-1\n": "http://127.0.0.1:3080/?token=abc_DEF-1",
		`listening on "https://localhost:8443/x" now`:       "https://localhost:8443/x",
		"Open <http://localhost:3000> in a browser":         "http://localhost:3000",
		"no address here": "",
	} {
		if got := string(printedURL.Find([]byte(line))); got != want {
			t.Errorf("in %q found %q, want %q", line, got, want)
		}
	}
}

func TestWaitPageEscapes(t *testing.T) {
	page := waitPage(`http://x/?a=<script>&b="c"`, "http://127.0.0.1:7331/mcp")
	if strings.Contains(page, "<script>") {
		t.Error("the chat address is not escaped in the page")
	}
	if !strings.Contains(page, "http://127.0.0.1:7331/mcp") {
		t.Error("the page does not show the MCP address")
	}
}

func webpAddress(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/circle.webp")
	if err != nil {
		t.Fatal(err)
	}
	return "data:image/webp;base64," + base64.StdEncoding.EncodeToString(data)
}

func TestWebPToPNG(t *testing.T) {
	body := []byte(`{"messages":[{"content":[{"type":"image_url","image_url":{"url":"` + webpAddress(t) + `"}},{"type":"text","text":"what is this"}]}]}`)
	out := webpToPNG(body)
	var request struct {
		Messages []struct {
			Content []struct {
				Text     string `json:"text"`
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(out, &request); err != nil {
		t.Fatalf("the body is no longer JSON: %v", err)
	}
	address := request.Messages[0].Content[0].ImageURL.URL
	encoded, ok := strings.CutPrefix(address, "data:image/png;base64,")
	if !ok {
		t.Fatalf("the image is not PNG: %.40s", address)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("the PNG does not decode: %v", err)
	}
	if size := img.Bounds().Size(); size.X != 96 || size.Y != 96 {
		t.Errorf("the image is %dx%d, want 96x96", size.X, size.Y)
	}
	if _, _, _, alpha := img.At(0, 0).RGBA(); alpha != 0 {
		t.Errorf("the corner lost its transparency: alpha %d", alpha)
	}
	// The WebP is lossy, so the blue is near full and not full.
	if red, _, blue, alpha := img.At(48, 48).RGBA(); alpha != 0xffff || blue < 0xe000 || red > 0x2000 {
		t.Errorf("the middle is not solid blue: red %#x, blue %#x, alpha %#x", red, blue, alpha)
	}
	if request.Messages[0].Content[1].Text != "what is this" {
		t.Error("the text beside the image changed")
	}
}

func TestWebPToPNGLeavesTheRest(t *testing.T) {
	for _, body := range []string{
		`{"messages":[{"role":"user","content":"hello"}]}`,
		`{"url":"data:image/png;base64,iVBORw0KGgo="}`,
		`{"url":"data:image/jpeg;base64,/9j/4AAQ"}`,
		`{"url":"data:image/webp;base64,bm90IGEgd2VicCBpbWFnZQ=="}`, // not a WebP image
		`{"url":"data:image/webp;base64,"}`,
	} {
		if got := string(webpToPNG([]byte(body))); got != body {
			t.Errorf("changed %s\n     to %s", body, got)
		}
	}
}

func TestModelProxy(t *testing.T) {
	type seen struct {
		method, path, body, length, auth string
	}
	requests := make(chan seen, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- seen{r.Method, r.URL.RequestURI(), string(body), r.Header.Get("Content-Length"), r.Header.Get("Authorization")}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	listener, err := serveModelProxy("127.0.0.1:0", upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	base := "http://" + listener.Addr().String()

	body := `{"image_url":{"url":"` + webpAddress(t) + `"}}`
	request, _ := http.NewRequest("POST", base+"/v1/chat/completions?x=1", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer key")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 || string(answer) != `{"ok":true}` {
		t.Errorf("answer %d %s", response.StatusCode, answer)
	}
	got := <-requests
	if got.method != "POST" || got.path != "/v1/chat/completions?x=1" || got.auth != "Bearer key" {
		t.Errorf("the request went on as %s %s with key %q", got.method, got.path, got.auth)
	}
	if strings.Contains(got.body, "image/webp") || !strings.Contains(got.body, "data:image/png;base64,") {
		t.Errorf("the image went on unconverted: %.80s", got.body)
	}
	if got.length != "" && got.length != itoa(len(got.body)) {
		t.Errorf("Content-Length %s for a body of %d bytes", got.length, len(got.body))
	}

	response, err = http.Get(base + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if got := <-requests; got.method != "GET" || got.path != "/v1/models" {
		t.Errorf("GET went on as %s %s", got.method, got.path)
	}

	request, _ = http.NewRequest("GET", base+"/v1/models", nil)
	request.Header.Set("Origin", "https://evil.example")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("a web page's request got status %d, want 403", response.StatusCode)
	}
}

func itoa(n int) string { data, _ := json.Marshal(n); return string(data) }
