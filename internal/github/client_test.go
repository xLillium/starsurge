package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

const fakeToken = "offline-test-credential"

func testClient(t *testing.T, handler http.HandlerFunc, opts ...Option) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return NewClient(fakeToken, append([]Option{
		WithBaseURL(server.URL + "/api/"), WithTrendingURL(server.URL + "/trending/"), WithHTTPClient(server.Client()),
	}, opts...)...)
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEndpoints(t *testing.T) {
	rawRepo := fixture(t, "repo.json")
	rawReleases := fixture(t, "releases.json")
	rawPage := fixture(t, "trending.html")
	const query = "language:C++ stars:>150 & libraries"
	const readme = "# CLI\n\nCommand line tools.\n"
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.UserAgent() != "starsurge/dev" {
			t.Error("unexpected method or user agent")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Header.Get("Authorization") != "Bearer "+fakeToken || r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
				t.Error("REST authentication or version header mismatch")
			}
		} else if r.Header.Get("Authorization") != "" {
			t.Error("public trending request carried authorization")
		}
		accept := jsonAccept
		var content string
		switch r.URL.EscapedPath() {
		case "/api/repos/cli/cli":
			content = rawRepo
		case "/api/search/repositories":
			q := r.URL.Query()
			if q.Get("q") != query || q.Get("per_page") != "12" || q.Get("sort") != "stars" || q.Get("order") != "desc" {
				t.Error("incorrect search parameters")
			}
			content = `{"items":[` + rawRepo + `,{"full_name":"a/b","fork":true,"archived":true,"license":null}]}`
		case "/api/repos/cli/cli/releases":
			if r.URL.Query().Get("per_page") != "3" {
				t.Error("incorrect release page size")
			}
			content = rawReleases
		case "/api/repos/cli/cli/readme":
			accept, content = "application/vnd.github.raw", readme
		case "/api/rate_limit":
			content = `{"resources":{"core":{"limit":5000,"remaining":4123,"reset":1733001200},"search":{"limit":30,"remaining":12,"reset":1733001000}}}`
		case "/trending/objective%20c":
			if r.URL.Query().Get("since") != "daily" {
				t.Error("incorrect trending period")
			}
			accept, content = "text/html", rawPage
		default:
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Accept") != accept {
			t.Errorf("expected Accept %s", accept)
		}
		fmt.Fprint(w, content)
	})
	ctx := t.Context()
	repo, err := c.Repo(ctx, "cli/cli")
	if err != nil {
		t.Fatal(err)
	}
	if repo.FullName != "cli/cli" || repo.Description != "GitHub’s official command line tool" ||
		repo.Language != "Go" || repo.License != "MIT" || repo.Stars != 47399 || repo.Forks != 9517 ||
		!reflect.DeepEqual(repo.Topics, []string{"cli", "git", "github-api-v4", "golang"}) || repo.Archived || repo.Fork ||
		repo.CreatedAt.Format(time.RFC3339) != "2019-10-03T15:24:53Z" || repo.PushedAt.Format(time.RFC3339) != "2026-12-01T19:36:53Z" {
		t.Fatalf("unexpected repo: %+v", repo)
	}
	repos, err := c.SearchRepos(ctx, query, 12)
	if err != nil || len(repos) != 2 || !reflect.DeepEqual(repos[0], *repo) ||
		!reflect.DeepEqual(repos[1], Repository{FullName: "a/b", Fork: true, Archived: true}) {
		t.Fatalf("unexpected search result: %+v, %v", repos, err)
	}
	releases, err := c.Releases(ctx, "cli/cli", 3)
	if err != nil || len(releases) != 1 {
		t.Fatalf("unexpected releases: %v", err)
	}
	release := releases[0]
	if release.TagName != "v2.106.0" || release.Name != "GitHub CLI 2.106.0" ||
		release.HTMLURL != "https://github.com/cli/cli/releases/tag/v2.106.0" || !strings.HasPrefix(release.Body, "## Security") ||
		release.Draft || release.Prerelease || release.PublishedAt.Format(time.RFC3339) != "2026-11-25T22:48:46Z" {
		t.Fatal("incorrect release metadata")
	}
	if text, readErr := c.Readme(ctx, "cli/cli"); text != readme || readErr != nil {
		t.Fatalf("unexpected README: %q, %v", text, readErr)
	}
	status, err := c.RateLimit(ctx)
	want := RateLimitStatus{5000, 4123, time.Unix(1733001200, 0).UTC(), 30, 12, time.Unix(1733001000, 0).UTC()}
	if err != nil || *status != want {
		t.Fatalf("unexpected quotas: %+v, %v", status, err)
	}
	page, err := c.Trending(ctx, "objective c", "daily")
	if err != nil || len(page) != 2 || page[0].FullName != "datazip-inc/olake-go" || page[0].Gain != 56 ||
		page[0].Period != "today" || !strings.HasPrefix(page[0].Description, "OLake Go:") ||
		page[1].FullName != "vxcontrol/pentagi" || page[1].Gain != 85 {
		t.Fatalf("unexpected trending rows: %+v, %v", page, err)
	}
}

