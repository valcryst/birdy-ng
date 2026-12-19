package web

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

const (
	defaultPageSize = 50
	maxPageSize     = 500
)

// parsePageParams reads "offset"/"limit" query params shared by every
// paginated route listing (peer detail tabs, looking glass).
func parsePageParams(r *http.Request) (offset, limit int) {
	return parsePageParamsNamed(r, "offset")
}

// parsePageParamsNamed is parsePageParams for a table that cannot own the plain
// "offset" — the policies page shows imports and exports side by side, and paging
// one must not move the other.
func parsePageParamsNamed(r *http.Request, param string) (offset, limit int) {
	offset, _ = strconv.Atoi(r.URL.Query().Get(param))
	if offset < 0 {
		offset = 0
	}
	limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > maxPageSize {
		limit = defaultPageSize
	}
	return offset, limit
}

// Pager is the paging state of one table, and the links to move through it. Every
// table in birdy renders it through the same "pager" template, so they cannot
// drift into having different controls.
//
// Two kinds of table use it. A database listing knows its Total, so the pager can
// number every page and jump to the last. A route listing streamed from BIRD does
// not — birdy deliberately never counts a 2.6M-route table to draw a pager — so
// Total is TotalUnknown and it offers the pages it can prove exist, plus Next.
type Pager struct {
	Offset  int
	Limit   int
	Shown   int // rows on this page
	Total   int // TotalUnknown when the total cannot be counted cheaply
	HasMore bool

	// rangeSummary keeps Summary at the row range a known total would otherwise
	// extend with "of N".
	rangeSummary bool

	path  string
	param string // the query parameter carrying this table's offset
	query url.Values
}

// TotalUnknown marks a page count birdy will not pay to compute.
const TotalUnknown = -1

// PageLink is one control in the pager: a numbered page, or an ellipsis standing
// in for the pages it would be useless to list.
type PageLink struct {
	Label    string
	URL      string
	Current  bool
	Ellipsis bool
}

// newPager builds the pager for a request. Every query parameter except offset is
// carried into the links, so paging never loses the looking-glass target, the
// active tab, or a filter.
func newPager(r *http.Request, offset, limit, shown, total int, hasMore bool) Pager {
	return newPagerNamed(r, "offset", offset, limit, shown, total, hasMore)
}

func newPagerNamed(r *http.Request, param string, offset, limit, shown, total int, hasMore bool) Pager {
	q := url.Values{}
	for k, vs := range r.URL.Query() {
		if k == param {
			continue // this table's own offset is rewritten per link
		}
		q[k] = vs
	}
	return Pager{
		Offset: offset, Limit: limit, Shown: shown, Total: total, HasMore: hasMore,
		path: r.URL.Path, param: param, query: q,
	}
}

// pagerFor is newPager for an in-memory listing: it takes the full slice length as
// the total and works out what is on this page.
func pagerFor(r *http.Request, offset, limit, shown, total int) Pager {
	return newPager(r, offset, limit, shown, total, shown < total-offset)
}

// pagerForNamed is pagerFor on a page with more than one paginated table.
func pagerForNamed(r *http.Request, param string, offset, limit, shown, total int) Pager {
	return newPagerNamed(r, param, offset, limit, shown, total, shown < total-offset)
}

// pageSlice cuts one page out of a list already held in memory. Small tables — the
// library, peers, policies — are read whole and paged here rather than in SQL: the
// query is cheap, and a COUNT plus a LIMIT/OFFSET for twenty rows is not worth the
// round trips.
func pageSlice[T any](items []T, offset, limit int) []T {
	if offset >= len(items) {
		return nil
	}
	end := min(offset+limit, len(items))
	return items[offset:end]
}

// pageModelRows pages a model list here rather than at the target, so a remote
// list pages exactly like a local one.
func pageModelRows[T any](r *http.Request, rows []T, pager *Pager) []T {
	return pageModelRowsNamed(r, "offset", rows, pager)
}

// pageModelRowsNamed pages one table of a page that has several, each owning its
// own offset parameter.
func pageModelRowsNamed[T any](r *http.Request, param string, rows []T, pager *Pager) []T {
	offset, limit := parsePageParamsNamed(r, param)
	page := pageSlice(rows, offset, limit)
	*pager = pagerForNamed(r, param, offset, limit, len(page), len(rows))
	return page
}

// pageModelRowsRecovering is pageModelRowsNamed for a table whose rows a staged
// change can remove: an offset behind the last row, from a link or tab that went
// stale, shows the last page instead of an empty table.
func pageModelRowsRecovering[T any](r *http.Request, param string, rows []T, pager *Pager) []T {
	offset, limit := parsePageParamsNamed(r, param)
	if offset >= len(rows) && offset > 0 {
		offset = max(len(rows)-1, 0) / limit * limit
	}
	page := pageSlice(rows, offset, limit)
	*pager = pagerForNamed(r, param, offset, limit, len(page), len(rows))
	return page
}

