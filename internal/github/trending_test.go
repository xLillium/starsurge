package github

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func TestTrendingMarkupVariations(t *testing.T) {
	const page = `<article class=Box-row-extra><h2><a href="/exclude/me">Ignored</a></h2></article>
	<div class=Box-row><h2><a href="/not/article">X</a></h2></div>
	<article class=Box-row><p>Sponsored</p></article>
	<article class=Box-row><h2><a href="https://elsewhere.test/a/b">External</a></h2></article>
	<article class=Box-row><h2><a href="/a/b/issues">Issues</a></h2></article>
	<article class="has-border Box-row extra"><a href="/wrong/repo">Ignored</a>
	<h2><a href="/a/">Invalid</a><a href=" /aa/bb ">display text</a></h2>
	<p>  A &amp; B <em>across</em><br> two   lines. </p>
	<span><svg></svg><strong>1,234</strong> stars this week</span></article>
	<article class=Box-row><h2><a href="/c/d">c/d</a></h2><span>1 star this month</span></article>
	<article class=Box-row><h2><a href="/e/f">E</a></h2><p>50 stars today</p></article>
	<article class=Box-row><h2><a href="/g/h">G</a></h2>  0 stars today  </article>
	<article class=Box-row><h2><a href="/i/j">I</a></h2><span>99999999999999999999999999 stars today</span></article>`
	got, err := ParseTrending(strings.NewReader(page))
	want := []TrendingRepo{
		{"aa/bb", "A & B across two lines.", 1234, "this week"},
		{"c/d", "", 1, "this month"},
		{"e/f", "50 stars today", 0, ""},
		{"g/h", "", 0, "today"},
		{"i/j", "", 0, ""},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("trending rows = %+v, %v; want %+v", got, err, want)
	}
}

func TestTrendingReaderError(t *testing.T) {
	failure := errors.New("fixture read failure")
	if _, err := ParseTrending(iotest.ErrReader(failure)); !errors.Is(err, failure) {
		t.Fatal("lost HTML reader error:", err)
	}
}