func TestNotFound(t *testing.T) {
	c := testClient(t, http.NotFound)
	ctx := t.Context()
	_, repoErr := c.Repo(ctx, "owner/repo")
	readme, readErr := c.Readme(ctx, "owner/repo")
	_, releasesErr := c.Releases(ctx, "owner/repo", 1)
	_, searchErr := c.SearchRepos(ctx, "go", 1)
	_, rateErr := c.RateLimit(ctx)
	_, trendingErr := c.Trending(ctx, "", "weekly")
	for _, err := range []error{repoErr, readErr, releasesErr, searchErr, rateErr, trendingErr} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("expected ErrNotFound, got %v", err)
		}
	}
	if readme != "" {
		t.Error("expected empty README")
	}
}

func TestInvalidPaths(t *testing.T) {
	c := testClient(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	ctx := t.Context()
	_, repoErr := c.Repo(ctx, "owner")
	_, readErr := c.Readme(ctx, "../private")
	_, releasesErr := c.Releases(ctx, "a/b/c", 3)
	_, trendingErr := c.Trending(ctx, "..", "daily")
	for _, err := range []error{repoErr, readErr, releasesErr, trendingErr} {
		if err == nil {
			t.Error("accepted invalid path")
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestErrorsOmitSensitiveData(t *testing.T) {
	ctx := t.Context()
	for _, status := range []int{200, 401, 403, 429, 500} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, r.Header.Get("Authorization"))
		})
		_, err := c.Repo(ctx, "a/b")
		if err == nil || strings.Contains(err.Error(), fakeToken) {
			t.Errorf("missing or unsafe error for status %d", status)
		}
	}
	for _, c := range []*Client{
		NewClient(fakeToken, WithBaseURL("http://"+fakeToken+"%")),
		NewClient(fakeToken, WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New(r.Header.Get("Authorization"))
		})})),
	} {
		_, err := c.SearchRepos(ctx, fakeToken, 2)
		if err == nil || strings.Contains(err.Error(), fakeToken) {
			t.Fatal("missing or unsafe request error")
		}
	}
}

func TestResponseSizeAndClosure(t *testing.T) {
	for _, size := range []int{maxReadme, maxReadme + 1} {
		body := &trackedBody{Reader: strings.NewReader(strings.Repeat("x", size))}
		c := NewClient("", WithUserAgent("test-agent"), WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "" || r.UserAgent() != "test-agent" {
				t.Error("incorrect anonymous or custom user-agent headers")
			}
			return &http.Response{StatusCode: 200, Body: body}, nil
		})}))
		content, err := c.Readme(t.Context(), "a/b")
		if !body.closed || (err == nil) != (size == maxReadme) || (err == nil && len(content) != size) {
			t.Errorf("unexpected result for %d bytes: length=%d, closed=%t, err=%v", size, len(content), body.closed, err)
		}
	}
}

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error {
	b.closed = true
	return nil
}

func TestReadFailure(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "200")
		fmt.Fprint(w, fakeToken)
	})
	if _, err := c.Readme(t.Context(), "a/b"); err == nil || strings.Contains(err.Error(), fakeToken) {
		t.Fatal("expected safe read error")
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if !errors.Is(safeIOError(t.Context(), fmt.Errorf("wrapped: %w", cause), ""), cause) {
			t.Error("lost transport cancellation")
		}
	}
}
