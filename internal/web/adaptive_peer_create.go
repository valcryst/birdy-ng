package web

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// adaptivePeerNewView is the form that stages a new protocol bgp block: the identity
// the updater needs, the template the block may declare from, and an optional
// password. The password value never enters the view.
type adaptivePeerNewView struct {
	Active   string
	ReadOnly bool
	Flash    string
	// Err stops the form: the files could not be read.
	Err string
	// Why explains why no draft can be written at all, in one sentence.
	Why string
	// CanSave reports whether the files allow a draft at all.
	CanSave       bool
	Templates     []string
	Name          string
	Template      string
	Neighbor      string
	LocalAS       string
	RemoteAS      string
	SourceAddress string
	Multihop      string
	// Session holds the session options the create form posts, keyed by the input the
	// template builder names them, so a refused save shows the same choice again.
	Session map[string]string
	// ChannelOptions holds the channel options the create form posts, keyed by the
	// input the edit form names them, so a refused save shows the same choice again.
	// A channel option states the family even when the box is unticked.
	ChannelOptions map[string]string
	// Switched holds the switch inputs the body posted; the decoder refuses any
	// value other than the checkbox's own "1".
	Switched map[string]bool
	// Channels are the address families the new block declares itself, in form order.
	Channels []string
	// Filters are the typed filter fields keyed family_direction, as the edit form names them.
	Filters map[string]string
	// Chains are the chain rows the form posted, keyed family_direction, so a refused save
	// shows the entries back as typed.
	Chains map[string]bgpTemplateDirection
	// Limits are the typed route limits keyed family_direction_limit, and their actions
	// keyed family_direction_limit_action, as the edit form names them.
	Limits map[string]string
	// PolicyChoices are the filters the config declares, for the channel selects.
	PolicyChoices []adaptivePolicyChoice
	// TemplateStates says what each template supplies per channel field, so the form
	// script can follow the template select without a round trip.
	TemplateStates map[string]adaptiveNewPeerTemplateState
	Errs           map[string]string
	// Blockers are the updater's refusals, one literal each.
	Blockers []string
	Draft    *adaptiveDraftStatus
	// DraftView is the token the form posts back to name the draft and files it saw.
	DraftView string
	// Raw is the block editor: the mode the page opens in and the text it holds. A body
	// writes the whole block, so the fields above stay out of that draft.
	Raw peerRawBody

	// templateSessions are the projected template blocks, so the multihop check reads
	// what BIRD would inherit instead of the select's name alone.
	templateSessions []configmap.BGPSession
	policyFamilies   map[string]string
	// chains reads and writes the inline chains behind the channel rows.
	chains       peerChainReader
	chainTargets peerCreateChainTargets
}

// HasChannel reports whether the form declares an address family. A channel option
// can only live inside its channel, so setting one declares the family even when the
// box is unticked; a refused save then re-renders the boxes the operator meant.
func (v adaptivePeerNewView) HasChannel(family string) bool {
	if slices.Contains(v.Channels, family) || v.Filters[family+"_import"] != "" || v.Filters[family+"_export"] != "" {
		return true
	}
	for _, input := range adaptiveNewPeerOptionInputs(family) {
		if v.ChannelOptions[input] != "" {
			return true
		}
	}
	for _, direction := range adaptiveLimitDirections {
		if v.Limits[adaptiveLimitInputName(family, direction)] != "" ||
			v.Limits[adaptiveLimitActionInputName(family, direction)] != "" {
			return true
		}
	}
	return false
}

// handleAdaptivePeerNew renders the form that stages a new peer block. It reads the
// files and nothing else: no model row, no daemon query, no write.
func (s *Server) handleAdaptivePeerNew(w http.ResponseWriter, r *http.Request) {
	v := s.adaptivePeerNewForm()
	if name := r.URL.Query().Get("template"); slices.Contains(v.Templates, name) {
		v.Template = name
	}
	v.Flash = s.flashMsg(w, r)
	render(w, s.log, "adaptive_peer_new.html", v)
}

