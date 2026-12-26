package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
	"github.com/valcryst/birdy-ng/internal/store"
)

// adaptiveConfigMode reports whether this request runs in adaptive mode, where
// the operator's files are the source of truth. It writes its own response and
// returns ok=false when the mode cannot be read: falling back to native would
// render a page whose edits the next apply overwrites.
func (s *Server) adaptiveConfigMode(w http.ResponseWriter) (adaptive, ok bool) {
	mode, err := s.configMode()
	if err != nil {
		s.serverError(w, "read the config mode", err)
		return false, false
	}
	return mode == store.ConfigModeAdaptive, true
}

type adaptivePeersView struct {
	Active   string
	ReadOnly bool
	Flash    string
	// Err stops the table: a config that cannot be parsed has no peers to show.
	Err       string
	Ownership string
	CanEdit   bool
	Polled    bool
	Peers     []adaptivePeerRow
	Draft     *adaptiveDraftStatus
	DraftErr  string
	DraftView string
}

// Adaptive switches peers.html off the model table. Adaptive mode keeps no model
// rows, so the native table would be empty.
func (v adaptivePeersView) Adaptive() bool { return true }

// adaptivePeerRow is one block in the overview. A cell whose value the files do not
// settle stays empty and carries the reason, so the table never shows a token or a
// zero it cannot stand behind.
type adaptivePeerRow struct {
	Name         string
	AFI          []string
	AFINote      string
	Neighbor     string
	NeighborNote string
	RemoteAS     string
	RemoteASNote string
	Live         protoRow
	LiveHref     string
	ConfigHref   string
	PendingEdit  bool
	// PendingRemoval marks a block the draft stages for removal; the files still declare it.
	PendingRemoval bool
	// SessionSwitchable offers a run-time switch for a session the last poll read
	// under this exact name; SessionEnabled picks which direction it offers.
	SessionSwitchable bool
	// SessionEnabled is BIRD's administrative answer, not the block's: a run-time
	// switch leaves the files untouched. A protocol it will not start rests at "down";
	// one it runs reads "start" until the session establishes.
	SessionEnabled bool
}

type adaptiveConstruct struct {
	Text   string
	Reason string
	Origin string
	Where  string
}

type adaptiveDraftStatus struct {
	Revision int64
	// Pending is false once an apply wrote the draft: it then waits for a confirm
	// or a rollback, and a save would replace the files that apply wrote.
	Pending bool
	// Stale marks a draft authored against other files than the ones on disk, so
	// an apply refuses it.
	Stale bool
	// ViewToken is what a form posts back to name the draft and files it was
	// rendered from; it is set even when no draft exists.
	ViewToken string
}

func (s *Server) handleAdaptivePeersList(w http.ResponseWriter, r *http.Request) {
	v := adaptivePeersView{Active: "peers/all", ReadOnly: s.readOnly, Flash: s.flashMsg(w, r)}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		render(w, s.log, "peers.html", v)
		return
	}
	state := adaptiveAuthorship(source)
	v.Ownership = state.String()
	status, staged, ok, err := s.adaptiveStoredDraft(source)
	switch {
	case err != nil:
		v.DraftErr = err.Error()
	case ok:
		v.Draft = &status
	}
	v.CanEdit = err == nil && !v.ReadOnly && adaptiveObjectRefusal(v.Draft) == ""
	v.DraftView = status.ViewToken
	live, polled := s.adaptiveLiveSessions()
	v.Polled = polled
	for _, peer := range configmap.ProjectConfig(source.parsed).Peers {
		row := adaptivePeerRowOf(peer)
		if polled {
			row.Live = live[peer.Name]
			if row.Live.Name != "" {
				row.LiveHref = adaptiveSessionHref(peer.Name)
				// The link exists exactly where the session can be addressed by name.
				row.SessionSwitchable = row.LiveHref != ""
				row.SessionEnabled = row.Live.State != "down"
			}
		}
		if change, changed := staged[peer.Name]; changed {
			row.PendingEdit = true
			row.PendingRemoval = change.Kind == configmap.ChangeDelete
		}
		v.Peers = append(v.Peers, row)
	}
	render(w, s.log, "peers.html", v)
}

