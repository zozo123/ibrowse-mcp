// Package events defines the on-disk JSONL event shape produced by the timeline
// recorder. Downstream tooling (jq filters, ad-hoc Go programs) can import this
// to parse session files.
package events

import "encoding/json"

// Event is one line of a recorded session timeline: one CDP event with ts,
// kind, target and data fields, so jq filters stay simple.
type Event struct {
	TS     string          `json:"ts"`             // RFC3339Nano
	Kind   string          `json:"kind"`           // dotted, e.g. "network.responseReceived"
	Target string          `json:"target,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"` // CDP payload, kept opaque
}
