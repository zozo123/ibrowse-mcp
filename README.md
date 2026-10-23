# ibrowse-mcp

Attach-only browser MCP server for Codex CLI, Claude Code, and any other MCP-aware agent.

> Status: early release v0.0.1 (April 2026); read-only browser tools only.

`ibrowse-mcp` connects to an **already-running Chrome / Chromium** via the Chrome DevTools Protocol on `--remote-debugging-port`. It never spawns its own browser. The agent inherits your real session — cookies, login, extensions, the page you're staring at right now — and the tools are designed to keep results small enough to stay inside the agent's context window.

It also records sessions as a portable JSONL timeline so you can save, grep, and replay debugging sessions with the same `jq` muscle you use for process traces.

## Why attach-only

The two leading browser MCPs ([Microsoft Playwright MCP](https://github.com/microsoft/playwright-mcp), [Chrome DevTools MCP](https://github.com/ChromeDevTools/chrome-devtools-mcp)) prefer to spawn their own browser. That's right for clean automation but wrong for "I just hit this bug, help me fix it." `ibrowse-mcp` solves the second case: bring the agent into the page you've already debugged into.

## Install

```sh
go install github.com/zozo123/ibrowse-mcp/cmd/ibrowse-mcp@latest
```

Or download a prebuilt binary from [Releases](https://github.com/zozo123/ibrowse-mcp/releases) and place it on your `PATH`.

## Launch Chrome with a debug port

Use a **dedicated, non-sensitive profile** for debugging. Anything talking to `:9222` can read your cookies and run JS in the page.

**macOS:**
```sh
/Applications/Google\ Chrome.app/Contents/MacOS/Google\ Chrome \
  --remote-debugging-port=9222 \
  --user-data-dir="$HOME/.chrome-debug"
```

**Linux:**
```sh
google-chrome \
  --remote-debugging-port=9222 \
  --user-data-dir="$HOME/.chrome-debug"
```

**Windows (PowerShell):**
```powershell
& "C:\Program Files\Google\Chrome\Application\chrome.exe" `
  --remote-debugging-port=9222 `
  --user-data-dir="$env:USERPROFILE\.chrome-debug"
```

## Wire it up

**Codex CLI** — add to `~/.codex/config.toml`:

```toml
[mcp_servers.ibrowse]
command = "ibrowse-mcp"
```

**Claude Code** — add to `~/.claude.json` (or run `claude mcp add`):

```json
{
  "mcpServers": {
    "ibrowse": { "command": "ibrowse-mcp" }
  }
}
```

## Tools

| Tool | What it does |
|---|---|
| `browser_attach` | Connect to `host:port` (default `127.0.0.1:9222`). Returns browser version + target count. |
| `tabs_list` | List open targets (id, type, title, url). URLs are truncated to 120 chars. |
| `tab_select` | Pick the active tab. Subsequent tools operate on it. Resets per-tab buffers. |
| `console_tail` | Recent console events, deduped (consecutive identical lines collapse). Filter by `all`/`warn`/`error`. |
| `network_failures` | Recent loadingFailed / 4xx / 5xx requests, one compact line each. No bodies. |
| `dom_query` | `document.querySelectorAll(selector)` with `mode = text \| outer_html \| attrs`, capped by `max_chars`. |
| `screenshot` | PNG of the active tab (or matched element). Saved to disk; tool returns the path. |
| `timeline_start` / `timeline_stop` / `timeline_export` | Record CDP events to JSONL under `~/.ibrowse-mcp/sessions/<name>/timeline.jsonl`. |

A typical run from the agent:

```
browser_attach -> tabs_list -> tab_select(id=…)
timeline_start(session="login-bug")
# trigger the bug in the browser
console_tail(level="error")
network_failures(n=20)
timeline_stop
# Later: jq 'select(.kind=="network.loadingFailed")' ~/.ibrowse-mcp/sessions/login-bug/timeline.jsonl
```

## JSONL timeline shape

Each line is one CDP event with `ts`, `kind`, `target` and `data` fields, so `jq` filters stay simple:

```json
{"ts":"2026-04-29T10:31:22.518Z","kind":"network.responseReceived","target":"<id>","data":{ … raw CDP payload … }}
```

## Token discipline

Every tool result is run through an 8 KiB response budget. Large outputs are replaced with a stub that points the agent at the JSONL on disk. Specifically:

- `dom_query` is selector-scoped and per-element capped (default 4 KB, configurable).
- `console_tail` dedupes consecutive identical messages.
- `network_failures` returns one summary line per request — bodies only land in the timeline JSONL.
- `screenshot` always saves to disk and returns just `{path, bytes}`.

## Threat model

- `ibrowse-mcp` can read everything visible to the page you attach to (DOM, network, cookies via API endpoints, etc).
- v0.0.x ships **no state-mutating tools**. `js_evaluate`, `tab_navigate`, `click`, `type` are explicitly out of scope. If they land in a later release, they will require an explicit `approve: true` argument and every invocation will be logged to the active timeline.
- Use a dedicated profile (`--user-data-dir=$HOME/.chrome-debug`). Don't attach to a Chrome that holds banking sessions or production credentials.
- The CDP port is unauthenticated. Bind to `127.0.0.1` (the default); never expose it to a network.

## Out of scope for v0.0.x

- `js_evaluate`, `tab_navigate`, `click`, `type` — all gated when added.
- DOM mutation observer in the timeline.
- `Coverage` / `Performance` CDP domains.
- HTTP/SSE transport (stdio only).
- Auto-discovery / auto-launch of Chrome.

## License

MIT
