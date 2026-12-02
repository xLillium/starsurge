package github

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) remember(resource string, reset time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A slower in-flight response must not shorten a newer cooldown.
	if reset.After(c.resetAt[resource]) {
		c.resetAt[resource] = reset
	}
}

func (c *Client) wait(ctx context.Context, resource string) error {
	var sleptUntil time.Time
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		reset := c.resetAt[resource]
		c.mu.Unlock()
		delay := reset.Sub(c.now())
		if delay <= 0 || !reset.After(sleptUntil) {
			return nil
		}
		if delay > c.maxRateWait {
			return &RateLimitError{Resource: resource, ResetAt: reset}
		}
		if err := c.sleep(ctx, delay); err != nil {
			return err
		}
		sleptUntil = reset
	}
}

const maxRememberedReset = time.Hour

func headerReset(h http.Header, now time.Time) time.Time {
	var reset time.Time
	if h.Get("X-RateLimit-Remaining") == "0" {
		if sec, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			reset = time.Unix(sec, 0).UTC()
		}
	}
	if v := h.Get("Retry-After"); v != "" {
		retry, err := http.ParseTime(v)
		if err != nil {
			if seconds, parseErr := strconv.ParseUint(v, 10, 32); parseErr == nil {
				retry = now.Add(time.Duration(seconds) * time.Second)
			}
		}
		if retry.After(reset) {
			reset = retry
		}
	}
	if capTime := now.Add(maxRememberedReset); reset.After(capTime) {
		reset = capTime
	}
	return reset
}

func (c *Client) get(ctx context.Context, resource, target, accept string, limit int64, authenticated bool) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		if resource != "" {
			if err := c.wait(ctx, resource); err != nil {
				return nil, err
			}
		}
		body, h, status, err := c.fetch(ctx, target, accept, limit, authenticated)
		exhausted := h.Get("X-RateLimit-Remaining") == "0"
		if status == http.StatusOK && exhausted && resource != "" {
			c.remember(resource, headerReset(h, c.now()))
		}
		if err != nil {
			return nil, err
		}
		switch status {
		case http.StatusOK:
			return body, nil
		case http.StatusForbidden, http.StatusTooManyRequests:
			isRateLimited := status == http.StatusTooManyRequests || exhausted || h.Get("Retry-After") != ""
			if !isRateLimited {
				return nil, statusError(status)
			}
			reset := headerReset(h, c.now())
			if resource != "" && !reset.IsZero() {
				c.remember(resource, reset)
			}
			if attempt == 0 && (exhausted || h.Get("Retry-After") != "") {
				continue
			}
			return nil, &RateLimitError{Resource: resource, ResetAt: reset}
		default:
			return nil, statusError(status)
		}
	}
}
