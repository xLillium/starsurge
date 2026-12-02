package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxResponse = 4 << 20
	maxReadme   = 1 << 20
	jsonAccept  = "application/vnd.github+json"
)

// Client retrieves REST and trending data. Its methods may be called concurrently.
type Client struct {
	token, baseURL, trendingURL, userAgent string
	httpClient                             *http.Client
	maxRateWait                            time.Duration
	now                                    func() time.Time
	sleep                                  func(context.Context, time.Duration) error
	mu                                     sync.Mutex
	resetAt                                map[string]time.Time
}

// Option configures a Client at construction time.
type Option func(*Client)

// WithBaseURL sets the trusted REST endpoint, which receives the bearer token.
func WithBaseURL(url string) Option {
	return func(c *Client) { c.baseURL = strings.TrimRight(url, "/") }
}

// WithTrendingURL sets the public trending page URL, including its /trending path.
func WithTrendingURL(url string) Option {
	return func(c *Client) { c.trendingURL = strings.TrimRight(url, "/") }
}

// WithHTTPClient sets the HTTP transport and timeout policy for all requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) { c.httpClient = client }
}

// WithUserAgent sets the User-Agent header.
func WithUserAgent(agent string) Option { return func(c *Client) { c.userAgent = agent } }

// WithMaxRateWait sets the longest allowed wait for a quota reset.
func WithMaxRateWait(wait time.Duration) Option { return func(c *Client) { c.maxRateWait = wait } }

// WithClock supplies the clock used to evaluate quota resets.
func WithClock(now func() time.Time) Option { return func(c *Client) { c.now = now } }

// WithSleep supplies a context-aware wait function.
func WithSleep(sleep func(context.Context, time.Duration) error) Option {
	return func(c *Client) { c.sleep = sleep }
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if len(via) > 0 {
		prev := via[0].URL
		if req.URL.Scheme != prev.Scheme || !strings.EqualFold(req.URL.Host, prev.Host) {
			req.Header.Del("Authorization")
		}
	}
	return nil
}

// NewClient creates a GitHub client. An empty token uses anonymous access.
func NewClient(token string, opts ...Option) *Client {
	c := &Client{
		token: token, baseURL: "https://api.github.com", trendingURL: "https://github.com/trending",
		httpClient: &http.Client{Timeout: 30 * time.Second, CheckRedirect: checkRedirect},
		userAgent:  "starsurge/dev", maxRateWait: 65 * time.Second, now: time.Now,
		sleep: sleepContext, resetAt: make(map[string]time.Time),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// fetch performs a single GET. Error bodies and transport messages may echo
// credentials or queries, so only safe diagnostics leave the transport boundary.
func (c *Client) fetch(ctx context.Context, target, accept string, limit int64, authenticated bool) ([]byte, http.Header, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, nil, 0, errors.New("invalid GitHub request URL")
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", c.userAgent)
	if authenticated {
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
	}
	resp, err := c.httpClient.Do(req) // #nosec G704 -- endpoint origins are supplied by the client constructor.
	if err != nil {
		return nil, nil, 0, safeIOError(ctx, err, "GitHub request failed")
	}
	var body []byte
	if resp.StatusCode == http.StatusOK {
		body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	}
	if closeErr := resp.Body.Close(); err == nil && resp.StatusCode == http.StatusOK {
		err = closeErr
	}
	if err != nil {
		return nil, resp.Header, resp.StatusCode, safeIOError(ctx, err, "could not read GitHub response")
	}
	if int64(len(body)) > limit {
		return nil, resp.Header, resp.StatusCode, errors.New("GitHub response exceeds size limit")
	}
	return body, resp.Header, resp.StatusCode, nil
}

func safeIOError(ctx context.Context, err error, message string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	return errors.New(message)
}

func statusError(status int) error {
	if status == http.StatusNotFound {
		return ErrNotFound
	}
	return fmt.Errorf("GitHub returned HTTP %d", status)
}
