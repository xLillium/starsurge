// Package github retrieves repository metadata and public trending lists from GitHub.
package github

import (
	"errors"
	"fmt"
	"time"
)

// ErrNotFound indicates that GitHub returned HTTP 404.
var ErrNotFound = errors.New("github resource not found")

// ErrRateLimited indicates that GitHub refused a request or its quota is exhausted.
var ErrRateLimited = errors.New("github rate limit exceeded")

// RateLimitError identifies the exhausted resource. ResetAt is zero if unknown.
type RateLimitError struct {
	Resource string
	ResetAt  time.Time
}

func (e *RateLimitError) Error() string {
	if e.ResetAt.IsZero() {
		return fmt.Sprintf("%s (%s)", ErrRateLimited, e.Resource)
	}
	return fmt.Sprintf("%s (%s, resets %s)", ErrRateLimited, e.Resource, e.ResetAt.UTC().Format(time.RFC3339))
}

// Unwrap allows callers to match ErrRateLimited with errors.Is.
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// Repository contains GitHub's summary of a repository, including its SPDX license ID.
type Repository struct {
	FullName    string     `json:"full_name"`
	Description string     `json:"description"`
	Language    string     `json:"language"`
	License     string     `json:"license"`
	Stars       int        `json:"stargazers_count"`
	Forks       int        `json:"forks_count"`
	Topics      []string   `json:"topics"`
	CreatedAt   *time.Time `json:"created_at"`
	PushedAt    *time.Time `json:"pushed_at"`
	Archived    bool       `json:"archived"`
	Fork        bool       `json:"fork"`
}

// Release describes a published or draft GitHub release.
type Release struct {
	TagName     string     `json:"tag_name"`
	Name        string     `json:"name"`
	HTMLURL     string     `json:"html_url"`
	Body        string     `json:"body"`
	Draft       bool       `json:"draft"`
	Prerelease  bool       `json:"prerelease"`
	PublishedAt *time.Time `json:"published_at"`
}

// TrendingRepo represents one repository's gain over a trending period.
type TrendingRepo struct {
	FullName, Description string
	Gain                  int
	Period                string
}

// RateLimitStatus reports the authenticated or anonymous client's REST quotas.
type RateLimitStatus struct {
	CoreLimit, CoreRemaining     int
	CoreReset                    time.Time
	SearchLimit, SearchRemaining int
	SearchReset                  time.Time
}
