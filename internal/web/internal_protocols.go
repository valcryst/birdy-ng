package web

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

// internalKind is one entry of the Internal menu.
type internalKind struct {
	Key   string
	Title string
	// Moves heads the column that says what the protocol works on.
	Moves string
	cards func(*birdcfg.ParsedConfig) []infrastructureCard
}

var internalKinds = []internalKind{
	{Key: "kernel", Title: "Kernel", Moves: "Routes", cards: kernelProtocolCards},
	{Key: "device", Title: "Device", Moves: "Interfaces", cards: deviceProtocolCards},
	{Key: "direct", Title: "Direct", Moves: "Routes", cards: directProtocolCards},
}

type internalPage struct {
	Active         string
	ReadOnly       bool
	Flash          string
	Err            string
	Why            string
	DraftView      string
	CanWrite       bool
	Kind           internalKind
	Rows           []internalRow
	PendingCreates []string
	Detail         *internalRow
	Edit           *internalEditor
	// NoDevice warns that BIRD would learn no interfaces.
	NoDevice bool

	source  adaptiveConfig
	pending configmap.Draft
}

// CanAdd is false for a second device protocol, which BIRD rejects.
func (v internalPage) CanAdd() bool {
	return v.CanWrite && (v.Kind.Key != "device" || len(v.Rows) == 0 && len(v.PendingCreates) == 0)
}

type internalRow struct {
	infrastructureCard
	Href string
	Live *protoRow
	// EditHref is empty for a template, which has no form.
	EditHref string
	Pending  string
	Conflict string
}

func (r internalRow) Label() string {
	if r.Name == "" {
		return "unnamed"
	}
	return r.Name
}

func (s *Server) internalPage(kind internalKind) internalPage {
	v := internalPage{Active: "internal/" + kind.Key, ReadOnly: s.readOnly, Kind: kind}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return v
	}
	var live []protoRow
	for _, protocol := range s.poller.Snapshot().Protocols {
		if strings.EqualFold(protocol.Proto, kind.Key) {
			row := protoRowFromSummary(protocol)
			row.Up = row.State == "up"
			live = append(live, row)
		}
	}
	v.Rows = internalRows(kind.Key, kind.cards(source.parsed), live)
	for at := range v.Rows {
		v.Rows[at].Href = fmt.Sprintf("/internal/%s/%d", kind.Key, at+1)
	}
	v.source = source
	if mode, err := s.configMode(); err == nil && mode == store.ConfigModeAdaptive {
		s.loadInternalDraft(&v)
	}
	return v
}

// internalRows pairs the declarations with what BIRD runs. An unnamed one takes
// the name BIRD generates only while both sides agree on every name: files BIRD
// has not loaded yet would otherwise put a state on the wrong protocol.
func internalRows(kind string, cards []infrastructureCard, live []protoRow) []internalRow {
	names := generatedNames(kind, cards)
	if !sameProtocols(cards, names, live) {
		for at, card := range cards {
			names[at] = card.Name
		}
	}
	rows := make([]internalRow, 0, len(cards))
	for at, card := range cards {
		card.Name = names[at]
		row := internalRow{infrastructureCard: card}
		running := slices.IndexFunc(live, func(p protoRow) bool { return p.Name == card.Name })
		if running >= 0 && !card.IsTemplate {
			row.Live = &live[running]
		}
		rows = append(rows, row)
	}
	return rows
}

// generatedNames follows BIRD 3.3.4 cf_default_name: it counts up per protocol
// kind and skips a name that an earlier declaration took.
func generatedNames(kind string, cards []infrastructureCard) []string {
	var names []string
	counter := 0
	for _, card := range cards {
		name := card.Name
		for name == "" {
			counter++
			if next := kind + strconv.Itoa(counter); !slices.Contains(names, next) {
				name = next
			}
		}
		names = append(names, name)
	}
	return names
}

func sameProtocols(cards []infrastructureCard, names []string, live []protoRow) bool {
	var declared, running []string
	for at, card := range cards {
		if !card.IsTemplate {
			declared = append(declared, names[at])
		}
	}
	for _, protocol := range live {
		running = append(running, protocol.Name)
	}
	slices.Sort(declared)
	slices.Sort(running)
	return slices.Equal(declared, running)
}

func requestedInternalKind(w http.ResponseWriter, r *http.Request) (internalKind, bool) {
	at := slices.IndexFunc(internalKinds, func(k internalKind) bool { return k.Key == r.PathValue("kind") })
	if at < 0 {
		http.NotFound(w, r)
		return internalKind{}, false
	}
	return internalKinds[at], true
}

func (s *Server) handleInternalList(w http.ResponseWriter, r *http.Request) {
	if kind, ok := requestedInternalKind(w, r); ok {
		v := s.internalPage(kind)
		v.Flash = s.flashMsg(w, r)
		render(w, s.log, "internal.html", v)
	}
}

func (s *Server) handleInternalDetail(w http.ResponseWriter, r *http.Request) {
	kind, ok := requestedInternalKind(w, r)
	if !ok {
		return
	}
	v := s.internalPage(kind)
	if v.Err == "" {
		at, err := strconv.Atoi(r.PathValue("position"))
		if err != nil || at < 1 || at > len(v.Rows) {
			http.NotFound(w, r)
			return
		}
		v.Detail = &v.Rows[at-1]
	}
	render(w, s.log, "internal.html", v)
}
