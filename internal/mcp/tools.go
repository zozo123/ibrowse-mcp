package mcp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/zozo123/ibrowse-mcp/internal/cdp"
	"github.com/zozo123/ibrowse-mcp/internal/timeline"
)

const shortURLMax = 120

// Server bundles a Session and the active timeline recorder. All tool
// handlers funnel through requireSession or noSession to keep the
// shared boilerplate in one place.
type Server struct {
	mu       sync.Mutex
	sess     *cdp.Session
	recorder *timeline.Recorder
}

func NewServer(s *server.MCPServer, sess *cdp.Session) *Server {
	srv := &Server{sess: sess}
	srv.register(s)
	return srv
}

// handlerFunc is the chromedp-aware handler signature used internally; the
// outer adapter satisfies mark3labs/mcp-go's CallToolRequest contract.
type handlerFunc func(ctx context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult

// requireSession wraps a handler so it returns a friendly error when no
// browser is attached, replacing the per-handler nil-check boilerplate.
func (srv *Server) requireSession(h handlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		sess := srv.session()
		if sess == nil {
			return ErrorResult("not attached; call browser_attach first"), nil
		}
		return h(ctx, req, sess), nil
	}
}

// noSession is the adapter for handlers that don't need a Session
// (browser_attach itself).
func noSession(h func(ctx context.Context, req mcpgo.CallToolRequest) *mcpgo.CallToolResult) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return h(ctx, req), nil
	}
}

func (srv *Server) register(s *server.MCPServer) {
	s.AddTool(mcpgo.NewTool("browser_attach",
		mcpgo.WithDescription("Attach to a running Chromium via the DevTools Protocol. Returns browser version and the count of open targets. Does NOT spawn a browser; the user must launch Chrome with --remote-debugging-port=PORT first."),
		mcpgo.WithString("host", mcpgo.Description("CDP host. Default 127.0.0.1.")),
		mcpgo.WithNumber("port", mcpgo.Description("CDP port. Default 9222.")),
	), noSession(srv.handleAttach))

	s.AddTool(mcpgo.NewTool("tabs_list",
		mcpgo.WithDescription("List open targets (tabs and other frames) on the attached browser. URLs are truncated to 120 chars."),
	), srv.requireSession(srv.handleTabsList))

	s.AddTool(mcpgo.NewTool("tab_select",
		mcpgo.WithDescription("Set the active tab for subsequent tools. Resets the per-tab console and network buffers. Pass the target_id from tabs_list."),
		mcpgo.WithString("target_id", mcpgo.Required(), mcpgo.Description("Target ID from tabs_list.")),
	), srv.requireSession(srv.handleTabSelect))

	s.AddTool(mcpgo.NewTool("console_tail",
		mcpgo.WithDescription("Recent console events on the active tab. Consecutive identical messages are deduped with a count."),
		mcpgo.WithNumber("n", mcpgo.Description("Max events to return. Default 50.")),
		mcpgo.WithString("level", mcpgo.Description("Filter: all | warn | error. Default all."), mcpgo.Enum("all", "warn", "error")),
	), srv.requireSession(srv.handleConsoleTail))

	s.AddTool(mcpgo.NewTool("network_failures",
		mcpgo.WithDescription("Recent failed (loadingFailed or HTTP >=400) requests on the active tab. One compact line per request, no bodies."),
		mcpgo.WithNumber("n", mcpgo.Description("Max requests to return. Default 50.")),
	), srv.requireSession(srv.handleNetworkFailures))

	s.AddTool(mcpgo.NewTool("dom_query",
		mcpgo.WithDescription("Run document.querySelectorAll on the active tab and return up to max_matches elements. Output is selector-scoped and capped per-element by max_chars."),
		mcpgo.WithString("selector", mcpgo.Required(), mcpgo.Description("CSS selector.")),
		mcpgo.WithString("mode", mcpgo.Description("text | outer_html | attrs. Default text."), mcpgo.Enum("text", "outer_html", "attrs")),
		mcpgo.WithNumber("max_matches", mcpgo.Description("Default 10.")),
		mcpgo.WithNumber("max_chars", mcpgo.Description("Default 4000.")),
	), srv.requireSession(srv.handleDOMQuery))

	s.AddTool(mcpgo.NewTool("screenshot",
		mcpgo.WithDescription("Capture a PNG of the active tab's viewport (or a single matched element when selector is provided). Saves to ~/.ibrowse-mcp/sessions/<session>/ and returns the path."),
		mcpgo.WithString("selector", mcpgo.Description("Optional CSS selector to scope the screenshot.")),
		mcpgo.WithString("session", mcpgo.Description("Logical session name (also used by timeline tools). Default 'ad-hoc-<unix>'.")),
	), srv.requireSession(srv.handleScreenshot))

	s.AddTool(mcpgo.NewTool("timeline_start",
		mcpgo.WithDescription("Begin recording CDP events on the active tab to a JSONL file under ~/.ibrowse-mcp/sessions/<session>/timeline.jsonl. Stops any active recording."),
		mcpgo.WithString("session", mcpgo.Description("Session name. Default 'rec-<unix>'.")),
	), srv.requireSession(srv.handleTimelineStart))

	s.AddTool(mcpgo.NewTool("timeline_stop",
		mcpgo.WithDescription("Stop the active timeline recording. Returns the JSONL path and event counts."),
	), srv.requireSession(srv.handleTimelineStop))

	s.AddTool(mcpgo.NewTool("timeline_export",
		mcpgo.WithDescription("Report the path to the active recording's JSONL file. Does not move or copy the file."),
	), srv.requireSession(srv.handleTimelineExport))
}

