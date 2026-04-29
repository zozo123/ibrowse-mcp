package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/chromedp/chromedp"
)

// DomMode controls dom_query output shape.
type DomMode string

const (
	DomModeText      DomMode = "text"
	DomModeOuterHTML DomMode = "outer_html"
	DomModeAttrs     DomMode = "attrs"
)

// DOMQueryOpts bundles the dom_query parameters.
type DOMQueryOpts struct {
	Selector   string
	Mode       DomMode
	MaxMatches int
	MaxChars   int
}

func (o DOMQueryOpts) withDefaults() DOMQueryOpts {
	if o.MaxMatches <= 0 {
		o.MaxMatches = 10
	}
	if o.MaxChars <= 0 {
		o.MaxChars = 4000
	}
	if o.Mode == "" {
		o.Mode = DomModeText
	}
	return o
}

// DomResult is one matched element from dom_query.
type DomResult struct {
	Text    string            `json:"text,omitempty"`
	HTML    string            `json:"html,omitempty"`
	Attrs   map[string]string `json:"attrs,omitempty"`
	Tag     string            `json:"tag,omitempty"`
	Trunc   bool              `json:"truncated,omitempty"`
	OrigLen int               `json:"orig_len,omitempty"`
}

// QueryDOM runs document.querySelectorAll on the active tab and returns up
// to opts.MaxMatches elements shaped per opts.Mode.
func (s *Session) QueryDOM(_ context.Context, opts DOMQueryOpts) ([]DomResult, int, error) {
	tabCtx := s.TabCtx()
	if tabCtx == nil {
		return nil, 0, ErrNoTabSelected
	}
	o := opts.withDefaults()
	expr := buildDOMQueryExpr(o)

	cctx, cancel := context.WithTimeout(tabCtx, 10*time.Second)
	defer cancel()
	var raw string
	if err := chromedp.Run(cctx, chromedp.Evaluate(expr, &raw)); err != nil {
		return nil, 0, fmt.Errorf("dom_query evaluate: %w", err)
	}
	var parsed struct {
		Matched int         `json:"matched"`
		Total   int         `json:"total"`
		Results []DomResult `json:"results"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, 0, fmt.Errorf("dom_query decode: %w", err)
	}
	return parsed.Results, parsed.Total, nil
}

func buildDOMQueryExpr(o DOMQueryOpts) string {
	return fmt.Sprintf(`(() => {
  const sel = %q;
  const max = %d;
  const cap = %d;
  const mode = %q;
  const nodes = Array.from(document.querySelectorAll(sel)).slice(0, max);
  const out = [];
  for (const n of nodes) {
    const tag = n.tagName ? n.tagName.toLowerCase() : '';
    const r = { tag };
    if (mode === 'outer_html') {
      const h = n.outerHTML || '';
      r.orig_len = h.length;
      r.html = h.length > cap ? (h.slice(0, cap) + '…') : h;
      r.truncated = h.length > cap;
    } else if (mode === 'attrs') {
      r.attrs = {};
      if (n.attributes) {
        for (const a of n.attributes) r.attrs[a.name] = a.value;
      }
    } else {
      const t = (n.textContent || '').replace(/\s+/g, ' ').trim();
      r.orig_len = t.length;
      r.text = t.length > cap ? (t.slice(0, cap) + '…') : t;
      r.truncated = t.length > cap;
    }
    out.push(r);
  }
  return JSON.stringify({ matched: nodes.length, results: out, total: document.querySelectorAll(sel).length });
})()`, o.Selector, o.MaxMatches, o.MaxChars, string(o.Mode))
}

// ScreenshotResult describes a saved screenshot file.
type ScreenshotResult struct {
	Path  string
	Bytes int
}

// SessionDir returns the per-session output directory under the user's
// home, creating it if needed.
func SessionDir(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".ibrowse-mcp", "sessions", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// Screenshot captures the current viewport (or the matching element when
// selector != "") and writes a PNG under the session directory.
func (s *Session) Screenshot(_ context.Context, sessionName, selector string) (ScreenshotResult, error) {
	tabCtx := s.TabCtx()
	if tabCtx == nil {
		return ScreenshotResult{}, ErrNoTabSelected
	}
	if sessionName == "" {
		sessionName = fmt.Sprintf("ad-hoc-%d", time.Now().Unix())
	}
	dir, err := SessionDir(sessionName)
	if err != nil {
		return ScreenshotResult{}, err
	}

	var buf []byte
	var act chromedp.Action
	if selector == "" {
		act = chromedp.CaptureScreenshot(&buf)
	} else {
		act = chromedp.Screenshot(selector, &buf, chromedp.ByQuery)
	}

	cctx, cancel := context.WithTimeout(tabCtx, 15*time.Second)
	defer cancel()
	if err := chromedp.Run(cctx, act); err != nil {
		return ScreenshotResult{}, fmt.Errorf("screenshot: %w", err)
	}
	if len(buf) == 0 {
		return ScreenshotResult{}, errors.New("screenshot: empty image")
	}

	path := filepath.Join(dir, fmt.Sprintf("shot-%d.png", time.Now().UnixNano()))
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		return ScreenshotResult{}, err
	}
	return ScreenshotResult{Path: path, Bytes: len(buf)}, nil
}
