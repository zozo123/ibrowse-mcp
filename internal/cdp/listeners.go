package cdp

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// ConsoleLevel is the dedicated string-typed enum for filtering console_tail.
type ConsoleLevel string

const (
	LevelAll       ConsoleLevel = "all"
	LevelWarn      ConsoleLevel = "warn"
	LevelError     ConsoleLevel = "error"
	LevelException ConsoleLevel = "exception"
)

func targetIDOrEmpty(s string) target.ID { return target.ID(s) }

func (s *Session) installListeners(tabCtx context.Context) {
	go func() {
		if err := chromedp.Run(tabCtx, network.Enable()); err != nil {
			log.Printf("ibrowse-mcp: Network.enable failed: %v", err)
		}
	}()

	chromedp.ListenTarget(tabCtx, func(ev any) {
		switch e := ev.(type) {
		case *runtime.EventConsoleAPICalled:
			s.recordConsole(ConsoleEvent{
				TS:    time.Now(),
				Level: string(e.Type),
				Text:  joinConsoleArgs(e.Args),
			})
			s.forward("runtime.consoleAPICalled", e)
		case *runtime.EventExceptionThrown:
			text := ""
			if d := e.ExceptionDetails; d != nil {
				text = d.Text
				if d.Exception != nil && d.Exception.Description != "" {
					text = d.Exception.Description
				}
			}
			s.recordConsole(ConsoleEvent{
				TS:    time.Now(),
				Level: string(LevelException),
				Text:  text,
			})
			s.forward("runtime.exceptionThrown", e)
		case *network.EventRequestWillBeSent:
			s.recordRequest(e)
			s.forward("network.requestWillBeSent", e)
		case *network.EventResponseReceived:
			s.recordResponse(e)
			s.forward("network.responseReceived", e)
		case *network.EventLoadingFailed:
			s.recordLoadingFailed(e)
			s.forward("network.loadingFailed", e)
		case *network.EventLoadingFinished:
			s.recordLoadingFinished(e)
			s.forward("network.loadingFinished", e)
		}
	})
}

func joinConsoleArgs(args []*runtime.RemoteObject) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		if a == nil {
			continue
		}
		switch {
		case len(a.Value) > 0:
			parts = append(parts, strings.Trim(strings.TrimSpace(string(a.Value)), `"`))
		case a.Description != "":
			parts = append(parts, a.Description)
		default:
			parts = append(parts, fmt.Sprintf("<%s>", a.Type))
		}
	}
	return strings.Join(parts, " ")
}

func (s *Session) recordConsole(c ConsoleEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.console); n > 0 {
		last := &s.console[n-1]
		if last.Level == c.Level && last.Text == c.Text {
			last.TS = c.TS
			return
		}
	}
	s.console = append(s.console, c)
	if len(s.console) > MaxConsoleBuffer {
		s.console = s.console[len(s.console)-MaxConsoleBuffer:]
	}
}

// getOrCreateLocked returns the NetworkEvent for id, creating an empty one if
// missing. Caller must hold s.mu.
func (s *Session) getOrCreateLocked(id string) *NetworkEvent {
	ne, ok := s.network[id]
	if !ok {
		ne = &NetworkEvent{RequestID: id, StartedAt: time.Now()}
		s.network[id] = ne
	}
	return ne
}

func (s *Session) recordRequest(e *network.EventRequestWillBeSent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ne := s.getOrCreateLocked(string(e.RequestID))
	if e.Request != nil {
		ne.Method = e.Request.Method
		ne.URL = e.Request.URL
	}
	ne.TS = time.Now()
	s.evictNetworkLocked()
}

func (s *Session) recordResponse(e *network.EventResponseReceived) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ne := s.getOrCreateLocked(string(e.RequestID))
	if e.Response != nil {
		ne.Status = int(e.Response.Status)
		ne.URL = e.Response.URL
	}
	if ne.Status >= 400 {
		ne.Failed = true
	}
	ne.TS = time.Now()
}

func (s *Session) recordLoadingFailed(e *network.EventLoadingFailed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ne := s.getOrCreateLocked(string(e.RequestID))
	ne.ErrorText = e.ErrorText
	ne.Failed = true
	ne.TS = time.Now()
	if !ne.StartedAt.IsZero() {
		ne.DurationM = time.Since(ne.StartedAt).Milliseconds()
	}
}

func (s *Session) recordLoadingFinished(e *network.EventLoadingFinished) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ne, ok := s.network[string(e.RequestID)]
	if !ok {
		return
	}
	if !ne.StartedAt.IsZero() {
		ne.DurationM = time.Since(ne.StartedAt).Milliseconds()
	}
}

// evictNetworkLocked drops the oldest entries when over MaxNetworkBuffer.
// Caller must hold s.mu.
func (s *Session) evictNetworkLocked() {
	overflow := len(s.network) - MaxNetworkBuffer
	if overflow <= 0 {
		return
	}
	type kv struct {
		id string
		ts time.Time
	}
	all := make([]kv, 0, len(s.network))
	for id, ne := range s.network {
		all = append(all, kv{id, ne.StartedAt})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ts.Before(all[j].ts) })
	for _, k := range all[:overflow] {
		delete(s.network, k.id)
	}
}

// forward fires the recorder callback if installed. Runs on the chromedp
// listener goroutine — the callback is contractually non-blocking.
func (s *Session) forward(kind string, payload any) {
	s.mu.Lock()
	rec := s.record
	target := s.targetID
	s.mu.Unlock()
	if rec == nil {
		return
	}
	rec(kind, target, payload)
}

// SnapshotConsole returns a copy of the console buffer, optionally filtered.
// "all" or "" returns everything; "warn" returns warnings only; "error"
// returns error and exception entries.
func (s *Session) SnapshotConsole(level string, n int) []ConsoleEvent {
	s.mu.Lock()
	src := make([]ConsoleEvent, len(s.console))
	copy(src, s.console)
	s.mu.Unlock()

	keep := func(c ConsoleEvent) bool {
		switch ConsoleLevel(level) {
		case "", LevelAll:
			return true
		case LevelWarn:
			return c.Level == string(LevelWarn)
		case LevelError:
			return c.Level == string(LevelError) || c.Level == string(LevelException)
		}
		return true
	}

	out := make([]ConsoleEvent, 0, len(src))
	for _, c := range src {
		if keep(c) {
			out = append(out, c)
		}
	}
	if n > 0 && len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

// SnapshotNetworkFailures returns failed/4xx/5xx requests, newest first,
// capped at n.
func (s *Session) SnapshotNetworkFailures(n int) []NetworkEvent {
	s.mu.Lock()
	out := make([]NetworkEvent, 0, len(s.network))
	for _, ne := range s.network {
		if ne.Failed {
			out = append(out, *ne)
		}
	}
	s.mu.Unlock()

	sort.Slice(out, func(i, j int) bool { return out[i].TS.After(out[j].TS) })
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}