func (srv *Server) handleAttach(ctx context.Context, req mcpgo.CallToolRequest) *mcpgo.CallToolResult {
	host := req.GetString("host", "127.0.0.1")
	port := int(req.GetFloat("port", 9222))

	srv.mu.Lock()
	if srv.recorder != nil {
		srv.recorder.Stop()
		srv.recorder = nil
	}
	if srv.sess != nil {
		srv.sess.Close()
	}
	sess := cdp.NewSession(host, port)
	srv.sess = sess
	srv.mu.Unlock()

	if err := sess.Attach(ctx); err != nil {
		return ErrorResult("browser_attach: %v", err)
	}
	targets, err := cdp.FetchTargets(ctx, host, port)
	if err != nil {
		return ErrorResult("browser_attach: list targets: %v", err)
	}
	pages := 0
	for _, t := range targets {
		if t.Type == "page" {
			pages++
		}
	}
	return JSONResult(map[string]any{
		"browser":      sess.Version.Browser,
		"protocol":     sess.Version.ProtocolVersion,
		"host":         host,
		"port":         port,
		"target_count": len(targets),
		"page_count":   pages,
		"hint":         "Call tabs_list and tab_select before per-tab tools.",
	})
}

func (srv *Server) handleTabsList(ctx context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	targets, err := cdp.FetchTargets(ctx, sess.Host(), sess.Port())
	if err != nil {
		return ErrorResult("tabs_list: %v", err)
	}
	out := make([]map[string]any, 0, len(targets))
	for _, t := range targets {
		out = append(out, map[string]any{
			"id":    t.ID,
			"type":  t.Type,
			"title": truncate(t.Title, 120),
			"url":   truncate(t.URL, shortURLMax),
		})
	}
	return JSONResult(map[string]any{"targets": out})
}

func (srv *Server) handleTabSelect(ctx context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	id, err := req.RequireString("target_id")
	if err != nil {
		return ErrorResult("tab_select: %v", err)
	}
	if err := sess.SelectTab(ctx, id); err != nil {
		return ErrorResult("tab_select: %v", err)
	}
	return JSONResult(map[string]any{
		"ok":        true,
		"target_id": id,
	})
}

func (srv *Server) handleConsoleTail(_ context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	n := int(req.GetFloat("n", 50))
	level := req.GetString("level", "all")

	events := sess.SnapshotConsole(level, n)
	rows := make([]map[string]any, 0, len(events))
	for _, e := range events {
		rows = append(rows, map[string]any{
			"ts":    e.TS.UTC().Format(time.RFC3339Nano),
			"level": e.Level,
			"text":  e.Text,
		})
	}
	return JSONResult(map[string]any{
		"target_id": sess.CurrentTarget(),
		"count":     len(rows),
		"events":    rows,
	})
}

func (srv *Server) handleNetworkFailures(_ context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	n := int(req.GetFloat("n", 50))
	events := sess.SnapshotNetworkFailures(n)
	rows := make([]map[string]any, 0, len(events))
	for _, e := range events {
		method := defaultStr(e.Method, "REQ")
		url := truncate(e.URL, shortURLMax)
		var summary string
		if e.ErrorText != "" {
			summary = fmt.Sprintf("%s %s -> %s in %dms", method, url, e.ErrorText, e.DurationM)
		} else {
			summary = fmt.Sprintf("%s %s -> %d in %dms", method, url, e.Status, e.DurationM)
		}
		rows = append(rows, map[string]any{
			"ts":      e.TS.UTC().Format(time.RFC3339Nano),
			"summary": summary,
			"status":  e.Status,
			"method":  e.Method,
			"url":     url,
			"err":     e.ErrorText,
			"ms":      e.DurationM,
		})
	}
	return JSONResult(map[string]any{
		"target_id": sess.CurrentTarget(),
		"count":     len(rows),
		"events":    rows,
	})
}

