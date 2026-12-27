package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/internal/store"
)

// Route-count history is drawn as an inline SVG sparkline — no charting library,
// no Grafana, in keeping with "one router, done well". The poller records a
// point per session on a slow cadence; these helpers turn a series into a line.

const (
	// The dashboard grid shows a short, downsampled trend; the peer-detail page a
	// longer one. Points are capped so a session on a 60s sample cadence does not
	// ship thousands of numbers to the browser or a needle-thin line.
	dashboardHistoryWindow = 6 * time.Hour
	dashboardHistoryPoints = 32
	peerHistoryWindow      = 24 * time.Hour
	peerHistoryPoints      = 80
	// dashboardHistoryTTL bounds how often the dashboard trend series is
	// recomputed. Samples land about once a minute, so a 30s cache serves every
	// 5s dashboard poll from memory without the series ever looking stale.
	dashboardHistoryTTL = 30 * time.Second
)

// Point is one sample: a route count at a moment. The time used to be dropped on
// the way to the chart, which made the line unreadable — you could see that
// something halved, but not when, and "when" is the whole question when a session
// starts leaking.
type Point struct {
	// Ts is milliseconds since the epoch: what a browser's Date wants, and what
	// keeps the JSON small.
	Ts int64 `json:"t"`
	V  int   `json:"v"`
}

// Series is a route-count history, oldest point first.
type Series []Point

// values is the plain numbers, for scaling the line.
func (s Series) values() []int {
	out := make([]int, len(s))
	for i, p := range s {
		out[i] = p.V
	}
	return out
}

// The hover script reads the same samples as the SVG so it can label the plotted points.
func sparklineHTML(s Series, w, h int) template.HTML {
	if len(s) < 2 {
		return template.HTML(`<span class="spark-empty text-muted">&mdash;</span>`)
	}
	vals := s.values()
	lo, hi := slices.Min(vals), slices.Max(vals)
	const pad = 2.0
	fw, fh := float64(w), float64(h)
	start := s[0].Ts
	duration := float64(max(1, s[len(s)-1].Ts-start))

	var line, area strings.Builder
	for _, run := range s.runs() {
		for i, p := range run {
			x := pad + float64(p.Ts-start)/duration*(fw-2*pad)
			y := fh / 2
			if hi != lo {
				y = fh - pad - float64(p.V-lo)/float64(hi-lo)*(fh-2*pad)
			}
			if i == 0 {
				// The extra zero-length segment makes a lone sample show as a dot.
				fmt.Fprintf(&line, "M%.1f,%.1fh0", x, y)
				fmt.Fprintf(&area, "M%.1f,%d", x, h)
			}
			fmt.Fprintf(&line, "L%.1f,%.1f", x, y)
			fmt.Fprintf(&area, "L%.1f,%.1f", x, y)
			if i == len(run)-1 {
				fmt.Fprintf(&area, "L%.1f,%dZ", x, h)
			}
		}
	}

	// Point holds only integers, so Marshal cannot fail here.
	data, _ := json.Marshal(s)
	svg := fmt.Sprintf(
		`<svg class="sparkline" viewBox="0 0 %d %d" preserveAspectRatio="none" role="img" aria-label="route-count history"`+
			` data-spark="%s" data-spark-w="%d" data-spark-h="%d" data-spark-pad="%d">`+
			`<path class="spark-area" d="%s"/><path class="spark-line" d="%s"/></svg>`,
		w, h, template.HTMLEscapeString(string(data)), w, h, int(pad), area.String(), line.String())
	return template.HTML(svg)
}

// Autoscaling makes small and large drops look alike without a range label.
func seriesRange(s Series) string {
	if len(s) < 2 {
		return ""
	}
	vals := s.values()
	lo, hi := slices.Min(vals), slices.Max(vals)
	if lo == hi {
		return "steady at " + commaVal(lo)
	}
	return commaVal(lo) + " to " + commaVal(hi)
}

// Downsampling alone can double the spacing, so only longer gaps suggest an outage.
func (s Series) runs() []Series {
	steps := make([]int64, 0, len(s)-1)
	for i := 1; i < len(s); i++ {
		steps = append(steps, s[i].Ts-s[i-1].Ts)
	}
	slices.Sort(steps)
	limit := steps[len(steps)/2] * 5 / 2

	var out []Series
	from := 0
	for i := 1; i < len(s); i++ {
		if s[i].Ts-s[i-1].Ts > limit {
			out = append(out, s[from:i])
			from = i
		}
	}
	return append(out, s[from:])
}

// downsample picks at most max evenly spaced points from a series, always keeping
// the first and last, so a long history still reads as one trend line.
func downsample(s Series, max int) Series {
	if max < 2 || len(s) <= max {
		return s
	}
	out := make(Series, max)
	for i := range out {
		out[i] = s[i*(len(s)-1)/(max-1)]
	}
	return out
}

// seriesByProtocol groups samples into a per-protocol imported-route series,
// oldest first, downsampled to at most points. Samples must arrive in time
// order (the store returns them that way).
func seriesByProtocol(samples []store.Sample, points int) map[string]Series {
	raw := map[string]Series{}
	for _, sm := range samples {
		raw[sm.Protocol] = append(raw[sm.Protocol], Point{Ts: sm.Ts.UnixMilli(), V: sm.Imported})
	}
	out := make(map[string]Series, len(raw))
	for name, s := range raw {
		out[name] = downsample(s, points)
	}
	return out
}

// All samples from one poll share a timestamp; down sessions do not emit samples.
func importTotal(samples []store.Sample, points int) Series {
	var total Series
	for _, sm := range samples {
		ts := sm.Ts.UnixMilli()
		if n := len(total); n == 0 || total[n-1].Ts != ts {
			total = append(total, Point{Ts: ts})
		}
		total[len(total)-1].V += sm.Imported
	}
	return downsample(total, points)
}
