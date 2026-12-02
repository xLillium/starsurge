package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("notify: invalid destination URL")
	}
	loopback := strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return nil, errors.New("notify: destination requires HTTPS outside loopback")
	}
	return u, nil
}

// requestJSON never includes the URL, response text, or transport error in its errors.
func requestJSON(ctx context.Context, client *http.Client, method, target string, payload, result any) (int, error) {
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			return 0, errors.New("notify: cannot encode payload")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, target, &body)
	if err != nil {
		return 0, errors.New("notify: invalid request")
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := http.Client{Timeout: 30 * time.Second}
	if client != nil {
		c = *client
	}
	// Redirects could forward private digests or reveal credentials in a Referer.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req) // #nosec G704 -- destination supplied by the operator and validated by endpoint.
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, errors.New("notify: HTTP request failed")
	}
	defer resp.Body.Close() //nolint:errcheck // Read-only response.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("notify: HTTP status %d", resp.StatusCode)
	}
	if result == nil {
		// Drain small acknowledgments so the transport can reuse the connection.
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if err != nil {
			return 0, errors.New("notify: cannot read acknowledgment")
		}
		return resp.StatusCode, nil
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, result) != nil {
		return 0, errors.New("notify: invalid or oversized response")
	}
	return resp.StatusCode, nil
}
