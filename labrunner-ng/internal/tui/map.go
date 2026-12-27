package tui

import (
	"image"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

const (
	nodeHeight = 4
	minRowGap  = 3
	maxRowGap  = 8
	minNodeGap = 2
	maxNodeGap = 16
	// Links between routers of one row that are not next to each other pass
	// below it.
	bowHeight = 3

	mapPeriod = 2600 * time.Millisecond
)

type mapNode struct {
	router topology.Router
	rank   int
	order  float64
	rect   image.Rectangle
}

type mapEdge struct {
	from, to int
	kind     string
}

// netMap is a drawing of a topology: providers and route servers above those
// they serve.
type netMap struct {
	nodes []mapNode
	edges []mapEdge
	rows  [][]int
	size  image.Point
}

func newNetMap(topo *topology.Topology, room image.Point) *netMap {
	m := &netMap{}
	index := map[string]int{}
	for i, r := range topo.Routers {
		index[r.Name] = i
		m.nodes = append(m.nodes, mapNode{router: r})
	}
	seen := map[[2]int]bool{}
	for _, l := range topo.Links {
		uppers := slices.Concat(l.Providers, l.RouteServers)
		add := func(a, b string) {
			i, j := index[a], index[b]
			if key := [2]int{min(i, j), max(i, j)}; !seen[key] {
				seen[key] = true
				m.edges = append(m.edges, mapEdge{i, j, l.Type})
			}
		}
		for i, member := range l.Members {
			for _, u := range uppers {
				add(u, member)
			}
			if len(uppers) > 0 {
				continue
			}
			for _, other := range l.Members[i+1:] {
				same := m.nodes[index[member]].router.ASN == m.nodes[index[other]].router.ASN
				if same == (l.Type == topology.LinkIBGP) {
					add(member, other)
				}
			}
		}
	}
	m.rank(topo, index)
	m.sort()
	m.place(room)
	return m
}

func (m *netMap) rank(topo *topology.Topology, index map[string]int) {
	// Networks can sell transit to each other in a circle, the ranks would then
	// grow forever.
	for range m.nodes {
		changed := false
		raise := func(i, rank int) {
			if m.nodes[i].rank < rank {
				m.nodes[i].rank, changed = rank, true
			}
		}
		for _, l := range topo.Links {
			top := 0
			for _, u := range slices.Concat(l.Providers, l.RouteServers) {
				top = max(top, m.nodes[index[u]].rank+1)
			}
			if l.Type == topology.LinkIBGP {
				for _, name := range l.Members {
					top = max(top, m.nodes[index[name]].rank)
				}
			}
			for _, name := range l.Members {
				raise(index[name], top)
			}
		}
		if !changed {
			break
		}
	}
	byRank := map[int][]int{}
	for i, n := range m.nodes {
		byRank[n.rank] = append(byRank[n.rank], i)
	}
	for _, rank := range slices.Sorted(maps.Keys(byRank)) {
		row := byRank[rank]
		for _, i := range row {
			m.nodes[i].rank = len(m.rows)
		}
		m.rows = append(m.rows, row)
	}
}

// sort puts neighbors above each other to avoid crossing lines. Routers of one
// AS stay together.
func (m *netMap) sort() {
	number := func(row []int) {
		for pos, i := range row {
			m.nodes[i].order = (float64(pos) + 0.5) / float64(len(row))
		}
	}
	for _, row := range m.rows {
		number(row)
	}
	for range 6 {
		for _, row := range m.rows {
			want := map[int]float64{}
			sum, count := map[uint32]float64{}, map[uint32]float64{}
			for _, i := range row {
				total, n := 0.0, 0.0
				for _, e := range m.edges {
					if e.from != i && e.to != i {
						continue
					}
					total += m.nodes[e.from+e.to-i].order
					n++
				}
				want[i] = m.nodes[i].order
				if n > 0 {
					want[i] = total / n
				}
				asn := m.nodes[i].router.ASN
				sum[asn], count[asn] = sum[asn]+want[i], count[asn]+1
			}
			slices.SortStableFunc(row, func(i, j int) int {
				a, b := m.nodes[i].router.ASN, m.nodes[j].router.ASN
				switch x, y := sum[a]/count[a], sum[b]/count[b]; {
				case a == b:
					return compare(want[i], want[j])
				case x == y:
					return compare(float64(a), float64(b))
				default:
					return compare(x, y)
				}
			})
			number(row)
		}
	}
}

func compare(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (n mapNode) facts() string {
	s := itoa(n.router.Prefixes()) + " pfx"
	if n.router.Feed != 0 {
		s = "real routes"
	}
	if n.router.ROV {
		s = "ROV " + s
	}
	if n.router.Writable {
		s += " ✎"
	}
	return s
}

func asText(asn uint32) string { return "AS" + strconv.FormatUint(uint64(asn), 10) }

func (m *netMap) place(room image.Point) {
	bows := false
	for _, e := range m.edges {
		bows = bows || m.bowed(e)
	}
	below := 0
	if bows {
		below = bowHeight
	}
	rowGap := minRowGap
	if n := len(m.rows); n > 1 {
		rowGap = min(max((room.Y-below-n*nodeHeight)/(n-1), minRowGap), maxRowGap)
	}
	if bows {
		rowGap = max(rowGap, bowHeight+1)
	}
	widths := make([]int, len(m.rows))
	gaps := make([]int, len(m.rows))
	for r, row := range m.rows {
		sum := 0
		for _, i := range row {
			sum += m.nodes[i].width()
		}
		gaps[r] = min(max((room.X-sum)/(len(row)+1), minNodeGap), maxNodeGap)
		widths[r] = sum + gaps[r]*(len(row)-1)
		m.size.X = max(m.size.X, widths[r])
	}
	m.size.Y = len(m.rows)*(nodeHeight+rowGap) - rowGap + below
	// A map smaller than the room is centered, a larger one can be dragged.
	origin := image.Pt(max((room.X-m.size.X)/2, 0), max((room.Y-m.size.Y)/2, 0))
	for r, row := range m.rows {
		x, y := origin.X+(m.size.X-widths[r])/2, origin.Y+r*(nodeHeight+rowGap)
		for _, i := range row {
			w := m.nodes[i].width()
			m.nodes[i].rect = image.Rect(x, y, x+w, y+nodeHeight)
			x += w + gaps[r]
		}
	}
	m.size = m.size.Add(origin)
}

func (n mapNode) width() int {
	return max(ansi.StringWidth(n.router.Name)+6, len(asText(n.router.ASN))+6, ansi.StringWidth(n.facts())+4)
}

func (m *netMap) bowed(e mapEdge) bool {
	if m.nodes[e.from].rank != m.nodes[e.to].rank {
		return false
	}
	row := m.rows[m.nodes[e.from].rank]
	d := slices.Index(row, e.from) - slices.Index(row, e.to)
	return d != 1 && d != -1
}

func (m *netMap) at(p image.Point) int {
	return slices.IndexFunc(m.nodes, func(n mapNode) bool { return p.In(n.rect) })
}

type vec struct{ x, y float64 }

// curve returns the control points of an edge in cells.
func (m *netMap) curve(e mapEdge) [4]vec {
	a, b := m.nodes[e.from].rect, m.nodes[e.to].rect
	if a.Min.Y > b.Min.Y || a.Min.Y == b.Min.Y && a.Min.X > b.Min.X {
		a, b = b, a
	}
	middle := func(r image.Rectangle) float64 { return float64(r.Min.X+r.Max.X) / 2 }
	switch {
	case a.Min.Y != b.Min.Y:
		p, q := vec{middle(a), float64(a.Max.Y)}, vec{middle(b), float64(b.Min.Y)}
		bend := (q.y - p.y) / 2
		return [4]vec{p, {p.x, p.y + bend}, {q.x, q.y - bend}, q}
	case m.bowed(e):
		p, q := vec{middle(a), float64(a.Max.Y)}, vec{middle(b), float64(b.Max.Y)}
		depth := float64(bowHeight) * 4 / 3
		return [4]vec{p, {p.x, p.y + depth}, {q.x, q.y + depth}, q}
	}
	// Away from the border between two dots, where rounding would make it jump.
	y := float64(a.Min.Y) + nodeHeight/2 + 0.1
	p, q := vec{float64(a.Max.X), y}, vec{float64(b.Min.X), y}
	return [4]vec{p, {p.x + (q.x-p.x)/3, y}, {q.x - (q.x-p.x)/3, y}, q}
}

func bezier(c [4]vec, t float64) vec {
	u := 1 - t
	w := [4]float64{u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t}
	var p vec
	for i := range c {
		p.x += w[i] * c[i].x
		p.y += w[i] * c[i].y
	}
	return p
}

type linkState int

const (
	linkUnknown linkState = iota
	linkUp
	// linkPartial has sessions that work and others that do not.
	linkPartial
	linkDown
)

// linkStates sums up all sessions between the ends of each edge.
func (m *netMap) linkStates(sessions []topology.Session) []linkState {
	states := make([]linkState, len(m.edges))
	for i, e := range m.edges {
		a, b := m.nodes[e.from].router.Name, m.nodes[e.to].router.Name
		up, down := false, false
		for _, s := range sessions {
			if s.A == a && s.B == b || s.A == b && s.B == a {
				up, down = up || s.Up(), down || s.Down()
			}
		}
		switch {
		case up && down:
			states[i] = linkPartial
		case up:
			states[i] = linkUp
		case down:
			states[i] = linkDown
		}
	}
	return states
}

// mapPicture draws one frame of a map.
type mapPicture struct {
	m        *netMap
	th       *theme
	offset   image.Point
	selected int
	hovered  int
	// up tells for each router whether its container runs, nil draws a plan
	// without any state.
	up []bool
	// links is the BGP state per edge.
	links []linkState
	phase float64
	// still shows the state without moving dots: working links step back, so
	// that one with trouble stands out.
	still bool
}

type inkCell struct {
	dots  rune
	color color.Color
	light float64
	head  bool
}

// brailleDots are the bits of a braille character by column and row.
var brailleDots = [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}

func blend(a, b color.Color, t float64) color.Color {
	t = min(max(t, 0), 1)
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	mix := func(x, y uint32) uint8 { return uint8((float64(x)*(1-t) + float64(y)*t) / 257) }
	return color.RGBA{mix(ar, br), mix(ag, bg), mix(ab, bb), 255}
}

func (p *mapPicture) focus() int {
	if p.hovered >= 0 {
		return p.hovered
	}
	return p.selected
}

func (p *mapPicture) Draw(scr uv.Screen, area uv.Rectangle) {
	ink := map[image.Point]inkCell{}
	focus := p.focus()
	for i, e := range p.m.edges {
		p.trace(ink, i, e)
	}
	put := func(at image.Point, content string, style uv.Style) {
		if at = at.Sub(p.offset).Add(area.Min); at.In(area) {
			scr.SetCell(at.X, at.Y, &uv.Cell{Content: content, Width: 1, Style: style})
		}
	}
	white := p.th.text.GetForeground()
	for at, c := range ink {
		content := string(0x2800 + c.dots)
		if c.head {
			content = "•"
		}
		put(at, content, uv.Style{Fg: blend(c.color, white, c.light)})
	}
	for i := range p.m.nodes {
		p.node(put, i, focus)
	}
}

func (p *mapPicture) trace(ink map[image.Point]inkCell, i int, e mapEdge) {
	live, state := p.up == nil || p.up[e.from] && p.up[e.to], linkUnknown
	if p.links != nil {
		state = p.links[i]
	}
	base := p.th.links[e.kind]
	if state == linkDown {
		base = p.th.badColor
	}
	switch {
	case !live:
		base = blend(base, p.th.background, 0.7)
	case p.hovered >= 0 && e.from != p.hovered && e.to != p.hovered:
		base = blend(base, p.th.background, 0.55)
	case p.still && p.hovered < 0 && state == linkUp:
		base = blend(base, p.th.background, 0.4)
	case p.still && state == linkUnknown:
		base = blend(base, p.th.background, 0.7)
	}
	c := p.m.curve(e)
	length := math.Abs(c[3].x-c[0].x) + 2*math.Abs(c[3].y-c[0].y) + 8
	steps := int(length * 4)
	// Every link gets its own rhythm, all of them in step would look like
	// blinking.
	offset := math.Mod(float64(i)*0.37, 1)
	tail := 10 / length
	for s := range steps + 1 {
		t := float64(s) / float64(steps)
		if (!live || state == linkDown || state == linkPartial) && s%8 >= 4 {
			continue
		}
		light, head := 0.0, false
		if live && !p.still && (state == linkUp || state == linkPartial) {
			for _, way := range []float64{t, 1 - t} {
				behind := math.Mod(p.phase+offset-way+2, 1)
				light = max(light, 0.85*(1-behind/tail))
				head = head || behind < 0.75/float64(steps)*4
			}
		}
		v := bezier(c, t)
		x, y := int(math.Floor(v.x*2)), int(math.Floor(v.y*4))
		at := image.Pt(x>>1, y>>2)
		cell := ink[at]
		cell.dots |= brailleDots[x&1][y&3]
		if cell.color == nil || light > cell.light {
			cell.color, cell.light = base, light
		}
		cell.head = cell.head || head
		ink[at] = cell
	}
}

func (p *mapPicture) node(put func(image.Point, string, uv.Style), i, focus int) {
	n := p.m.nodes[i]
	up := p.up == nil || p.up[i]
	border := p.th.service(asText(n.router.ASN)).GetForeground()
	text, muted := p.th.text.GetForeground(), p.th.muted.GetForeground()
	var fill color.Color
	if !up {
		border, text = p.th.line, p.th.faint.GetForeground()
	}
	if i == focus {
		fill = p.th.selected.GetBackground()
	}
	line := uv.Style{Fg: border, Bg: fill}
	corners, bar := [4]string{"╭", "╮", "╰", "╯"}, [2]string{"─", "│"}
	if i == p.selected {
		line.Fg = p.th.lineFocus
		corners, bar = [4]string{"┏", "┓", "┗", "┛"}, [2]string{"━", "┃"}
	}
	r := n.rect
	for x := r.Min.X; x < r.Max.X; x++ {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			put(image.Pt(x, y), " ", uv.Style{Bg: fill})
		}
		put(image.Pt(x, r.Min.Y), bar[0], line)
		put(image.Pt(x, r.Max.Y-1), bar[0], line)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		put(image.Pt(r.Min.X, y), bar[1], line)
		put(image.Pt(r.Max.X-1, y), bar[1], line)
	}
	put(r.Min, corners[0], line)
	put(image.Pt(r.Max.X-1, r.Min.Y), corners[1], line)
	put(image.Pt(r.Min.X, r.Max.Y-1), corners[2], line)
	put(image.Pt(r.Max.X-1, r.Max.Y-1), corners[3], line)
	write := func(x, y int, s string, style uv.Style) {
		for _, c := range s {
			put(image.Pt(x, y), string(c), style)
			x++
		}
	}
	write(r.Min.X+2, r.Min.Y, " "+n.router.Name+" ", uv.Style{Fg: text, Bg: fill, Attrs: uv.AttrBold})
	x := r.Min.X + 2
	if p.up != nil {
		mark, c := "●", p.th.ok.GetForeground()
		if !up {
			mark, c = "○", p.th.faint.GetForeground()
		}
		write(x, r.Min.Y+1, mark, uv.Style{Fg: c, Bg: fill})
		x += 2
	}
	write(x, r.Min.Y+1, asText(n.router.ASN), uv.Style{Fg: border, Bg: fill})
	write(r.Min.X+2, r.Min.Y+2, n.facts(), uv.Style{Fg: muted, Bg: fill})
}

// mapView is the state of the map in the Topology tab.
type mapView struct {
	list    bool // show the text version instead
	wide    bool // leave out the router details beside the map
	net     *netMap
	room    image.Point
	offset  image.Point
	cursor  int // position in reading order
	hovered int

	grabbing bool
	grabbed  image.Point
	// dragged outlives the drag: releasing the button is also a click.
	dragged bool
}

// renewed starts a map with the display choices of the last one.
func (v mapView) renewed() mapView { return mapView{list: v.list, wide: v.wide, hovered: -1} }

func (a *app) mapVisible() bool {
	if a.topo.topo == nil || a.topo.lab != a.selected {
		return false
	}
	if a.inDetail {
		return a.tab == tabTopology && !a.topo.list
	}
	return a.overviewShown() && a.topo.preview
}

// router returns the index of the selected router.
func (v *mapView) router() int {
	at := v.cursor
	for _, row := range v.net.rows {
		if at < len(row) {
			return row[at]
		}
		at -= len(row)
	}
	return -1
}

// focusedRouter is the one under the pointer, or else the selected one.
func (v *mapView) focusedRouter() int {
	if v.hovered >= 0 {
		return v.hovered
	}
	return v.router()
}

func (v *mapView) selectRouter(i int) {
	at := 0
	for _, row := range v.net.rows {
		if j := slices.Index(row, i); j >= 0 {
			v.cursor = at + j
			return
		}
		at += len(row)
	}
}

func (v *mapView) move(n int) {
	if v.net == nil {
		return
	}
	v.cursor = min(max(v.cursor+n, 0), len(v.net.nodes)-1)
	r := v.net.nodes[v.router()].rect
	v.offset.X = min(max(v.offset.X, r.Max.X-v.room.X), r.Min.X)
	v.offset.Y = min(max(v.offset.Y, r.Max.Y-v.room.Y), r.Min.Y)
	v.pan(image.Point{})
}

func (v *mapView) pan(by image.Point) {
	v.offset = v.offset.Add(by)
	v.offset.X = min(max(v.offset.X, 0), max(v.net.size.X-v.room.X, 0))
	v.offset.Y = min(max(v.offset.Y, 0), max(v.net.size.Y-v.room.Y, 0))
}

func (a *app) mapNode(st *labStatus, w, h int) bloom.Child {
	v := &a.topo.mapView
	if room := image.Pt(w, h); v.net == nil || v.room != room {
		v.net, v.room = newNetMap(a.topo.topo, room), room
		v.move(0)
	}
	up := make([]bool, len(v.net.nodes))
	if st != nil {
		for i, n := range v.net.nodes {
			for _, c := range st.Containers {
				up[i] = up[i] || c.Service == n.router.Name && c.State == "running"
			}
		}
	}
	var links []linkState
	if live := a.live[a.selected]; live != nil {
		links = v.net.linkStates(live.Sessions)
	}
	picture := &mapPicture{m: v.net, th: a.th, offset: v.offset, selected: v.router(), hovered: v.hovered, up: up, links: links, phase: a.fx.phase(mapPeriod), still: !a.inDetail}
	hit := func(e on.Event) int { return v.net.at(image.Pt(e.X, e.Y).Add(v.offset)) }
	return bloom.Drawable(picture).On(
		on.Mouse(func(e on.Event) tea.Cmd { v.hovered = hit(e); return nil }),
		on.Hover(func(over bool) tea.Cmd {
			if !over {
				v.hovered = -1
			}
			return nil
		}),
		on.Drag(func(e on.Event) tea.Cmd {
			if !v.grabbing {
				v.grabbing, v.dragged, v.grabbed = true, false, v.offset
			}
			v.grabbing = !e.Done
			if e.Screen != e.Start || v.dragged {
				v.dragged = true
				v.offset = v.grabbed
				v.pan(e.Start.Sub(e.Screen))
			}
			return nil
		}),
		on.ClickAt(func(e on.Event) tea.Cmd {
			i := hit(e)
			if v.dragged || i < 0 {
				return nil
			}
			again := a.inDetail && v.router() == i
			a.setTab(tabTopology)
			v.selectRouter(i)
			if again {
				a.routerMenu(e.Screen)
			}
			return nil
		}),
		on.RightClickAt(func(e on.Event) tea.Cmd {
			if i := hit(e); i >= 0 {
				a.setTab(tabTopology)
				v.selectRouter(i)
				a.routerMenu(e.Screen)
			}
			return nil
		}),
	)
}

// plan draws a topology without state, for the editor.
func (a *app) plan(topo *topology.Topology, selected string, w, h int) string {
	m := newNetMap(topo, image.Pt(w, h))
	at := slices.IndexFunc(m.nodes, func(n mapNode) bool { return n.router.Name == selected })
	picture := &mapPicture{m: m, th: a.th, selected: at, hovered: -1}
	if at >= 0 {
		v := mapView{net: m, room: image.Pt(w, h)}
		v.selectRouter(at)
		v.move(0)
		picture.offset = v.offset
	}
	return bloom.Render(w, h, bloom.Drawable(picture))
}
