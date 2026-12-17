// Package telemetry instruments protected API routes and event handlers.
// No payloads, SQL or application headers are sent to the collector.
package telemetry

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client binds one application path to a provisioned source.
type Client struct {
	endpoint, token, kind string
	http                  *http.Client
}

// New creates a client for an api or event source. Use one token per source.
func New(endpoint, kind, token string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "127.0.0.1")) || len(token) < 32 || strings.TrimSpace(token) != token || (kind != "api" && kind != "event") {
		return nil, fmt.Errorf("invalid telemetry settings")
	}
	return &Client{endpoint: u.JoinPath("v1", kind).String(), kind: kind, token: token, http: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) send(ctx context.Context, action string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/"+action, nil)
	if err != nil {
		return fmt.Errorf("invalid telemetry endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("telemetry unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		return fmt.Errorf("telemetry HTTP %d", resp.StatusCode)
	}
	return nil
}

// Access records a reference before any protected operation.
func (c *Client) Access(ctx context.Context) error { return c.send(ctx, "access") }

// Heartbeat marks this instrumented path healthy. Stop sending on instrumentation loss.
func (c *Client) Heartbeat(ctx context.Context) error { return c.send(ctx, "heartbeat") }

// Run sends heartbeats until cancellation or first failure. Supervise and restart after recovery.
func (c *Client) Run(ctx context.Context, healthy func() bool) error {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		if healthy == nil || !healthy() {
			return fmt.Errorf("instrumentation unhealthy")
		}
		if err := c.Heartbeat(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Middleware guards a route that uses the old field. All calls count conservatively.
func (c *Client) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.kind != "api" || c.Access(r.Context()) != nil {
			http.Error(w, "temporarily unavailable", 503)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Event records an event reference before invoking the callback. Retry on error before acknowledging.
func (c *Client) Event(ctx context.Context, process func(context.Context) error) error {
	if c.kind != "event" || process == nil {
		return fmt.Errorf("invalid event handler")
	}
	if err := c.Access(ctx); err != nil {
		return err
	}
	return process(ctx)
}
