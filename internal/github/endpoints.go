package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var validRepoName = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)

// GitHub represents the license as an object, or null for unlicensed repos.
type apiRepository struct {
	Repository
	LicenseInfo struct {
		SPDX string `json:"spdx_id"`
	} `json:"license"`
}

func (r apiRepository) repository() Repository {
	r.License = r.LicenseInfo.SPDX
	return r.Repository
}

func validFullName(name string) bool {
	if !validRepoName.MatchString(name) {
		return false
	}
	owner, repo, _ := strings.Cut(name, "/")
	return owner != "." && owner != ".." && repo != "." && repo != ".."
}

func (c *Client) repoURL(name string) (string, error) {
	if !validFullName(name) {
		return "", errors.New("invalid GitHub repository name")
	}
	owner, repo, _ := strings.Cut(name, "/")
	return c.baseURL + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo), nil
}

func (c *Client) json(ctx context.Context, resource, target string, value any) error {
	body, err := c.get(ctx, resource, target, jsonAccept, maxResponse, true)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, value); err != nil {
		return errors.New("invalid GitHub JSON response")
	}
	return nil
}

// Repo retrieves the named owner/repository.
func (c *Client) Repo(ctx context.Context, fullName string) (*Repository, error) {
	target, err := c.repoURL(fullName)
	if err != nil {
		return nil, err
	}
	var data apiRepository
	if err := c.json(ctx, "core", target, &data); err != nil {
		return nil, err
	}
	repo := data.repository()
	return &repo, nil
}

// SearchRepos searches repositories in descending star order.
func (c *Client) SearchRepos(ctx context.Context, query string, perPage int) ([]Repository, error) {
	q := url.Values{"q": {query}, "per_page": {strconv.Itoa(perPage)}, "sort": {"stars"}, "order": {"desc"}}
	var data struct{ Items []apiRepository }
	if err := c.json(ctx, "search", c.baseURL+"/search/repositories?"+q.Encode(), &data); err != nil {
		return nil, err
	}
	repos := make([]Repository, len(data.Items))
	for i, item := range data.Items {
		repos[i] = item.repository()
	}
	return repos, nil
}

// Releases returns a page of releases for the named repository.
func (c *Client) Releases(ctx context.Context, fullName string, perPage int) ([]Release, error) {
	target, err := c.repoURL(fullName)
	if err != nil {
		return nil, err
	}
	var releases []Release
	if err := c.json(ctx, "core", target+"/releases?per_page="+strconv.Itoa(perPage), &releases); err != nil {
		return nil, err
	}
	return releases, nil
}

// Readme returns the raw README text, or an empty string and ErrNotFound on HTTP 404.
func (c *Client) Readme(ctx context.Context, fullName string) (string, error) {
	target, err := c.repoURL(fullName)
	if err != nil {
		return "", err
	}
	body, err := c.get(ctx, "core", target+"/readme", "application/vnd.github.raw", maxReadme, true)
	return string(body), err
}

// RateLimit retrieves the core and search quotas from /rate_limit (exempt from core quota).
func (c *Client) RateLimit(ctx context.Context) (*RateLimitStatus, error) {
	type quota struct {
		Limit, Remaining int
		Reset            int64
	}
	var data struct{ Resources struct{ Core, Search quota } }
	if err := c.json(ctx, "", c.baseURL+"/rate_limit", &data); err != nil {
		return nil, err
	}
	core, search := data.Resources.Core, data.Resources.Search
	return &RateLimitStatus{
		CoreLimit: core.Limit, CoreRemaining: core.Remaining, CoreReset: time.Unix(core.Reset, 0).UTC(),
		SearchLimit: search.Limit, SearchRemaining: search.Remaining, SearchReset: time.Unix(search.Reset, 0).UTC(),
	}, nil
}

// Trending retrieves a public trending page. An empty language includes all languages.
func (c *Client) Trending(ctx context.Context, language, since string) ([]TrendingRepo, error) {
	target := c.trendingURL
	if language != "" {
		if language == "." || language == ".." {
			return nil, errors.New("invalid trending language")
		}
		target += "/" + url.PathEscape(language)
	}
	body, err := c.get(ctx, "trending", target+"?since="+url.QueryEscape(since), "text/html", maxResponse, false)
	if err != nil {
		return nil, err
	}
	return ParseTrending(bytes.NewReader(body))
}