type adaptivePeerFormView struct {
	Active   string
	ReadOnly bool
	Flash    string
	Name     string

	// SetName is the name in the edit field: the staged rename, or the name the
	// files declare. Name stays the block the page addresses.
	SetName string

	Where            string
	Template         string
	TemplateChoices  []string
	ChannelToggles   []adaptiveChannelToggle
	Neighbor         string
	NeighborOrigin   string
	NeighborWhere    string
	NeighborEditable bool

	RemoteAS         string
	RemoteASOrigin   string
	RemoteASWhere    string
	RemoteASEditable bool

	SourceAddress         string
	SourceAddressOrigin   string
	SourceAddressWhere    string
	SourceAddressEditable bool

	// LocalAS is read-only: the updater refuses a local AS, so the form shows the
	// statement the block or its template carries.
	LocalAS       string
	LocalASOrigin string
	LocalASWhere  string

	Multihop          string
	MultihopOrigin    string
	MultihopInherited string
	MultihopWhere     string
	MultihopEditable  bool
	Switches          []adaptivePeerSwitch
	// Session is the role and timer part of the form: the value each control shows and
	// where that value stands.
	Session             adaptivePeerSessionForm
	ChannelFilters      []adaptiveChannelFilterField
	PolicyChoices       []adaptivePolicyChoice
	ChannelLimits       []adaptiveChannelLimitField
	ChannelKeepFiltered []adaptiveChannelKeepFilteredField
	ChannelImportTable  []adaptiveChannelImportTableField
	RSClient            adaptivePeerRSClientField
	ChannelNextHopSelf  []adaptiveChannelNextHopSelfField
	DraftView           string
	policyFamilies      map[string]string
	// chains reads and writes the inline chains behind the channel rows: the catalog
	// they are validated against, and the local AS an empty prepend falls back to.
	chains peerChainPage
	// Raw is the block editor: the head and body the files, or the pending draft, leave
	// for this peer.
	Raw peerRawBody
	// PasswordOrigin says where the block's password comes from. Its value never
	// enters the page: it is the session secret and the page goes to a browser.
	PasswordOrigin string
	PasswordWhere  string
	// CanSave reports whether the files allow a draft at all. A field flag may still
	// be false, and a save then carries only the fields it can.
	CanSave  bool
	Why      string
	Err      string
	Draft    *adaptiveDraftStatus
	Errs     map[string]string
	Blockers []string
}

// errAdaptivePeerMissing reports a name the config files do not declare. The page
// answers 404, the way a name the model does not hold does.
var errAdaptivePeerMissing = errors.New("adaptive peer not found")

func (s *Server) handleAdaptivePeerEdit(w http.ResponseWriter, r *http.Request) {
	v, err := s.adaptivePeerForm(r.PathValue("name"))
	switch {
	case errors.Is(err, errAdaptivePeerMissing):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, "read the adaptive peer", err)
		return
	}
	v.Flash = s.flashMsg(w, r)
	render(w, s.log, "adaptive_peer_form.html", v)
}

// handleAdaptivePeerSave stores a peer change as the instance's pending draft: the
// edit of one peer, or a new block when the form names none. It writes no config file
// and no model row: the draft is what an apply under Changes turns into files, after
// the candidate has been checked.
func (s *Server) handleAdaptivePeerSave(w http.ResponseWriter, r *http.Request) {
	finish, shown, ok := s.beginAdaptiveObjectWrite(w, r, "the peer page")
	if !ok {
		return
	}
	defer finish()
	if r.PathValue("name") == "" {
		s.saveAdaptivePeerCreate(w, r, shown)
		return
	}
	s.saveAdaptivePeerEdit(w, r, shown)
}

// adaptiveShownView reads the draft view token the posted form was rendered with. A
// missing or malformed value is invalid rather than "no draft", so a form from
// before this field existed cannot pass as one that saw no draft.
func adaptiveShownView(r *http.Request) (string, bool) {
	token := r.PostFormValue("draftView")
	return token, adaptiveDraftViewShape.MatchString(token)
}

