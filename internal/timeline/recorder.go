// Package timeline implements the JSONL session recorder. The shape of each
// line mirrors pkg/events.Event so users can reuse jq filters from their
// other process-trace tools.
package timeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zozo123/ibrowse-mcp/internal/cdp"
	"github.com/zozo123/ibrowse-mcp/pkg/events"
)

// envelope is the in-flight tuple between the listener callback and the
// writer goroutine. Marshaling happens in the writer, never on the listener
// hot path.
type envelope struct {
	ts      time.Time
	kind    string
	target  string
	payload any
}

// Recorder writes events to a JSONL file. Construct via Start.
type Recorder struct {
	path    string
	file    *os.File
	enc     *json.Encoder
	in      chan envelope
	done    chan struct{}
	started time.Time

	count   atomic.Int64
	dropped atomic.Int64

	closeOnce sync.Once
}

func (r *Recorder) Path() string       { return r.path }
func (r *Recorder) Started() time.Time { return r.started }

func (r *Recorder) Counts() (int64, int64) {
	return r.count.Load(), r.dropped.Load()
}

// Start opens ~/.ibrowse-mcp/sessions/<name>/timeline.jsonl and returns a
// Recorder. Listeners forward events via Recorder.Record (a cdp.RecordFunc).
func Start(name string) (*Recorder, error) {
	if name == "" {
		name = fmt.Sprintf("rec-%d", time.Now().Unix())
	}
	dir, err := cdp.SessionDir(name)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "timeline.jsonl")
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	r := &Recorder{
		path:    path,
		file:    f,
		enc:     json.NewEncoder(f),
		in:      make(chan envelope, 4096),
		done:    make(chan struct{}),
		started: time.Now(),
	}
	go r.loop()
	return r, nil
}

// Record is a cdp.RecordFunc — non-blocking; drops on overflow.
func (r *Recorder) Record(kind, target string, payload any) {
	env := envelope{ts: time.Now(), kind: kind, target: target, payload: payload}
	select {
	case r.in <- env:
	default:
		r.dropped.Add(1)
	}
}

func (r *Recorder) loop() {
	defer close(r.done)
	for env := range r.in {
		data, err := json.Marshal(env.payload)
		if err != nil {
			r.dropped.Add(1)
			continue
		}
		line := events.Event{
			TS:     env.ts.UTC().Format(time.RFC3339Nano),
			Kind:   env.kind,
			Target: env.target,
			Data:   data,
		}
		if err := r.enc.Encode(&line); err != nil {
			r.dropped.Add(1)
			continue
		}
		r.count.Add(1)
	}
	_ = r.file.Sync()
	_ = r.file.Close()
}

// Stop closes the input channel and waits for the writer to flush.
func (r *Recorder) Stop() {
	r.closeOnce.Do(func() { close(r.in) })
	<-r.done
}
