// Package headroom provides a typed read-only client for the Headroom proxy
// control endpoints (/stats, /health, /stats-history, /metrics).
package headroom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client polls a single Headroom proxy base URL.
type Client struct {
	Base    string
	HTTP    *http.Client
	Version string // overridden by caller when parsing /metrics
}

// New constructs a client. base should look like "http://127.0.0.1:8787".
func New(base string, timeout time.Duration) *Client {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = "http://127.0.0.1:8787"
	}
	return &Client{
		Base: base,
		HTTP: &http.Client{Timeout: timeout},
	}
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	u := c.Base + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("connect %s: %w", c.Base, ue.Err)
		}
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20)) // 8 MiB cap
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, truncate(string(body), 200))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s: decode: %w", path, err)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// Snapshot bundles the data from the four endpoints into one render payload.
// Fields may be nil when their endpoint is unreachable; the UI degrades
// gracefully by showing "n/a".
type Snapshot struct {
	Stats   *Stats
	Health  *Health
	History *History
	Fetched time.Time
	Err     error // last network error (nil if at least /stats succeeded)
}

// Fetch polls all endpoints concurrently and returns a Snapshot.
func (c *Client) Fetch(ctx context.Context) Snapshot {
	var snap Snapshot
	type result struct {
		name string
		val  any
		err  error
	}
	jobs := []struct {
		name string
		path string
		out  any
	}{
		{"stats", "/stats", &Stats{}},
		{"health", "/health", &Health{}},
		{"history", "/stats-history", &History{}},
	}
	results := make(chan result, len(jobs))
	for _, j := range jobs {
		j := j
		go func() {
			r := result{name: j.name}
			r.err = c.get(ctx, j.path, j.out)
			if r.err == nil {
				r.val = j.out
			}
			results <- r
		}()
	}
	for range jobs {
		r := <-results
		if r.err != nil {
			if snap.Err == nil {
				snap.Err = fmt.Errorf("%s: %w", r.name, r.err)
			}
			continue
		}
		switch r.name {
		case "stats":
			snap.Stats = r.val.(*Stats)
		case "health":
			snap.Health = r.val.(*Health)
		case "history":
			snap.History = r.val.(*History)
		}
	}
	snap.Fetched = time.Now()
	return snap
}