// adaptivePeerNewForm reads the files once and builds the create form. A refused save
// calls it again, so the template list is always the one the files declare now.
func (s *Server) adaptivePeerNewForm() adaptivePeerNewView {
	v := adaptivePeerNewView{Raw: newPeerRawBody("protocol bgp "+newPeerPlaceholder+" {", ""), Active: "peers/new", ReadOnly: s.readOnly, Errs: map[string]string{}}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		return v
	}
	v.templateSessions = configmap.ProjectConfig(source.parsed).PeerTemplates
	v.policyFamilies = configmap.FilterFamilies(source.parsed)
	for _, template := range v.templateSessions {
		v.Templates = append(v.Templates, template.Name)
	}
	held, err := s.readAdaptiveObjectDraft(source)
	switch {
	case err != nil:
		v.Why = "The pending config draft cannot be read: " + err.Error()
	case held.Present:
		v.Draft = &held.Status
	}
	v.DraftView = held.Status.ViewToken
	v.PolicyChoices = adaptivePolicyChoices(sortedFilterNames(v.policyFamilies), v.policyFamilies, held.Pending)
	v.loadPeerCreateChainCatalog(s, source.parsed, held.Pending)
	v.TemplateStates = adaptiveNewPeerTemplateStates(v.templateSessions)
	if v.Why == "" {
		v.Why = adaptiveObjectRefusal(v.Draft)
	}
	v.CanSave = v.Why == ""
	return v
}

// saveAdaptivePeerCreate stages the submitted block and fills the form when the
// updater refuses it. The block's placement is the updater's: the file of the
// template it declares from, and the entry file otherwise.
func (s *Server) saveAdaptivePeerCreate(w http.ResponseWriter, r *http.Request, shown string) {
	v := s.adaptivePeerNewForm()
	if v.Err != "" || !v.CanSave {
		render(w, s.log, "adaptive_peer_new.html", v)
		return
	}
	change, valid := adaptiveNewPeerChangeFromForm(&v, r)
	if !valid {
		render(w, s.log, "adaptive_peer_new.html", v)
		return
	}
	outcome, refusal, err := s.saveAdaptivePeerChange(r, change, &shown)
	if err != nil {
		s.serverError(w, "save the config draft", err)
		return
	}
	if refusal != "" {
		v.Err = refusal
		render(w, s.log, "adaptive_peer_new.html", v)
		return
	}
	if outcome.Revision == 0 {
		v.Err, v.Why, v.Blockers = outcome.Err, outcome.Why, outcome.Blockers
		v.CanSave = v.Err == "" && v.Why == ""
		render(w, s.log, "adaptive_peer_new.html", v)
		return
	}
	s.flashRedirect(w, r, "/peers", fmt.Sprintf(
		"Staged a new peer %s (draft revision %d). Review it under Changes and apply it there.",
		change.Name, outcome.Revision), false)
}

// adaptiveNewPeerChangeFromForm reads the create form into the change a stage would
// write, keeping the submitted values on the view. The save and the live preview both
// come through here, so the pane cannot show a block other fields would stage.
func adaptiveNewPeerChangeFromForm(v *adaptivePeerNewView, r *http.Request) (configmap.PeerDraft, bool) {
	v.Name = strings.TrimSpace(r.FormValue("name"))
	v.Template = strings.TrimSpace(r.FormValue("template"))
	v.Neighbor = strings.TrimSpace(r.FormValue("neighbor"))
	v.LocalAS = strings.TrimSpace(r.FormValue("localAS"))
	v.RemoteAS = strings.TrimSpace(r.FormValue("remoteAS"))
	v.SourceAddress = strings.TrimSpace(r.FormValue("sourceAddress"))
	v.Multihop = strings.TrimSpace(r.FormValue("multihop"))
	switched, switchesValid := adaptiveSwitchValues(r, v.Errs)
	v.Switched = switched
	v.Session = adaptivePeerSessionValues(r)
	v.Channels = adaptiveChannelsFromForm(r)
	v.Filters = adaptiveNewPeerFilterInputs(r)
	v.Chains = peerChainInputs(r)
	v.Limits = adaptiveNewPeerLimitInputs(r)
	v.ChannelOptions = adaptiveNewPeerChannelOptionValues(r)
	raw, posted := adaptivePeerRawBodyPosted(r)
	if strings.TrimSpace(posted) == "" {
		raw.Block = v.Raw.Block
	}
	v.Raw = raw
	if v.Raw.Source() {
		change, valid := adaptivePeerCreateFromBlock(v, posted)
		return change, valid
	}
	change, valid := adaptivePeerCreateFromForm(v, r.FormValue("password"))
	return change, valid && switchesValid
}