// Show reports whether the pager is worth drawing at all. A table that fits on one
// page gets no controls — pagination you cannot use is furniture.
func (p Pager) Show() bool {
	return p.Offset > 0 || p.HasMore || (p.Total > 0 && p.Total > p.Limit)
}

func (p Pager) TotalKnown() bool { return p.Total != TotalUnknown }

// FirstRow / LastRow are 1-based and inclusive; zero on an empty page. Templates
// cannot do arithmetic, so it happens here. Saturating, because the offset is
// user input.
func (p Pager) FirstRow() int {
	if p.Shown == 0 {
		return 0
	}
	return saturatingAdd(p.Offset, 1)
}

func (p Pager) LastRow() int {
	if p.Shown == 0 {
		return 0
	}
	return saturatingAdd(p.Offset, p.Shown)
}

func saturatingAdd(a, b int) int {
	if a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

// pageIndex is the 0-based page. Links work on it rather than Page so that the
// last representable page can still be addressed without wrapping.
func (p Pager) pageIndex() int {
	if p.Limit <= 0 {
		return 0
	}
	return p.Offset / p.Limit
}

// TotalPages is 0 when the total is unknown.
func (p Pager) TotalPages() int {
	if !p.TotalKnown() || p.Limit <= 0 {
		return 0
	}
	pages := p.Total / p.Limit
	if p.Total%p.Limit > 0 {
		pages++
	}
	return max(1, pages)
}

func (p Pager) link(index int) string {
	q := url.Values{}
	for k, vs := range p.query {
		q[k] = vs
	}
	param := p.param
	if param == "" {
		param = "offset"
	}
	q.Set(param, strconv.Itoa(index*p.Limit))
	q.Set("limit", strconv.Itoa(p.Limit))
	return p.path + "?" + q.Encode()
}

// PrevLink / NextLink are empty when there is nowhere to go, so the template can
// simply test them.
func (p Pager) PrevLink() string {
	if p.pageIndex() == 0 {
		return ""
	}
	return p.link(p.pageIndex() - 1)
}

func (p Pager) NextLink() string {
	idx := p.pageIndex()
	if !p.HasMore || p.Limit <= 0 || idx == math.MaxInt || idx+1 > math.MaxInt/p.Limit {
		return ""
	}
	return p.link(idx + 1)
}

// pagerWindow is how many numbered pages sit either side of the current one before
// an ellipsis takes over.
const pagerWindow = 2

// Links is the numbered page selector: first page, a window around the current
// one, the last page, and ellipses for the gaps. Jumping straight to a page is the
// thing prev/next cannot do, and the reason this exists.
//
// When the total is unknown the end is unknowable, so only pages already behind
// the current one are listed, and the current one reads "Page N" instead of a bare
// number that would imply a count. The first page stays a direct link so a deep or
// out-of-range page is never a dead end; Next covers the page ahead.
//
// Only the wanted pages are visited, never the range up to the last page: a
// remote total is untrusted and can be arbitrarily large.
func (p Pager) Links() []PageLink {
	cur := p.pageIndex()
	known := p.TotalKnown()
	// anchor is the page the window centres on: an offset past a known total
	// falls back to the last page so no link points at a page that does not exist.
	anchor := cur
	last := 0
	if known {
		last = p.TotalPages() - 1
		if last <= 0 && cur == 0 {
			return nil
		}
		anchor = min(cur, last)
	}
	wanted := []int{0, anchor}
	for i := 1; i <= pagerWindow; i++ {
		if anchor-i >= 0 {
			wanted = append(wanted, anchor-i)
		}
	}
	if known {
		wanted = append(wanted, last)
		for i := 1; i <= pagerWindow; i++ {
			if anchor <= last-i {
				wanted = append(wanted, anchor+i)
			}
		}
	}
	slices.Sort(wanted)
	wanted = slices.Compact(wanted)

	var out []PageLink
	for i, n := range wanted {
		if i > 0 && n != wanted[i-1]+1 {
			out = append(out, PageLink{Ellipsis: true, Label: "…"})
		}
		label := strconv.FormatUint(uint64(n)+1, 10)
		if n == cur && !known {
			label = "Page " + label
		}
		out = append(out, PageLink{Label: label, URL: p.link(n), Current: n == cur})
	}
	return out
}

// Summary is the "rows 51–100 of 240" line. With an unknown total it says what it
// knows and no more.
func (p Pager) Summary() string {
	if p.Shown == 0 {
		return "no rows"
	}
	if p.TotalKnown() && !p.rangeSummary {
		return fmt.Sprintf("rows %d–%d of %s", p.FirstRow(), p.LastRow(), comma(p.Total))
	}
	if p.HasMore {
		return fmt.Sprintf("rows %d–%d · more available", p.FirstRow(), p.LastRow())
	}
	return fmt.Sprintf("rows %d–%d", p.FirstRow(), p.LastRow())
}