// saveAdaptivePeerEdit stages one peer's changed fields. A field the page cannot
// write is not part of the change, so saving the other one never copies an inherited
// neighbor into the peer.
func (s *Server) saveAdaptivePeerEdit(w http.ResponseWriter, r *http.Request, shown string) {
	name := r.PathValue("name")
	v, err := s.adaptivePeerForm(name)
	switch {
	case errors.Is(err, errAdaptivePeerMissing):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, "read the adaptive peer", err)
		return
	}
	v.Errs = map[string]string{}
	if v.Err != "" || !v.CanSave {
		render(w, s.log, "adaptive_peer_form.html", v)
		return
	}
	change, valid := adaptivePeerChangeFromForm(r, &v)
	adaptiveChannelPostedFields(r, &v)
	if !valid {
		render(w, s.log, "adaptive_peer_form.html", v)
		return
	}
	if adaptivePeerFormChangesNothing(change) {
		s.flashRedirect(w, r, "/peers", "The form changed nothing on "+name+"; nothing was saved.", false)
		return
	}
	outcome, refusal, err := s.saveAdaptivePeerChange(r, change, &shown)
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if refusal != "" {
		v.Err = refusal
		render(w, s.log, "adaptive_peer_form.html", v)
		return
	}
	if outcome.Revision == 0 {
		v.Err, v.Why, v.Blockers = outcome.Err, outcome.Why, outcome.Blockers
		v.CanSave = v.Err == "" && v.Why == ""
		render(w, s.log, "adaptive_peer_form.html", v)
		return
	}
	subject := name
	if change.SetName != nil {
		subject += " that renames it to " + *change.SetName
	}
	s.flashRedirect(w, r, "/peers", fmt.Sprintf(
		"Saved a pending change to %s (draft revision %d). Review it under Changes and apply it there.",
		subject, outcome.Revision), false)
}

// adaptivePeerForm reads the files once and builds the page of one peer. A peer
// the files do not declare is errAdaptivePeerMissing; everything else that stops
// an edit is a sentence on the page, so the form still shows what it read.
func (s *Server) adaptivePeerForm(name string) (adaptivePeerFormView, error) {
	v := adaptivePeerFormView{Active: "peers/all", ReadOnly: s.readOnly, Name: name, SetName: name, Errs: map[string]string{}}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return v, nil
	}
	projection := configmap.ProjectConfig(source.parsed)
	peer, found, problem := adaptiveProjectedPeer(projection, name)
	switch {
	case problem != "":
		v.Why = problem
		return v, nil
	case !found:
		return v, errAdaptivePeerMissing
	}
	v.Where = peer.Span.String()
	v.Template = peer.Template
	v.PasswordOrigin, v.PasswordWhere = adaptivePeerPasswordOrigin(peer)
	held, err := s.readAdaptiveObjectDraft(source)
	if err != nil {
		v.Why = "The pending config draft cannot be read: " + err.Error()
	}
	if held.Present {
		v.Draft = &held.Status
	}
	v.DraftView = held.Status.ViewToken
	active := stagedPeerDrafts(held.Pending)[name]
	for _, template := range projection.PeerTemplates {
		v.TemplateChoices = append(v.TemplateChoices, template.Name)
	}
	if active.SetTemplate != nil {
		v.Template = *active.SetTemplate
	}
	if active.SetName != nil {
		v.SetName = *active.SetName
	}
	if v.Template != "" && !slices.Contains(v.TemplateChoices, v.Template) {
		v.TemplateChoices = append(v.TemplateChoices, v.Template)
	}
	peer = s.adaptivePeerWithStagedTemplate(source, held.Pending, peer, active)
	v.ChannelToggles = adaptiveChannelToggles(peer, projection.PeerTemplates, active)
	local := adaptivePeerNeighborValue(&v, peer.Neighbor)
	remoteAS := adaptivePeerRemoteASValue(&v, peer.RemoteAS, active.RemoteAS, peer.Unsupported)
	sourceAddress := adaptivePeerSourceAddressValue(&v, peer.SourceAddress, active.SourceAddress)
	adaptivePeerLocalASValue(&v, peer)
	multihop := adaptivePeerMultihopValue(&v, peer.Multihop, active.Multihop, peer.Unsupported)
	if head, body, ok := s.adaptivePeerBlockForEdit(source, held.Pending, active, name); ok {
		v.Raw = newPeerRawBody(head, body)
		if active.Password != nil || active.RawBody != nil {
			v.Raw.pendingBody = &body
		}
	}
	if v.Why == "" {
		v.Why = adaptiveObjectRefusal(v.Draft)
	}
	v.CanSave = v.Why == ""
	v.NeighborEditable = v.CanSave && local
	v.RemoteASEditable = v.CanSave && remoteAS
	v.SourceAddressEditable = v.CanSave && sourceAddress
	v.MultihopEditable = v.CanSave && multihop
	v.Switches = adaptivePeerSwitchFields(peer, active, v.CanSave)
	v.Session = adaptivePeerSessionFormOf(peer, active, v.CanSave)
	v.chains = s.peerEditChainPage(source.parsed, held.Pending, peer.Span.File, v.SetName, v.LocalAS)
	v.chains.reader.peerAS = peer.RemoteAS.Value
	v.ChannelFilters = adaptiveChannelFilterFields(peer, active.Channels, v.CanSave, &v.chains)
	v.policyFamilies = configmap.FilterFamilies(source.parsed)
	v.PolicyChoices = adaptivePolicyChoices(configmap.PeerFilterNames(source.parsed, name), v.policyFamilies, held.Pending)
	v.ChannelLimits = adaptiveChannelLimitFields(peer, active.Channels, v.CanSave)
	tablePeer := peer
	if active.SetTemplate == nil && len(held.Pending.BGPTemplates) != 0 {
		// A pending template edit can lift the lock an import table puts on keep filtered.
		tablePeer = s.adaptivePeerAfterDraft(source, configmap.Draft{BGPTemplates: held.Pending.BGPTemplates}, peer)
	}
	v.ChannelKeepFiltered = adaptiveChannelKeepFilteredFields(tablePeer, active.Channels, v.CanSave)
	v.ChannelImportTable = adaptiveChannelImportTableFields(tablePeer)
	v.RSClient = adaptivePeerRSClientFieldOf(tablePeer)
	v.ChannelNextHopSelf = adaptiveChannelNextHopSelfFields(peer, active.Channels, v.CanSave)
	return v, nil
}