// chainLocalAS is the AS a prepend would name: the one the form posts, or the one the
// template the operator picked states.
func (v adaptivePeerNewView) chainLocalAS() string {
	if v.LocalAS != "" {
		return v.LocalAS
	}
	for _, template := range v.templateSessions {
		if template.Name == v.Template {
			return template.LocalAS.Value
		}
	}
	return ""
}

// adaptiveNewPeerFirstFieldError names the refusal of the field the form asks first.
// The pane shows one sentence, so the order here has to be the form's, not a map's.
func adaptiveNewPeerFirstFieldError(v adaptivePeerNewView) string {
	fields := []string{"block", "name", "template", "sourceAddress", "localAS", "neighbor", "remoteAS"}
	for _, option := range adaptivePeerSessionOptions() {
		fields = append(fields, option.Input)
	}
	for _, spec := range adaptiveSwitchSpecs {
		fields = append(fields, spec.input)
	}
	for _, family := range adaptiveNewPeerFamilies {
		for _, direction := range adaptiveFilterDirections {
			input := family + "_" + direction
			fields = append(fields, input, input+"_chain_box")
		}
	}
	fields = append(fields, "multihop")
	for _, family := range adaptiveNewPeerFamilies {
		fields = append(fields, adaptiveNewPeerOptionInputs(family)...)
		for _, direction := range adaptiveLimitDirections {
			fields = append(fields, adaptiveLimitInputName(family, direction))
		}
	}
	for _, field := range fields {
		if msg := v.Errs[field]; msg != "" {
			return msg
		}
	}
	return "The form is not complete."
}

// adaptivePeerCreateFromForm reads the create form into the change the updater gets.
// The shape checks give a precise message beside the field; the updater still has the
// last word on every value it writes.
func adaptivePeerCreateFromForm(v *adaptivePeerNewView, password string) (configmap.PeerDraft, bool) {
	change := configmap.PeerDraft{Name: v.Name, Kind: configmap.ChangeCreate}
	if v.Name == "" {
		v.Errs["name"] = "A new peer needs a name."
	} else if _, declared := v.chains.catalog.prefixSet(v.Name); declared {
		v.Errs["name"] = "A prefix set already uses this name."
	}
	change.Template = adaptiveNewPeerTemplate(v)
	change.Neighbor = adaptivePeerNeighborInput(v.Neighbor, v.Errs)
	change.LocalAS = adaptiveNewPeerASN(v, "localAS", v.LocalAS, "local")
	change.RemoteAS = adaptiveNewPeerASN(v, "remoteAS", v.RemoteAS, "remote")
	source, problem := adaptiveSourceAddressDraft("", v.SourceAddress)
	if problem != "" {
		v.Errs["sourceAddress"] = problem
	}
	change.SourceAddress = source
	change.Multihop = adaptiveNewPeerMultihop(v)
	for _, spec := range adaptiveSwitchSpecs {
		*spec.draft(&change) = adaptiveNewPeerSwitch(v, spec)
	}
	adaptiveNewPeerSessionDraft(v, &change)
	adaptiveNewPeerSessionContext(v, change)
	if password != "" {
		change.Password = &password
	}
	change.Channels = adaptiveNewPeerChannels(v)
	return change, len(v.Errs) == 0
}

