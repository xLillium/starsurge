// Package scoring estimates star velocity and ranks repositories by momentum, relevance, and quality.
package scoring

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/xLillium/starsurge/internal/config"
)

// Candidate holds discovery metadata and the results of scoring one repository.
type Candidate struct {
	FullName         string
	Description      string
	Stars            int
	Forks            int
	Language         string
	Topics           []string
	CreatedAt        *time.Time
	PushedAt         *time.Time
	License          string
	Archived         bool
	Fork             bool
	Enriched         bool
	Sources          map[string]struct{}
	TrendingDaily    int
	TrendingWeekly   int
	Gain             float64
	GainSource       string
	Relevance        int
	PrimaryRelevance int
	Flags            []string
	Score            float64
	Readme           string
}

// URL returns the repository's GitHub URL.
func (c *Candidate) URL() string { return "https://github.com/" + c.FullName }

// AgeDays reports fractional days since creation when the creation time is known.
func (c *Candidate) AgeDays(now time.Time) (float64, bool) {
	if c.CreatedAt == nil {
		return 0, false
	}
	return now.Sub(*c.CreatedAt).Hours() / 24, true
}

// AddSource records a discovery source once.
func (c *Candidate) AddSource(src string) {
	if c.Sources == nil {
		c.Sources = make(map[string]struct{})
	}
	c.Sources[src] = struct{}{}
}

// PrevSnapshot holds a previous star count and its observation time.
type PrevSnapshot struct {
	TakenAt time.Time
	Stars   int
}

var separators = regexp.MustCompile(`[^a-z0-9]+`)

// Normalize lowercases text and pads it with single spaces for whole-term matching.
func Normalize(text string) string {
	cleaned := strings.TrimSpace(separators.ReplaceAllString(strings.ToLower(text), " "))
	if cleaned == "" {
		return " "
	}
	return " " + cleaned + " "
}

// Relevance sums the weights of distinct matching terms within each group.
func Relevance(texts []string, groups []config.RelevanceGroup) (total, primary int) {
	haystack := Normalize(strings.Join(texts, " "))
	for _, group := range groups {
		matched := make(map[string]bool)
		for _, word := range group.Words {
			term := Normalize(word)
			if strings.TrimSpace(term) == "" || matched[term] || !strings.Contains(haystack, term) {
				continue
			}
			matched[term] = true
			total += group.Weight
			if group.IsPrimary() {
				primary += group.Weight
			}
		}
	}
	return total, primary
}

// ComputeRelevance updates relevance from the repository name, description, and topics.
func ComputeRelevance(c *Candidate, groups []config.RelevanceGroup) {
	texts := []string{strings.ReplaceAll(c.FullName, "/", " "), c.Description, strings.Join(c.Topics, " ")}
	c.Relevance, c.PrimaryRelevance = Relevance(texts, groups)
}

// NeedsEnrichment reports whether the discovery metadata qualifies for an API lookup.
func NeedsEnrichment(c *Candidate, groups []config.RelevanceGroup) bool {
	ComputeRelevance(c, groups)
	return c.PrimaryRelevance >= 1
}

// ComputeGain estimates stars per day using local history, trending feeds, or repository age.
func ComputeGain(c *Candidate, prev *PrevSnapshot, now time.Time, newRepoWindowDays int) {
	if prev != nil {
		elapsed := now.Sub(prev.TakenAt).Hours() / 24
		if elapsed >= 0.5 && elapsed <= 7 {
			c.Gain = float64(c.Stars-prev.Stars) / elapsed
			c.GainSource = "local history"
			return
		}
	}
	switch {
	case c.TrendingDaily > 0:
		c.Gain, c.GainSource = float64(c.TrendingDaily), "GitHub Trending 24h"
	case c.TrendingWeekly > 0:
		c.Gain, c.GainSource = float64(c.TrendingWeekly)/7, "GitHub Trending 7d avg"
	default:
		if age, ok := c.AgeDays(now); ok && age >= 0 && age <= float64(newRepoWindowDays) {
			c.Gain, c.GainSource = float64(c.Stars)/math.Max(age, 1), "since creation avg"
			return
		}
		c.Gain, c.GainSource = 0, "unknown"
	}
}

var listHint = regexp.MustCompile(`(?i)\b(awesome|curated list|list of|collection of|resources|roadmap|interview)\b`)

// Evaluate updates relevance, quality flags, and score. It returns an exclusion reason or an empty string.
func Evaluate(c *Candidate, filters config.FiltersConfig, rel config.RelevanceConfig, now time.Time) string {
	ComputeRelevance(c, rel.Groups)
	c.Score = 0
	c.Flags = nil
	switch {
	case c.Fork:
		return "fork"
	case c.Archived:
		return "archived"
	case c.Stars < filters.MinStars:
		return "below min stars"
	case c.Relevance < rel.MinScore || c.PrimaryRelevance < rel.MinPrimaryScore:
		return "off-topic"
	case filters.MaxInactiveDays > 0 && c.PushedAt != nil && now.Sub(*c.PushedAt) > time.Duration(filters.MaxInactiveDays)*24*time.Hour:
		return "inactive"
	}

	quality := 1.0
	if listHint.MatchString(Normalize(c.FullName + " " + c.Description)) {
		quality *= 0.5
		c.Flags = append(c.Flags, "list/resources rather than code")
	}
	if c.Stars >= 300 && float64(c.Forks) < float64(c.Stars)*filters.MinForkRatio {
		quality *= 0.6
		c.Flags = append(c.Flags, "very low fork-to-star ratio (possibly inflated stars)")
	}
	if license := strings.TrimSpace(c.License); license == "" || strings.EqualFold(license, "NOASSERTION") {
		quality *= 0.9
		c.Flags = append(c.Flags, "no license")
	}

	gain := math.Max(c.Gain, 0)
	growth := math.Min(gain/math.Max(float64(c.Stars)-gain, 20), 2)
	momentum := math.Log10(1+gain) * (1 + growth/2)
	focus := 1 + math.Min(float64(c.Relevance), 12)/6
	c.Score = math.Round(momentum*focus*quality*1000) / 1000
	return ""
}

// SortCandidates ranks candidates by descending score, gain, and stars, then by ascending full name.
func SortCandidates(candidates []*Candidate) {
	slices.SortFunc(candidates, func(a, b *Candidate) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(b.Gain, a.Gain),
			cmp.Compare(b.Stars, a.Stars), strings.Compare(a.FullName, b.FullName))
	})
}
