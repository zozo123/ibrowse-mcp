// ibrowse-mcp is an attach-only Model Context Protocol server. It connects
// to a Chromium-based browser running with --remote-debugging-port and
// exposes a tight, token-aware tool surface plus a JSONL session timeline.
package main

import (
	"fmt"
	"os"

	"github.com/mark3labs/mcp-go/server"
	imcp "github.com/zozo123/ibrowse-mcp/internal/mcp"
)

const (
	name    = "ibrowse-mcp"
	version = "0.1.0"
)

func main() {
	s := server.NewMCPServer(
		name, version,
		server.WithToolCapabilities(true),
		server.WithRecovery(),
	)

	// The Session is created lazily on browser_attach so the server can
	// start before Chrome is reachable.
	imcp.NewServer(s, nil)

	if err := server.ServeStdio(s); err != nil {
		fmt.Fprintf(os.Stderr, "%s: server error: %v\n", name, err)
		os.Exit(1)
	}
}