func adaptivePeerCreateFromBlock(v *adaptivePeerNewView, posted string) (configmap.PeerDraft, bool) {
	change := configmap.PeerDraft{Kind: configmap.ChangeCreate}
	clear(v.Errs)
	block, err := readPostedBlock(configmap.PeerBlock, posted, newPeerPlaceholder)
	if err != nil {
		v.Errs["block"] = err.Error()
		return change, false
	}
	v.Name, v.Template = block.Name, block.Template
	body := strings.Trim(block.Body, "\r\n")
	change.Name, change.Template, change.Head, change.RawBody = block.Name, block.Template, &block.Head, &body
	return change, true
}

func adaptiveNewPeerTemplate(v *adaptivePeerNewView) string {
	if v.Template != "" && !slices.Contains(v.Templates, v.Template) {
		v.Errs["template"] = "Choose a template bgp block the config declares."
	}
	return v.Template
}

// adaptivePeerNeighborInput validates the address a new session needs, for the form
// that writes the block and for the clone that copies one. The refusal lands in errs
// under "neighbor", the field both forms render it beside.
func adaptivePeerNeighborInput(value string, errs map[string]string) *string {
	switch {
	case value == "":
		errs["neighbor"] = "A new peer needs a neighbor address."
		return nil
	case !isAddress(value):
		errs["neighbor"] = "A neighbor must be a single IPv4 or IPv6 address."
		return nil
	}
	neighbor := value
	return &neighbor
}

func adaptiveNewPeerASN(v *adaptivePeerNewView, field, value, side string) *int64 {
	if field == "localAS" && value == "" && v.Template != "" {
		return nil
	}
	asn, err := strconv.ParseInt(value, 10, 64)
	if err != nil || asn < 1 || asn > 1<<32-1 {
		v.Errs[field] = "Enter a " + side + " AS number between 1 and 4294967295."
		return nil
	}
	return &asn
}

// adaptiveChannelsFromForm reads the address families the operator ticked. A family
// the form does not offer is dropped instead of reaching the updater.
func adaptiveChannelsFromForm(r *http.Request) []string {
	var families []string
	for _, family := range r.Form["channel"] {
		if family == "ipv4" || family == "ipv6" {
			families = append(families, family)
		}
	}
	return families
}

func (v adaptivePeerNewView) SessionControls() map[string]builderControl {
	controls := make(map[string]builderControl, len(adaptivePeerSessionInputs))
	for _, option := range adaptivePeerSessionOptions() {
		controls[option.Input] = builderControlFor(option, option.Input, v.Session[option.Input],
			v.Errs[option.Input], !v.CanSave)
	}
	return controls
}

// adaptiveNewPeerSessionDraft stages the session options a new block states. An empty
// control writes no statement, so the template's value or BIRD's default stays in force.
func adaptiveNewPeerSessionDraft(v *adaptivePeerNewView, change *configmap.PeerDraft) {
	for _, option := range adaptivePeerSessionOptions() {
		value := v.Session[option.Input]
		if value == "" {
			continue
		}
		if problem := option.problem(value); problem != "" {
			v.Errs[option.Input] = problem
			continue
		}
		if problem := adaptivePeerSessionField(change, option.Input, value); problem != "" {
			v.Errs[option.Input] = problem
		}
	}
}

// adaptiveNewPeerSessionContext refuses what BIRD rejects for the AS pair this block
// states. A value the template supplies is not read, so a pair birdy cannot see is left
// to the check BIRD runs on the candidate.
func adaptiveNewPeerSessionContext(v *adaptivePeerNewView, change configmap.PeerDraft) {
	facts := adaptivePeerSessionFacts{
		LocalAS:        adaptiveSessionNumber(change.LocalAS),
		RemoteAS:       adaptiveSessionNumber(change.RemoteAS),
		Role:           adaptiveSessionWord(change.Role),
		RoleKnown:      v.Template == "",
		RequireRoles:   change.RequireRoles != nil && *change.RequireRoles,
		EnforceFirstAS: change.EnforceFirstAS != nil && *change.EnforceFirstAS,
		HoldTime:       adaptiveSessionNumber(change.HoldTime),
		KeepaliveTime:  adaptiveSessionNumber(change.KeepaliveTime),
	}
	for input, problem := range adaptivePeerSessionProblems(facts) {
		v.Errs[input] = problem
	}
}