func (s *Server) adaptivePeerWithStagedTemplate(source adaptiveConfig, pending configmap.Draft, peer configmap.BGPSession, active configmap.PeerDraft) configmap.BGPSession {
	if active.SetTemplate == nil {
		return peer
	}
	return s.adaptivePeerAfterDraft(source, pending, peer)
}

func (s *Server) adaptivePeerAfterDraft(source adaptiveConfig, draft configmap.Draft, peer configmap.BGPSession) configmap.BGPSession {
	candidate, blockers, err := s.adaptiveEdits(source.parsed, draft)
	if err != nil {
		s.log.Error("read staged peer template", "peer", peer.Name, "error", err)
		return peer
	}
	if len(blockers) == 0 {
		projection := configmap.ProjectConfig(&birdcfg.ParsedConfig{Files: candidate.parsed.Files})
		if staged, found, _ := adaptiveProjectedPeer(projection, peer.Name); found {
			return staged
		}
	}
	return peer
}

const adaptiveIncludedNote = "Comes from an included file."

// adaptivePeerNeighborValue fills the form's edit field from the peer's neighbor
// statement and names where the shown address comes from. It reports whether the
// address is the peer's own statement, which is the only one a draft can rewrite.
func adaptivePeerNeighborValue(v *adaptivePeerFormView, value configmap.ModelValue) bool {
	switch value.Origin {
	case configmap.OriginLocal:
		v.Neighbor = value.Value
		v.NeighborWhere = value.Span.String()
		return true
	case configmap.OriginIncluded:
		v.NeighborOrigin = adaptiveIncludedNote
		v.NeighborWhere = value.Span.String()
	case configmap.OriginInherited:
		v.NeighborOrigin = "Comes from template " + value.InheritedFrom + "."
		v.NeighborWhere = value.Span.String()
	case configmap.OriginUnsupported:
		v.NeighborOrigin = "The neighbor statement is one birdy cannot rewrite: " + value.Reason
	default:
		v.NeighborOrigin = "The peer block states no neighbor address of its own."
	}
	return false
}

