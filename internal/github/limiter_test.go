package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateLimitRetry(t *testing.T) {
	start := time.Unix(1800000000, 0).UTC()
	for _, tc := range []struct {
		name        string
		status      int
		headers     http.Header
		delay       time.Duration
		maxWait     time.Duration
		alwaysFails bool
		wantCalls   int32
	}{
		{"403 primary", 403, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"1800000065"}}, 65 * time.Second, 65 * time.Second, false, 2},
		{"429 retry seconds", 429, http.Header{"Retry-After": {"2"}, "X-Ratelimit-Reset": {"1800001000"}}, 2 * time.Second, 3 * time.Second, false, 2},
		{"403 retry date", 403, http.Header{"Retry-After": {start.Add(time.Second).Format(http.TimeFormat)}}, time.Second, time.Second, false, 2},
		{"429 retry only once", 429, http.Header{"Retry-After": {"3"}}, 3 * time.Second, 4 * time.Second, true, 2},
		{"429 long wait", 429, http.Header{"Retry-After": {"66"}}, 66 * time.Second, 65 * time.Second, false, 1},
		{"403 no quota hint", 403, nil, 0, time.Second, true, 1},
		{"429 no quota hint", 429, nil, 0, time.Second, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := start
			var calls atomic.Int32
			var waits []time.Duration
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 || tc.alwaysFails {
					for key, values := range tc.headers {
						w.Header().Set(key, values[0])
					}
					w.WriteHeader(tc.status)
					return
				}
				fmt.Fprint(w, `{"full_name":"a/b"}`)
			}, WithClock(func() time.Time { return now }), WithMaxRateWait(tc.maxWait), WithSleep(func(_ context.Context, d time.Duration) error {
				now = now.Add(d)
				waits = append(waits, d)
				return nil
			}))
			repo, err := c.Repo(t.Context(), "a/b")
			if tc.alwaysFails || tc.wantCalls == 1 {
				var limit *RateLimitError
				if !errors.Is(err, ErrRateLimited) || !errors.As(err, &limit) || limit.Resource != "core" {
					t.Fatalf("unexpected limit error: %v", err)
				}
				var want time.Time
				if tc.delay > 0 {
					want = now.Add(tc.delay)
				}
				if !limit.ResetAt.Equal(want) || limit.Error() == "" {
					t.Fatalf("incorrect reset: %v, want %v", limit, want)
				}
			} else if err != nil || repo.FullName != "a/b" {
				t.Fatalf("request failed after retry: %v", err)
			}
			if calls.Load() != tc.wantCalls || len(waits) != int(tc.wantCalls)-1 ||
				(len(waits) > 0 && waits[0] != tc.delay) {
				t.Fatalf("got %d requests and waits %v", calls.Load(), waits)
			}
		})
	}
}

func TestSuccessfulExhaustionIsolatesBuckets(t *testing.T) {
	now := time.Unix(1800000000, 0)
	reset := now.Add(time.Minute)
	var coreCalls, searchCalls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search/repositories":
			searchCalls.Add(1)
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		default:
			coreCalls.Add(1)
		}
		fmt.Fprint(w, "{}")
	}, WithClock(func() time.Time { return now }), WithMaxRateWait(time.Second))
	ctx := t.Context()
	if _, err := c.SearchRepos(ctx, "q", 1); err != nil {
		t.Fatal(err)
	}
	_, err := c.SearchRepos(ctx, "q", 1)
	var limit *RateLimitError
	if !errors.As(err, &limit) || limit.Resource != "search" || !limit.ResetAt.Equal(reset) {
		t.Fatalf("expected exhausted search limit: %v", err)
	}
	if _, err := c.Repo(ctx, "a/b"); err != nil {
		t.Fatal("search exhaustion blocked core:", err)
	}
	if coreCalls.Load() != 1 || searchCalls.Load() != 1 {
		t.Fatal("unexpected request reached server")
	}
	now = reset
	if _, err := c.SearchRepos(ctx, "q", 1); err != nil {
		t.Fatal("elapsed reset still blocking:", err)
	}
}

func TestCancelCoreWaitWhileSearchContinues(t *testing.T) {
	waiting := make(chan struct{})
	var coreCalls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/repos/a/b" {
			coreCalls.Add(1)
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, "{}")
	}, WithSleep(func(ctx context.Context, d time.Duration) error {
		close(waiting)
		return sleepContext(ctx, d)
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.Repo(ctx, "a/b")
		done <- err
	}()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("core did not start waiting")
	}
	if _, err := c.SearchRepos(ctx, "q", 1); err != nil {
		t.Fatal("core wait blocked search:", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("expected canceled wait:", err)
	}
	if _, err := c.Repo(ctx, "a/b"); !errors.Is(err, context.Canceled) || coreCalls.Load() != 1 {
		t.Fatal("canceled request reached server")
	}
}

func TestDefaultSleepAndResetExtension(t *testing.T) {
	if err := sleepContext(t.Context(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	var c *Client
	c = NewClient("", WithClock(func() time.Time { return now }), WithSleep(func(_ context.Context, _ time.Duration) error {
		c.remember("core", now.Add(time.Hour))
		c.remember("core", now.Add(time.Second))
		return nil
	}))
	c.remember("core", now.Add(time.Second))
	var rate *RateLimitError
	if err := c.wait(t.Context(), "core"); !errors.As(err, &rate) || !rate.ResetAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("lost extended reset: %v", err)
	}
}
