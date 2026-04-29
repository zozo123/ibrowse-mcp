// Package events defines the on-disk JSONL event shape produced by the timeline
// recorder. Downstream tooling (jq filters, ad-hoc Go programs) can import this
// to parse session files.
package events

import "encoding/json"

// Event is one line of a recorded session timeline. The shape mirrors
// ibguard's process timeline so jq filters transfer.
type Event struct {
	TS     string          `json:"ts"`             // RFC3339Nano
	Kind   string          `json:"kind"`           // dotted, e.g. "network.responseReceived"
	Target string          `json:"target,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"` // CDP payload, kept opaque
}