// Reads the statement's position and origin, never its value: the secret stays in
// the file.
func adaptivePeerPasswordOrigin(peer configmap.BGPSession) (note, where string) {
	switch peer.Password.Origin {
	case configmap.OriginLocal:
		return "", peer.Password.Span.String()
	case configmap.OriginIncluded:
		return adaptiveIncludedNote, peer.Password.Span.String()
	case configmap.OriginInherited:
		return "Comes from template " + peer.Password.InheritedFrom + ".", peer.Password.Span.String()
	}
	return "", ""
}

// mergePeerChange folds two updates of one peer into the one to store: a field the
// new change leaves unset keeps the pending value, so saving another option does not
// silently drop a password the operator already staged. A create states its whole
// block, so it replaces the pending entry instead of inheriting from it.
func mergePeerChange(staged, change configmap.PeerDraft) configmap.PeerDraft {
	if staged.Kind != configmap.ChangeUpdate || change.Kind != configmap.ChangeUpdate {
		return change
	}
	merged := change
	if change.RawBody != nil {
		// The page seeded the block from what this draft leaves, so the staged fields
		// already stand in that text.
		merged.SetName = keepStagedValue(staged.SetName, change.SetName)
		merged.SetTemplate = keepStagedValue(staged.SetTemplate, change.SetTemplate)
		merged.Head = keepStagedValue(staged.Head, change.Head)
		return merged
	}
	merged.RawBody, merged.Head = staged.RawBody, staged.Head
	merged.SetName = keepStagedValue(staged.SetName, change.SetName)
	merged.SetTemplate = keepStagedValue(staged.SetTemplate, change.SetTemplate)
	if merged.Head != nil && (change.SetName != nil || change.SetTemplate != nil) {
		name, template := change.Name, change.SetTemplate
		if merged.SetName != nil {
			name = *merged.SetName
		}
		head := configmap.ChangePeerHead(*merged.Head, name, template)
		merged.Head = &head
	}
	merged.Neighbor = keepStagedValue(staged.Neighbor, change.Neighbor)
	merged.RemoteAS = keepStagedValue(staged.RemoteAS, change.RemoteAS)
	merged.SourceAddress = keepStagedValue(staged.SourceAddress, change.SourceAddress)
	merged.Password = keepStagedValue(staged.Password, change.Password)
	merged.Multihop = keepStagedValue(staged.Multihop, change.Multihop)
	merged.Role = keepStagedValue(staged.Role, change.Role)
	merged.RequireRoles = keepStagedValue(staged.RequireRoles, change.RequireRoles)
	merged.EnforceFirstAS = keepStagedValue(staged.EnforceFirstAS, change.EnforceFirstAS)
	merged.DeterministicMED = keepStagedValue(staged.DeterministicMED, change.DeterministicMED)
	merged.GracefulRestart = keepStagedValue(staged.GracefulRestart, change.GracefulRestart)
	merged.HoldTime = keepStagedValue(staged.HoldTime, change.HoldTime)
	merged.KeepaliveTime = keepStagedValue(staged.KeepaliveTime, change.KeepaliveTime)
	merged.Passive = keepStagedValue(staged.Passive, change.Passive)
	merged.BFD = keepStagedValue(staged.BFD, change.BFD)
	merged.RRClient = keepStagedValue(staged.RRClient, change.RRClient)
	merged.TTLSecurity = keepStagedValue(staged.TTLSecurity, change.TTLSecurity)
	merged.Channels = mergeChannelDrafts(staged.Channels, change.Channels)
	return merged
}

