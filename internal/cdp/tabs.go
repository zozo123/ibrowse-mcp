package cdp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// VersionInfo is the subset of /json/version we use.
type VersionInfo struct {
	Browser              string `json:"Browser"`
	ProtocolVersion      string `json:"Protocol-Version"`
	UserAgent            string `json:"User-Agent"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// TargetInfo is the subset of /json (per-target) we use.
type TargetInfo struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// FetchVersion queries http://host:port/json/version. Used at attach time to
// learn the browser's WS endpoint and surface a friendly version string.
func FetchVersion(ctx context.Context, host string, port int) (VersionInfo, error) {
	var v VersionInfo
	url := fmt.Sprintf("http://%s:%d/json/version", host, port)
	if err := getJSON(ctx, url, &v); err != nil {
		return v, fmt.Errorf("fetch /json/version: %w", err)
	}
	return v, nil
}

// FetchTargets queries http://host:port/json and returns all open targets.
// Filter to type=="page" at the call site if you only want tabs.
func FetchTargets(ctx context.Context, host string, port int) ([]TargetInfo, error) {
	url := fmt.Sprintf("http://%s:%d/json", host, port)
	var ts []TargetInfo
	if err := getJSON(ctx, url, &ts); err != nil {
		return nil, fmt.Errorf("fetch /json: %w", err)
	}
	return ts, nil
}

func getJSON(ctx context.Context, url string, out any) error {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
