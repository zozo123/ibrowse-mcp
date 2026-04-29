package cdp

import (
	"context"
	"sync"
	"time"
)

// MaxConsoleBuffer is the per-tab cap on retained console events.
const MaxConsoleBuffer = 500

// MaxNetworkBuffer is the per-tab cap on retained network events.
const MaxNetworkBuffer = 1000

// ConsoleEvent is one row of console_tail output.
type ConsoleEvent struct {
	TS     time.Time
	Level  string
	Text   string
	Source string
}

// NetworkEvent is one row of network_failures output.
type NetworkEvent struct {
	TS        time.Time
	RequestID string
	Method    string
	URL       string
	Status    int
	ErrorText string
	StartedAt time.Time
	DurationM int64
	Failed    bool
}

// RecordFunc receives raw CDP events for forwarding to a recorder. The
// callback runs on the chromedp listener goroutine so implementations MUST
// NOT block. JSON marshaling, file I/O, etc. belong on the recorder side.
type RecordFunc func(kind, target string, payload any)

// Session holds the live CDP connection and per-target state.
type Session struct {
	mu sync.Mutex

	host string
	port int

	Version VersionInfo

	allocCtx    context.Context
	allocCancel context.CancelFunc

	tabCtx    context.Context
	tabCancel context.CancelFunc
	targetID  string

	console []ConsoleEvent
	network map[string]*NetworkEvent

	record RecordFunc
}

// NewSession constructs an empty session bound to host:port. Call Attach to
// connect.
func NewSession(host string, port int) *Session {
	return &Session{
		host:    host,
		port:    port,
		network: make(map[string]*NetworkEvent),
	}
}

func (s *Session) Host() string { return s.host }
func (s *Session) Port() int    { return s.port }

// CurrentTarget returns the currently selected target ID, or "" if none.
func (s *Session) CurrentTarget() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.targetID
}

// AllocCtx returns the allocator context (browser-level).
func (s *Session) AllocCtx() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allocCtx
}

// TabCtx returns the active tab's chromedp context, or nil if no tab selected.
func (s *Session) TabCtx() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tabCtx
}

// SetRecorder installs a forwarding callback; pass nil to disable.
func (s *Session) SetRecorder(rec RecordFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.record = rec
}

// Close tears down the allocator and any tab context.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tabCancel != nil {
		s.tabCancel()
		s.tabCancel = nil
		s.tabCtx = nil
		s.targetID = ""
	}
	if s.allocCancel != nil {
		s.allocCancel()
		s.allocCancel = nil
		s.allocCtx = nil
	}
}
