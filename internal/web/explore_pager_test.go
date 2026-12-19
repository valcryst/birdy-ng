package web

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLookingGlassUnknownTotalPagerHasNoPageCounts(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routeLookup = familyPagedRouteLookup(mixedFamilyRouteRows())

	page := env.do(t, http.MethodGet, "/lg?tab=routes&type=protocol&target=iBGP_SR7_V4&all=1&family=ipv6", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("Routes page: %d", page.Code)
	}
	body := page.Body.String()
	assertPageStrings(t, body, []string{
		"data-lg-pager-unknown",
		`>Page 1</span>`,
		"rows 1–50 · more available",
		`data-family="ipv6" data-total=""`,
	}, []string{`class="pager-page" href`, "pager-gap"})
	if strings.Contains(body, "of 631") {
		t.Error("unknown total leaked a page count")
	}
}

func TestUnknownTotalPagerKeepsDirectFirstLinkOnDeepPages(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/lg?tab=routes&offset=5000&limit=50", nil)
	p := newPager(r, 5000, 50, 0, TotalUnknown, false)

	links := p.Links()
	var labels []string
	for _, l := range links {
		labels = append(labels, l.Label)
	}
	if got, want := strings.Join(labels, ","), "1,…,99,100,Page 101"; got != want {
		t.Errorf("links = %s, want %s", got, want)
	}
	if want := "offset=0"; !strings.Contains(links[0].URL, want) {
		t.Errorf("first link %q lacks %q", links[0].URL, want)
	}
}

func TestPagerSurvivesHugeTotalsAndOffsets(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/lg", nil)

	known := newPager(r, 0, 1, 1, math.MaxInt, true)
	if got := known.TotalPages(); got != math.MaxInt {
		t.Errorf("TotalPages = %d, want MaxInt", got)
	}
	if got := len(known.Links()); got > 3*pagerWindow+4 {
		t.Errorf("Links grew with the total: %d entries", got)
	}

	deep := newPager(r, math.MaxInt, 1, 1, math.MaxInt, true)
	if deep.NextLink() != "" {
		t.Error("NextLink wrapped past the last representable page")
	}
	if deep.PrevLink() == "" || deep.FirstRow() < 1 || deep.LastRow() < 1 {
		t.Error("prev link or row range broke at the maximum offset")
	}
	if len(deep.Links()) == 0 || deep.Summary() == "" {
		t.Error("pager at the maximum offset rendered nothing")
	}

	unknown := newPager(r, math.MaxInt-1, 50, 1, TotalUnknown, true)
	if len(unknown.Links()) == 0 || unknown.NextLink() != "" {
		t.Error("unknown total at a huge offset misbehaved")
	}
}

func TestKnownTotalPagerLinksOnlyListValidPages(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/lg", nil)
	labels := func(p Pager) string {
		var out []string
		for _, l := range p.Links() {
			out = append(out, l.Label)
			if l.Current {
				out[len(out)-1] += "*"
			}
		}
		return strings.Join(out, ",")
	}

	// 10 pages of 10 rows; offset 5000 is far past the end.
	if got, want := labels(newPager(r, 5000, 10, 0, 100, false)), "1,…,8,9,10"; got != want {
		t.Errorf("out-of-range links = %s, want %s", got, want)
	}
	if got, want := labels(newPager(r, 40, 10, 10, 100, false)), "1,…,3,4,5*,6,7,…,10"; got != want {
		t.Errorf("in-range links = %s, want %s", got, want)
	}
}

func TestKnownSinglePageDeepOffsetKeepsDirectFirstLink(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/lg", nil)
	links := newPager(r, 5000, 50, 0, 10, false).Links()
	if len(links) != 1 || links[0].Label != "1" || !strings.Contains(links[0].URL, "offset=0") {
		t.Errorf("links = %+v, want a single direct first-page link", links)
	}
	if got := newPager(r, 0, 50, 10, 10, false).Links(); got != nil {
		t.Errorf("single page at offset 0 listed links: %+v", got)
	}
}
