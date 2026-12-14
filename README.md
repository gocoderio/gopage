# GoPage

Chat with any model, beside a browser it can control.

GoPage is a Mac desktop window with a chat on the left and a browser panel on
the right, where the chat's AI can open pages and work in them.

For now GoPage does not have a chat of its own: it shows a chat web app that
you run, and gives that app's AI the tools for the browser panel. Any chat web
app that can use MCP tools will do, with any model it can reach, such as one on
your own computer.

It works with any web page. One use is [GoCoder](https://gocoder.io) with a
model on your own computer: say "open gocoder and run a Go program that prints
hello", and the AI opens GoCoder in the panel and runs the program there.

## What it does

- Shows a chat web app and a browser panel side by side in one window.
- Serves the panel's tools over MCP, so the chat's AI can use the panel:

  | Tool | What it does |
  |---|---|
  | `browser_open` | Opens an address in the panel and waits for the page to load |
  | `browser_read` | Returns the address, title and visible text of the page |
  | `browser_eval` | Runs JavaScript in the page and returns its value; promises are awaited |
  | `list_web_tools` | Lists the WebMCP tools that the page offers |
  | `call_web_tool` | Calls one of them |

- Makes WebMCP work in the system web view, which has no `modelContext` of its
  own: a small script records the tools a page registers.
- Optionally passes model requests on to your model server and makes WebP
  images PNG on the way, for servers that refuse WebP.

## What you need

- macOS, on Apple silicon or Intel. There is no Windows or Linux version.
- Go 1.26 or newer, to build it. No C compiler is needed.
- A chat web app that can use MCP tools over Streamable HTTP, and a model.

## Build

    go build

The window is made with Apple's frameworks, called from Go through
[purego](https://github.com/ebitengine/purego), so cgo is not used.

## Run

    ./gopage -chat http://127.0.0.1:3080 -home https://gocoder.io/app/

Then add GoPage's MCP server, `http://127.0.0.1:7331/mcp`, in your chat app's
settings.

| Flag | What it sets |
|---|---|
| `-chat` | Address of the chat web app shown on the left |
| `-start` | A shell command that starts the chat web app. The first http address it prints is shown on the left, in place of `-chat`, and the command is stopped when GoPage quits |
| `-dir` | Folder to run the `-start` command in |
| `-home` | Address the panel opens at start |
| `-site` | A name for an address, as `name=address`, that the AI can open by name. Repeatable |
| `-mcp` | Address the MCP server listens on. `127.0.0.1:7331` when not given |
| `-model` | Address of a model server. Requests to `-model-proxy` go on to it, with WebP images made PNG |
| `-model-proxy` | Address the model proxy listens on. `127.0.0.1:7332` when not given |

## Test

    go test

This opens the window for about a second: some of the tests load pages from a
server in the test and use the panel through the MCP tools, as a chat's AI
does. They need a Mac with a screen session, and no network. To leave those
out:

    go test -short

## Example: DeepSeek Harness and LM Studio

[examples/dsh-lmstudio](examples/dsh-lmstudio) runs GoPage with
[DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness) as the chat
and a model in [LM Studio](https://lmstudio.ai) on port 1234:

    examples/dsh-lmstudio/run.sh

Before the first run, change the model id in `panel.cordis.yml` to one that
your LM Studio serves. DeepSeek Harness needs Node, and is a developer preview
that can run commands on your computer: read its safety notice first.

That file also sets three things that a local model needed here: thinking off
unless you pick a level, at most 4096 tokens for one reply, and image input.

## Security

- The MCP server and the model proxy listen on this computer only, and refuse
  requests that come from web pages.
- Any program on this computer can call the MCP server, and so can run
  JavaScript in the panel, also in sites where you are signed in there. Do not
  sign in to sites in the panel that you would not let those programs use.
- The AI runs the JavaScript that it writes in the pages it opens. What your
  chat app asks you to approve is up to that app.

## Not done yet

- The tests do not cover the menus, the address field, or a chat app and a
  model working with the panel from end to end.
- The window has no back and forward buttons, downloads or tabs.
- A page's request to open a new window opens in the panel instead.

## License

[Apache 2.0](LICENSE)