// mergeChannelDrafts joins by family and then per option, because a channel draft
// states only the options it changes and replacing the list would drop the rest.
func mergeChannelDrafts(staged, change []configmap.ChannelDraft) []configmap.ChannelDraft {
	merged := append([]configmap.ChannelDraft(nil), staged...)
	for _, draft := range change {
		at := slices.IndexFunc(merged, func(held configmap.ChannelDraft) bool { return held.Family == draft.Family })
		if at < 0 {
			merged = append(merged, draft)
			continue
		}
		held := &merged[at]
		held.Present = keepStagedValue(held.Present, draft.Present)
		held.Import, held.RemoveImport = keepStagedOption(held.Import, held.RemoveImport, draft.Import, draft.RemoveImport)
		held.Export, held.RemoveExport = keepStagedOption(held.Export, held.RemoveExport, draft.Export, draft.RemoveExport)
		if draft.ImportChain != nil {
			held.Import, held.RemoveImport = nil, false
		}
		if draft.ExportChain != nil {
			held.Export, held.RemoveExport = nil, false
		}
		held.ImportChain = keepStagedChain(held.ImportChain, draft.ImportChain, draft.Import != nil || draft.RemoveImport)
		held.ExportChain = keepStagedChain(held.ExportChain, draft.ExportChain, draft.Export != nil || draft.RemoveExport)
		for _, direction := range adaptiveLimitDirections {
			if limit := draft.LimitDraft(direction); !limit.Empty() || draft.LimitRemoved(direction) {
				held.SetLimitDraft(direction, limit)
				held.SetLimitRemoved(direction, draft.LimitRemoved(direction))
			}
		}
		held.NextHopSelf, held.RemoveNextHopSelf = keepStagedOption(held.NextHopSelf, held.RemoveNextHopSelf, draft.NextHopSelf, draft.RemoveNextHopSelf)
		held.SetImportKeepFiltered = keepStagedValue(held.SetImportKeepFiltered, draft.SetImportKeepFiltered)
	}
	return merged
}

// keepStagedValue prefers the field this save carries and falls back to the one the
// draft already holds.
func keepStagedValue[T any](staged, change *T) *T {
	if change != nil {
		return change
	}
	return staged
}

// keepStagedOption lets the save that sets or removes an option replace what the
// draft holds for it, so a removal and a new value never stand side by side.
func keepStagedOption[T any](staged *T, stagedRemoved bool, change *T, changeRemoved bool) (*T, bool) {
	if change != nil || changeRemoved {
		return change, changeRemoved
	}
	return staged, stagedRemoved
}

// adaptivePeerByName finds the projection of one peer. A name the config declares
// twice gets a sentence instead: a draft addresses a block by name, so the
// updater refuses it and so does the form.
func adaptivePeerByName(source adaptiveConfig, name string) (configmap.BGPSession, bool, string) {
	return adaptiveProjectedPeer(configmap.ProjectConfig(source.parsed), name)
}

func adaptiveProjectedPeer(projection *configmap.Projection, name string) (peer configmap.BGPSession, found bool, problem string) {
	count := 0
	for _, candidate := range projection.Peers {
		if candidate.Name != name {
			continue
		}
		peer = candidate
		count++
	}
	switch count {
	case 1:
		return peer, true, ""
	case 0:
		return configmap.BGPSession{}, false, ""
	}
	return configmap.BGPSession{}, false, "The config declares " + name +
		" more than once, so no draft can address it. Nothing can be saved for this peer."
}

func adaptivePeerRowOf(peer configmap.BGPSession) adaptivePeerRow {
	row := adaptivePeerRow{
		Name:       peer.Name,
		AFINote:    adaptiveChannelNote(peer),
		ConfigHref: adaptiveConfigHref(peer.Name),
	}
	row.Neighbor, row.NeighborNote = adaptiveNeighborValue(peer)
	row.RemoteAS, row.RemoteASNote = adaptiveRemoteASLabel(peer)
	for _, channel := range peer.Channels {
		row.AFI = append(row.AFI, channel.Family)
	}
	return row
}

// adaptiveLiveSessions indexes the BGP protocols the last successful poll read.
// Infrastructure protocols stay out: a device or kernel protocol can carry the
// name of a peer without being that peer's session.
func (s *Server) adaptiveLiveSessions() (map[string]protoRow, bool) {
	snap := s.poller.Snapshot()
	if !adaptivePollSucceeded(snap) {
		return nil, false
	}
	rows, _, _ := buildProtoRows(snap)
	live := make(map[string]protoRow, len(rows))
	for _, row := range rows {
		if row.IsBGP() {
			live[row.Name] = row
		}
	}
	return live, true
}

