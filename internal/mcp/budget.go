// Package mcp wires CDP-backed handlers to the mark3labs/mcp-go server and
// enforces the response budget that keeps tool outputs from blowing the
// agent's context window.
package mcp

import (
	"encoding/json"
	"fmt"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// MaxResponseBytes is the hard cap on a single tool's serialized JSON output.
// Anything larger is replaced with a stub pointing the agent at the saved
// session directory.
const MaxResponseBytes = 8 * 1024

// JSONResult marshals v to indented JSON, applies the response budget, and
// wraps it in an mcp text result. If marshaling fails the error is surfaced
// as a tool-result error (handlers return nil for the Go error in that case).
func JSONResult(v any) *mcpgo.CallToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpgo.NewToolResultError(fmt.Sprintf("internal: marshal: %v", err))
	}
	if len(b) > MaxResponseBytes {
		stub := map[string]any{
			"warning":            "response truncated by ibrowse-mcp budget",
			"original_bytes":     len(b),
			"budget_bytes":       MaxResponseBytes,
			"hint":               "narrow the selector or call timeline_export and grep the JSONL on disk",
			"truncated_preview":  string(b[:MaxResponseBytes-512]) + "…",
		}
		sb, _ := json.MarshalIndent(stub, "", "  ")
		return mcpgo.NewToolResultText(string(sb))
	}
	return mcpgo.NewToolResultText(string(b))
}

// ErrorResult returns an mcp error result with a formatted message.
func ErrorResult(format string, args ...any) *mcpgo.CallToolResult {
	return mcpgo.NewToolResultError(fmt.Sprintf(format, args...))
}
