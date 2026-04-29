package cdp

import (
	"context"
	"errors"
	"fmt"

	"github.com/chromedp/chromedp"
)

var (
	errNoTabSelected = errors.New("no tab selected; call tab_select first")
)

// ErrNoTabSelected is exported for tool handlers that want to render a friendly
// message.
var ErrNoTabSelected = errNoTabSelected

// Attach connects to a Chromium running with --remote-debugging-port. It
// fetches /json/version, opens a chromedp remote allocator on the browser's
// WebSocket endpoint, and stores the connection on the session. Tab selection
// is left to SelectTab.
func (s *Session) Attach(ctx context.Context) error {
	s.mu.Lock()
	if s.allocCtx != nil {
		s.mu.Unlock()
		return errors.New("already attached")
	}
	s.mu.Unlock()

	v, err := FetchVersion(ctx, s.host, s.port)
	if err != nil {
		return fmt.Errorf("attach: %w", err)
	}
	if v.WebSocketDebuggerURL == "" {
		return errors.New("attach: /json/version missing webSocketDebuggerUrl")
	}

	allocCtx, allocCancel := chromedp.NewRemoteAllocator(
		context.Background(), v.WebSocketDebuggerURL,
	)

	s.mu.Lock()
	s.Version = v
	s.allocCtx = allocCtx
	s.allocCancel = allocCancel
	s.mu.Unlock()
	return nil
}

// SelectTab switches the session's active tab. It tears down the previous
// tab context, opens a fresh chromedp context bound to targetID, attaches
// listeners, and resets the per-tab event buffers.
func (s *Session) SelectTab(parent context.Context, targetID string) error {
	s.mu.Lock()
	if s.allocCtx == nil {
		s.mu.Unlock()
		return errors.New("not attached; call browser_attach first")
	}
	if s.tabCancel != nil {
		s.tabCancel()
	}
	tabCtx, tabCancel := chromedp.NewContext(s.allocCtx,
		chromedp.WithTargetID(targetIDOrEmpty(targetID)),
	)
	s.tabCtx = tabCtx
	s.tabCancel = tabCancel
	s.targetID = targetID
	s.console = s.console[:0]
	s.network = make(map[string]*NetworkEvent)
	s.mu.Unlock()

	// Bring the target up (no-op for an existing page) and attach listeners.
	if err := chromedp.Run(tabCtx); err != nil {
		return fmt.Errorf("activate tab %s: %w", targetID, err)
	}
	s.installListeners(tabCtx)
	return nil
}