// adaptiveSessionHref is where a peer's live session lives. The singular path keeps
// a block named "new" or "templates" from landing on the literal routes under
// /peers, and the detail query decides which names it can answer for at all.
func adaptiveSessionHref(name string) string {
	if birdc.ValidateProtocolName(name) != nil {
		return ""
	}
	return "/peer/" + url.PathEscape(name)
}

// adaptiveConfigHref is the page of the block's own statements. It reads them even
// where the files allow no save, so it is the one link every peer has.
func adaptiveConfigHref(name string) string {
	return "/peers/" + url.PathEscape(name) + "/edit"
}

// adaptiveNeighborValue is the address the block and its template give the session.
// A value the model could not read is not shown: the token behind it is no address.
func adaptiveNeighborValue(peer configmap.BGPSession) (address, note string) {
	switch peer.Neighbor.Origin {
	case configmap.OriginLocal, configmap.OriginInherited, configmap.OriginIncluded:
		return peer.Neighbor.Value, ""
	case configmap.OriginUnsupported:
		return "", peer.Neighbor.Reason
	}
	return "", peer.InheritanceProblem
}

// adaptiveRemoteASLabel is the AS the block and its template state. birdy's model
// stores it as a number, so a symbolic constant is shown as written and says why it
// is unresolved, while any other expression stays unshown: "as (702)" leaves the
// token "(" behind, which is no AS.
func adaptiveRemoteASLabel(peer configmap.BGPSession) (label, note string) {
	switch peer.RemoteAS.Origin {
	case configmap.OriginLocal, configmap.OriginInherited, configmap.OriginIncluded:
		if birdc.SymbolName(peer.RemoteAS.Value) {
			return peer.RemoteAS.Value, ""
		}
		return "AS" + peer.RemoteAS.Value, ""
	case configmap.OriginUnsupported:
		if birdc.SymbolName(peer.RemoteAS.Value) {
			return peer.RemoteAS.Value, peer.RemoteAS.Reason
		}
		return "", peer.RemoteAS.Reason
	}
	return "", peer.InheritanceProblem
}

// adaptiveChannelNote names why the block may declare address families the AFI
// column does not list: birdy has a channel only for a plain "ipv4" or "ipv6"
// statement, and a template it could not resolve may hold others.
func adaptiveChannelNote(peer configmap.BGPSession) string {
	if peer.InheritanceProblem != "" {
		return peer.InheritanceProblem
	}
	for _, construct := range peer.Unsupported {
		if adaptiveChannelStatement(construct.Text) {
			return construct.Reason
		}
	}
	return ""
}

// adaptiveChannelHeads are the channel blocks BIRD accepts beside the plain ipv4
// and ipv6 blocks birdy's model carries: bgp_afi in BIRD 3.3.4's proto/bgp/config.Y.
var adaptiveChannelHeads = []string{"ipv4 multicast", "ipv6 multicast", "ipv4 mpls", "ipv6 mpls"}

// adaptiveChannelStatement reports whether the statement opens a channel the model
// has none for. BIRD gives these heads no other meaning in a protocol block, so the
// words alone identify the declaration.
func adaptiveChannelStatement(text string) bool {
	return slices.Contains(adaptiveChannelHeads, strings.Join(strings.Fields(text), " "))
}

// adaptiveConstructsOf lists what birdy's model cannot carry. It stays read-only
// in the template: the draft updater has no edit shape for these statements. Session
// secrets are masked, so a statement birdy cannot rewrite still cannot leak one.
func adaptiveConstructsOf(constructs []configmap.UnsupportedConstruct) []adaptiveConstruct {
	out := make([]adaptiveConstruct, 0, len(constructs))
	for _, construct := range constructs {
		item := adaptiveConstruct{
			Text:   birdconf.MaskPasswords(construct.Text),
			Reason: construct.Reason,
			Where:  construct.Span.String(),
			Origin: "local",
		}
		if construct.Origin == configmap.OriginInherited {
			item.Origin = construct.InheritedFrom
		}
		out = append(out, item)
	}
	return out
}

// The draft updater writes only a single address into a neighbor statement.
func isAddress(text string) bool {
	_, err := netip.ParseAddr(text)
	return err == nil
}