func (srv *Server) handleDOMQuery(ctx context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	selector, err := req.RequireString("selector")
	if err != nil {
		return ErrorResult("dom_query: %v", err)
	}
	mode := cdp.DomMode(req.GetString("mode", string(cdp.DomModeText)))
	switch mode {
	case cdp.DomModeText, cdp.DomModeOuterHTML, cdp.DomModeAttrs:
	default:
		return ErrorResult("dom_query: invalid mode %q", mode)
	}
	opts := cdp.DOMQueryOpts{
		Selector:   selector,
		Mode:       mode,
		MaxMatches: int(req.GetFloat("max_matches", 10)),
		MaxChars:   int(req.GetFloat("max_chars", 4000)),
	}

	results, total, err := sess.QueryDOM(ctx, opts)
	if err != nil {
		if errors.Is(err, cdp.ErrNoTabSelected) {
			return ErrorResult("dom_query: no tab selected; call tab_select first")
		}
		return ErrorResult("dom_query: %v", err)
	}
	return JSONResult(map[string]any{
		"selector":  selector,
		"mode":      string(mode),
		"matched":   len(results),
		"total":     total,
		"target_id": sess.CurrentTarget(),
		"results":   results,
	})
}

func (srv *Server) handleScreenshot(ctx context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	selector := req.GetString("selector", "")
	sessionName := req.GetString("session", "")

	res, err := sess.Screenshot(ctx, sessionName, selector)
	if err != nil {
		if errors.Is(err, cdp.ErrNoTabSelected) {
			return ErrorResult("screenshot: no tab selected; call tab_select first")
		}
		return ErrorResult("screenshot: %v", err)
	}
	return JSONResult(map[string]any{
		"path":  res.Path,
		"bytes": res.Bytes,
	})
}

func (srv *Server) handleTimelineStart(_ context.Context, req mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	if sess.CurrentTarget() == "" {
		return ErrorResult("timeline_start: no tab selected; call tab_select first")
	}
	name := req.GetString("session", "")

	srv.mu.Lock()
	if srv.recorder != nil {
		srv.recorder.Stop()
		sess.SetRecorder(nil)
		srv.recorder = nil
	}
	rec, err := timeline.Start(name)
	if err != nil {
		srv.mu.Unlock()
		return ErrorResult("timeline_start: %v", err)
	}
	srv.recorder = rec
	srv.mu.Unlock()

	sess.SetRecorder(rec.Record)
	return JSONResult(map[string]any{
		"path":       rec.Path(),
		"started_at": rec.Started().UTC().Format(time.RFC3339Nano),
		"hint":       "Trigger the behavior you want recorded, then call timeline_stop.",
	})
}

func (srv *Server) handleTimelineStop(_ context.Context, _ mcpgo.CallToolRequest, sess *cdp.Session) *mcpgo.CallToolResult {
	srv.mu.Lock()
	rec := srv.recorder
	srv.recorder = nil
	srv.mu.Unlock()
	if rec == nil {
		return ErrorResult("timeline_stop: no active recording")
	}
	sess.SetRecorder(nil)
	rec.Stop()
	count, dropped := rec.Counts()
	return JSONResult(map[string]any{
		"path":           rec.Path(),
		"events":         count,
		"dropped_events": dropped,
		"duration_s":     int(time.Since(rec.Started()).Seconds()),
	})
}

func (srv *Server) handleTimelineExport(_ context.Context, _ mcpgo.CallToolRequest, _ *cdp.Session) *mcpgo.CallToolResult {
	srv.mu.Lock()
	rec := srv.recorder
	srv.mu.Unlock()
	if rec == nil {
		return ErrorResult("timeline_export: no active recording; start one with timeline_start, or grep an existing JSONL under ~/.ibrowse-mcp/sessions/")
	}
	count, dropped := rec.Counts()
	return JSONResult(map[string]any{
		"path":           rec.Path(),
		"events":         count,
		"dropped_events": dropped,
		"running":        true,
	})
}

func (srv *Server) session() *cdp.Session {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return srv.sess
}

func truncate(s string, n int) string {
	if n <= 0 || len(s) <= n {
		if n <= 0 {
			return ""
		}
		return s
	}
	return s[:n-1] + "…"
}

func defaultStr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
