package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const instructions = `These tools control the browser panel that the user sees beside this chat.
When the user asks to open or go to a site, call browser_open: the page loads in that panel, not in another browser.
To work with the page, call browser_eval, which runs JavaScript in it, or list_web_tools and call_web_tool when the page offers WebMCP tools.
browser_read returns the text of the page.`

const (
	navigateTimeout = 45 * time.Second
	evalTimeout     = 120 * time.Second
	maxResult       = 100_000 // characters of one tool result
)

type openInput struct {
	URL string `json:"url" jsonschema:"The address to open, such as https://gocoder.io/app/. https:// is added when there is no scheme."`
}

type readInput struct {
	MaxChars int `json:"max_chars,omitempty" jsonschema:"Most characters of text to return. 20000 when not given."`
}

type evalInput struct {
	Script string `json:"script" jsonschema:"JavaScript to run in the page. Either one expression, whose value is the result (await is allowed, such as: await gocoder.run(source)), or statements that end with return. Objects come back as JSON."`
}

type listInput struct {
	Name string `json:"name,omitempty" jsonschema:"Name of one tool, to get its full description and inputSchema. Leave out to list all tools briefly."`
}

type callInput struct {
	Name      string         `json:"name" jsonschema:"Name of the tool, as list_web_tools gives it."`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"The tool's input, an object that follows its inputSchema."`
}

func textResult(text string) *mcp.CallToolResult {
	if runes := []rune(text); len(runes) > maxResult {
		text = string(runes[:maxResult]) + fmt.Sprintf("\n[cut: %d more characters]", len(runes)-maxResult)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func evalTool(ctx context.Context, script string) (*mcp.CallToolResult, any, error) {
	ctx, cancel := context.WithTimeout(ctx, evalTimeout)
	defer cancel()
	text, err := Eval(ctx, script)
	if err != nil {
		return nil, nil, err
	}
	return textResult(text), nil, nil
}

// sites are names the user gave to addresses, such as gocoder for
// https://gocoder.io/app/, so that a model does not have to guess or spell them.
var sites = map[string]string{}

// siteAddress gives the address for a name in sites, or text as it is.
func siteAddress(text string) string {
	name := strings.ToLower(strings.TrimSpace(text))
	name = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(name, "https://"), "http://"), "/")
	if address, ok := sites[name]; ok {
		return address
	}
	return text
}

func siteList() string {
	if len(sites) == 0 {
		return ""
	}
	names := make([]string, 0, len(sites))
	for name := range sites {
		names = append(names, name)
	}
	sort.Strings(names)
	list := " The user's sites, which can be opened by name:"
	for _, name := range names {
		list += " " + name + " = " + sites[name] + ";"
	}
	return strings.TrimSuffix(list, ";") + "."
}

func newServer() *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "gopanel", Version: "0.1.0"},
		&mcp.ServerOptions{Instructions: instructions},
	)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "browser_open",
		Description: "Open a web address in the browser panel beside the chat, and wait for the page to load. Returns the address and title of the page." + siteList(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in openInput) (*mcp.CallToolResult, any, error) {
		ctx, cancel := context.WithTimeout(ctx, navigateTimeout)
		defer cancel()
		info, err := Navigate(ctx, siteAddress(in.URL))
		if err != nil {
			return nil, nil, fmt.Errorf("could not open %s: %w", in.URL, err)
		}
		return textResult(fmt.Sprintf("Opened %s\nTitle: %s", info.URL, info.Title)), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "browser_read",
		Description: "Read the page in the browser panel: its address, its title and its visible text.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in readInput) (*mcp.CallToolResult, any, error) {
		limit := in.MaxChars
		if limit <= 0 {
			limit = 20_000
		}
		return evalTool(ctx, fmt.Sprintf(`(() => {
  const text = document.body ? document.body.innerText : "";
  const more = text.length > %[1]d ? "\n[cut: " + (text.length - %[1]d) + " more characters]" : "";
  return "Address: " + location.href + "\nTitle: " + document.title + "\n\n" + text.slice(0, %[1]d) + more;
})()`, limit))
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "browser_eval",
		Description: "Run JavaScript in the page in the browser panel and return its value. Promises are awaited. Use it to call the page's own functions, to read the page or to click and type in it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in evalInput) (*mcp.CallToolResult, any, error) {
		return evalTool(ctx, in.Script)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_web_tools",
		Description: "List the WebMCP tools that the page in the browser panel offers, each with its name, what it does in one sentence, and the names of its inputs. Give name to get one tool's full description and inputSchema. An empty list means the page offers none.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, any, error) {
		name, _ := json.Marshal(in.Name)
		// The full list of a page can be 20,000 characters, which a small model loses its way in.
		return evalTool(ctx, fmt.Sprintf(`(() => {
  const tools = window.__bpWebMCP ? window.__bpWebMCP.list() : [];
  const name = %s;
  if (name) {
    const tool = tools.find((t) => t.name === name);
    if (!tool) throw new Error("No WebMCP tool named " + name + ". This page has: " + (tools.map((t) => t.name).join(", ") || "none"));
    return tool;
  }
  return tools.map((t) => ({
    name: t.name,
    does: (t.description.match(/^.*?[.!?](\s|$)/) || [t.description])[0].trim().slice(0, 200),
    inputs: Object.keys((t.inputSchema && t.inputSchema.properties) || {}),
  }));
})()`, name))
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "call_web_tool",
		Description: "Call one of the page's WebMCP tools, from list_web_tools, and return its result.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in callInput) (*mcp.CallToolResult, any, error) {
		name, _ := json.Marshal(in.Name)
		args, err := json.Marshal(in.Arguments)
		if err != nil {
			return nil, nil, err
		}
		if in.Arguments == nil {
			args = []byte("{}")
		}
		return evalTool(ctx, fmt.Sprintf(`(() => {
  if (!window.__bpWebMCP) throw new Error("This page has no WebMCP tools.");
  return window.__bpWebMCP.call(%s, %s);
})()`, name, args))
	})

	return server
}

// localOnly refuses requests that a web page could have sent: the panel can
// run script in signed-in sites, so only programs on this computer may call it.
func localOnly(next http.Handler) http.Handler {
	isLocal := func(host string) bool {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		return host == "localhost" || host == "127.0.0.1" || host == "[::1]" || host == "::1"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r.Host) {
			http.Error(w, "this server answers on localhost only", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if u, err := url.Parse(origin); err != nil || !isLocal(u.Host) {
				http.Error(w, "requests from web pages are refused", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// serveMCP listens on addr and serves the panel's tools at /mcp.
func serveMCP(addr string) (net.Listener, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	server := newServer()
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	go http.Serve(listener, localOnly(mux))
	return listener, nil
}
