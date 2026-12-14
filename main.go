// Command gopanel shows a chat web app beside a browser panel, and lets
// the chat's AI control that panel through an MCP server.
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"html"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed shim.js
var shimJS string

func init() {
	runtime.LockOSThread() // Cocoa needs the main thread
}

func main() {
	chatURL := flag.String("chat", "http://127.0.0.1:3080", "address of the chat web app shown on the left")
	mcpAddr := flag.String("mcp", "127.0.0.1:7331", "address the panel's MCP server listens on")
	home := flag.String("home", "", "address the browser panel opens at start")
	start := flag.String("start", "", "shell command that starts the chat web app; the first http address it prints is shown on the left, in place of -chat")
	dir := flag.String("dir", "", "folder to run the -start command in")
	model := flag.String("model", "", "address of a model server, such as http://127.0.0.1:1234: requests to -model-proxy go on to it, with WebP images made PNG")
	modelProxy := flag.String("model-proxy", "127.0.0.1:7332", "address the model proxy listens on, when -model is given")
	flag.Func("site", "a name for an address the AI can open by name, as name=address (repeatable), such as gocoder=https://gocoder.io/app/", func(value string) error {
		name, address, ok := strings.Cut(value, "=")
		if !ok || name == "" || address == "" {
			return fmt.Errorf("want name=address")
		}
		sites[strings.ToLower(name)] = address
		return nil
	})
	flag.Parse()

	chat, err := url.Parse(*chatURL)
	if err != nil || chat.Host == "" {
		log.Fatalf("-chat: %q is not a web address", *chatURL)
	}
	listener, err := serveMCP(*mcpAddr)
	if err != nil {
		log.Fatalf("MCP server: %v", err)
	}
	mcpURL := fmt.Sprintf("http://%s/mcp", listener.Addr())
	log.Printf("panel MCP server: %s", mcpURL)

	if *model != "" {
		proxy, err := serveModelProxy(*modelProxy, *model)
		if err != nil {
			log.Fatalf("model proxy: %v", err)
		}
		log.Printf("model proxy: http://%s -> %s", proxy.Addr(), *model)
	}

	// The MCP server is up before the chat starts, so the chat finds it.
	if *start != "" {
		if err := startChat(*start, *dir); err != nil {
			log.Fatalf("-start: %v", err)
		}
	} else {
		go func() {
			for {
				conn, err := net.DialTimeout("tcp", chat.Host, time.Second)
				if err == nil {
					conn.Close()
					LoadChat(*chatURL)
					return
				}
				time.Sleep(time.Second)
			}
		}()
	}

	RunApp("GoPanel", shimJS, waitPage(*chatURL, mcpURL), *home)
}

// waitPage is shown on the left until the chat web app answers.
func waitPage(chatURL, mcpURL string) string {
	return fmt.Sprintf(`<!doctype html><meta charset="utf-8">
<body style="font: 15px/1.5 -apple-system, sans-serif; margin: 48px; color: #333">
<h2>Waiting for the chat at %s</h2>
<p>Start your chat web app and it appears here. For DeepSeek Harness:</p>
<pre style="background: #f2f2f2; padding: 12px; border-radius: 6px">examples/dsh-lmstudio/run.sh</pre>
<p>Then add this MCP server in the chat's settings, so that it can use the panel on the right:</p>
<pre style="background: #f2f2f2; padding: 12px; border-radius: 6px">%s</pre>
</body>`, html.EscapeString(chatURL), html.EscapeString(mcpURL))
}

var (
	chatProcess *exec.Cmd
	stopOnce    sync.Once
	printedURL  = regexp.MustCompile(`https?://[^\s"'<>]+`)
)

// startChat runs command, and shows the first web address it prints.
func startChat(command, dir string) error {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // so that its children stop with it
	read, write, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = write, write
	if err := cmd.Start(); err != nil {
		return err
	}
	write.Close()
	chatProcess = cmd

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-signals
		stopChat()
		os.Exit(0)
	}()

	go func() {
		found := false
		buf := make([]byte, 4096)
		for {
			n, err := read.Read(buf)
			if n > 0 {
				os.Stderr.Write(buf[:n])
				if address := printedURL.Find(buf[:n]); !found && address != nil {
					found = true
					LoadChat(string(address))
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return nil
}

// stopChat stops what -start started.
func stopChat() {
	stopOnce.Do(func() {
		if chatProcess != nil && chatProcess.Process != nil {
			syscall.Kill(-chatProcess.Process.Pid, syscall.SIGTERM)
		}
	})
}
