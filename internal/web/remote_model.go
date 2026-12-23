package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/internal/federation"
	"github.com/valcryst/birdy-ng/internal/store"
)

var (
	errRemoteInstanceGone        = errors.New("the selected Birdy instance no longer exists")
	errRemoteModelPayload        = errors.New("the remote Birdy returned invalid model data")
	errRemoteAdaptiveUnavailable = errors.New("the target runs adaptive mode but does not offer the config-file view (it may run an older Birdy); its native rows are not shown in its place")
)

// remoteState is set only when a central Birdy renders another router's data.
// Its fields carry json:"-": the wire carries the model, not a view of a third router.
type remoteState struct {
	Remote         bool                `json:"-"`
	RemoteErr      string              `json:"-"`
	RemoteAdaptive *remoteAdaptiveData `json:"-"`
}

// remoteAdaptiveCarrier lets a page view own the adaptive payload through its
// embedded remoteState without a per-view field.
type remoteAdaptiveCarrier interface {
	setRemoteAdaptive(*remoteAdaptiveData)
}

func (r *remoteState) setRemoteAdaptive(data *remoteAdaptiveData) { r.RemoteAdaptive = data }

// IsRemote makes isRemoteView work for any view embedding remoteState, without a
// case per type.
func (r remoteState) IsRemote() bool { return r.Remote }

// payloadShape is what an answer must carry: keys may hold null or [] (an empty
// collection is data), rows only objects (a null element would draw a row the
// target never named).
type payloadShape struct {
	keys   []string
	strict []string
	rows   []string
}

// modelCollection is one row per collection so the page, the guard, the host
// exemption, the token route and the payload check cannot drift apart.
type modelCollection struct {
	name string
	page string
	payloadShape
	adaptiveShape payloadShape
}

var modelCollections = [...]modelCollection{
	{
		name: "policies", page: "/policies",
		payloadShape:  payloadShape{keys: []string{"policies", "inUse", "templateUse", "setNames"}, rows: []string{"policies"}},
		adaptiveShape: payloadShape{keys: []string{"source", "filters", "functions"}, strict: []string{"source"}, rows: []string{"filters", "functions"}},
	},
	{
		name: "prefix-sets", page: "/library/prefix-sets",
		payloadShape:  payloadShape{keys: []string{"sets", "inUse"}, rows: []string{"sets"}},
		adaptiveShape: payloadShape{keys: []string{"source", "sets"}, strict: []string{"source"}, rows: []string{"sets"}},
	},
	{
		name: "as-sets", page: "/library/as-sets",
		payloadShape:  payloadShape{keys: []string{"sets", "inUse", "bgpq4"}, strict: []string{"bgpq4"}, rows: []string{"sets"}},
		adaptiveShape: payloadShape{keys: []string{"source", "sets"}, strict: []string{"source"}, rows: []string{"sets"}},
	},
	{
		name: "communities", page: "/library/communities",
		payloadShape:  payloadShape{keys: []string{"defs"}, rows: []string{"defs"}},
		adaptiveShape: payloadShape{keys: []string{"source", "communities"}, strict: []string{"source"}, rows: []string{"communities"}},
	},
	{
		name: "static-routes", page: "/library/static-routes",
		payloadShape:  payloadShape{keys: []string{"routes"}, rows: []string{"routes"}},
		adaptiveShape: payloadShape{keys: []string{"source", "blocks"}, strict: []string{"source"}, rows: []string{"blocks"}},
	},
	{
		name: "peer-templates", page: "/peers/templates",
		payloadShape:  payloadShape{keys: []string{"templates", "usage"}, rows: []string{"templates"}},
		adaptiveShape: payloadShape{keys: []string{"source", "templates"}, strict: []string{"source"}, rows: []string{"templates"}},
	},
}

// legacyPoliciesPayload is the policy envelope targets before direction-neutral
// policies sent. Reading it keeps a central Birdy on the current version usable
// while a target is still on the older one; a new target cannot be read by an
// old central, which fails its own shape check rather than guessing.
var legacyPoliciesPayload = payloadShape{
	keys: []string{"imports", "exports", "inUse", "templateUse", "setNames"},
	rows: []string{"imports", "exports"},
}

type legacyPolicyRow struct {
	store.Policy
	Direction string
}

type legacyPoliciesEnvelope struct {
	Imports     []legacyPolicyRow `json:"imports"`
	Exports     []legacyPolicyRow `json:"exports"`
	InUse       map[int64]int     `json:"inUse"`
	TemplateUse map[int64]int     `json:"templateUse"`
	SetNames    map[int64]string  `json:"setNames"`
}

// Every collection-name lookup goes through the table, so a name it does not
// carry cannot reach the guard, the host exemption or the payload check.
func modelCollectionFor(name string) (modelCollection, bool) {
	for _, c := range modelCollections {
		if c.name == name {
			return c, true
		}
	}
	return modelCollection{}, false
}

// apiPath comes from the federation's own list so this side cannot invent a
// route the client never reads.
func (c modelCollection) apiPath() (string, bool) {
	return federation.ModelCollectionPath(c.name)
}

func (c modelCollection) apiPattern() (string, bool) {
	path, ok := c.apiPath()
	if !ok {
		return "", false
	}
	return "GET " + path, true
}

func modelCollectionAt(pattern string) (modelCollection, bool) {
	for _, c := range modelCollections {
		if api, ok := c.apiPattern(); ok && api == pattern {
			return c, true
		}
	}
	return modelCollection{}, false
}

// checkPayload is a separate decode because json.Unmarshal has no notion of a
// required field: null, {} and an unrelated object all unmarshal cleanly. The
// fixed sentence callers answer with keeps the decoder's message out, since it
// quotes payload bytes.
func checkPayload(body []byte, shape payloadShape) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("decode the envelope: %w", err)
	}
	for _, key := range shape.keys {
		if _, ok := envelope[key]; !ok {
			return fmt.Errorf("the payload has no %q field", key)
		}
	}
	for _, key := range shape.strict {
		if value, ok := envelope[key]; !ok || isJSONNull(value) {
			return fmt.Errorf("the payload has no usable %q field", key)
		}
	}
	for _, key := range shape.rows {
		var rows []json.RawMessage
		if err := json.Unmarshal(envelope[key], &rows); err != nil {
			return fmt.Errorf("the payload's %q field is not a list", key)
		}
		for i, row := range rows {
			if isJSONNull(row) {
				return fmt.Errorf("the payload's %q field holds a null element at index %d", key, i)
			}
		}
	}
	return nil
}

// isJSONNull matches the literal null, which json.Unmarshal would otherwise read
// as "leave the destination alone".
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// remoteModelView never quotes the target URL: the caller prefixes the clause.
// After an error v holds a partial decode and must not be rendered.
func (s *Server) remoteModelView(r *http.Request, collection string, v any) error {
	id := selectedInstanceID(r)
	instance, ok, err := s.store.GetInstance(id)
	if err != nil {
		s.log.Error("could not resolve the selected instance", "instance", id, "error", err)
		return errRemoteInstanceGone
	}
	if !ok {
		return errRemoteInstanceGone
	}
	shape, ok := modelCollectionFor(collection)
	if !ok {
		// A name with no row is a wiring mistake in this instance, not the target's:
		// refuse before dialling.
		s.log.Error("no payload shape for the remote model collection", "collection", collection)
		return errRemoteModelPayload
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	client := s.remote(instance.BaseURL, instance.Token)
	if _, isAPI := modelCollectionAt(r.Pattern); isAPI {
		return s.fetchRemoteNativeModel(ctx, instance.ID, collection, shape.payloadShape, client, v)
	}
	adaptive, err := s.remoteTargetIsAdaptive(ctx, instance.ID, client)
	if err != nil {
		return err
	}
	if adaptive {
		return s.fetchRemoteAdaptiveModel(ctx, instance.ID, collection, shape.adaptiveShape, client, v)
	}
	return s.fetchRemoteNativeModel(ctx, instance.ID, collection, shape.payloadShape, client, v)
}

// remoteTargetIsAdaptive keeps older targets on the native contract (ErrNotOffered
// only); any other capability failure is returned rather than read as native.
func (s *Server) remoteTargetIsAdaptive(ctx context.Context, instanceID int64, client federation.Client) (bool, error) {
	caps, err := s.fetchRemoteCapabilities(ctx, instanceID, client)
	if errors.Is(err, federation.ErrNotOffered) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return caps.ConfigMode == store.ConfigModeAdaptive, nil
}

func (s *Server) fetchRemoteNativeModel(ctx context.Context, instanceID int64, collection string,
	shape payloadShape, client federation.Client, v any) error {
	body, err := client.FetchModel(ctx, collection)
	if err != nil {
		return err
	}
	if collection == "policies" && isLegacyPoliciesEnvelope(body) {
		legacy, err := decodeLegacyPolicies(body)
		if err != nil {
			s.log.Error("invalid legacy remote policy payload", "instance", instanceID, "error", err)
			return errRemoteModelPayload
		}
		view, ok := v.(*policiesView)
		if !ok {
			s.log.Error("remote view cannot carry the policy model", "instance", instanceID)
			return errRemoteModelPayload
		}
		*view = legacy
		return nil
	}
	if err := checkPayload(body, shape); err != nil {
		s.log.Error("incomplete remote model payload", "collection", collection, "instance", instanceID, "error", err)
		return errRemoteModelPayload
	}
	if err := json.Unmarshal(body, v); err != nil {
		s.log.Error("invalid remote model payload", "collection", collection, "instance", instanceID, "error", err)
		return errRemoteModelPayload
	}
	return nil
}

func isLegacyPoliciesEnvelope(body []byte) bool {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return false
	}
	if _, ok := envelope["policies"]; ok {
		return false
	}
	_, hasImports := envelope["imports"]
	_, hasExports := envelope["exports"]
	return hasImports && hasExports
}

// decodeLegacyPolicies turns the old direction-bound envelope into the neutral
// policy list. The old target derived a MatchCommunity action from its policy
// direction; spelling that action out preserves what the remote rows mean
// without inventing a direction for a new object.
func decodeLegacyPolicies(body []byte) (policiesView, error) {
	if err := checkPayload(body, legacyPoliciesPayload); err != nil {
		return policiesView{}, err
	}
	var envelope legacyPoliciesEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return policiesView{}, err
	}
	view := policiesView{
		InUse:       envelope.InUse,
		TemplateUse: envelope.TemplateUse,
		SetNames:    envelope.SetNames,
	}
	appendRow := func(row legacyPolicyRow) {
		p := row.Policy
		if p.MatchCommunity != "" && p.MatchCommunityAction == "" {
			if row.Direction == store.DirExport {
				p.MatchCommunityAction = store.MatchCommunityAccept
			} else {
				p.MatchCommunityAction = store.MatchCommunityReject
			}
		}
		view.Policies = append(view.Policies, p)
	}
	for _, row := range envelope.Imports {
		appendRow(row)
	}
	for _, row := range envelope.Exports {
		appendRow(row)
	}
	slices.SortFunc(view.Policies, func(a, b store.Policy) int {
		return strings.Compare(a.Name, b.Name)
	})
	return view, nil
}

func (s *Server) fetchRemoteAdaptiveModel(ctx context.Context, instanceID int64, collection string,
	shape payloadShape, client federation.Client, v any) error {
	body, err := client.FetchAdaptiveModel(ctx, collection)
	if err != nil {
		if errors.Is(err, federation.ErrNotOffered) {
			return errRemoteAdaptiveUnavailable
		}
		return err
	}
	if err := checkPayload(body, shape); err != nil {
		s.log.Error("incomplete remote adaptive payload", "collection", collection, "instance", instanceID, "error", err)
		return errRemoteModelPayload
	}
	data, err := decodeRemoteAdaptiveModel(collection, body)
	if err != nil {
		// Decoder messages can quote target bytes, so the log names only the read.
		s.log.Error("invalid remote adaptive payload", "collection", collection, "instance", instanceID)
		return errRemoteModelPayload
	}
	carrier, ok := v.(remoteAdaptiveCarrier)
	if !ok {
		s.log.Error("remote view cannot carry an adaptive model", "collection", collection, "instance", instanceID)
		return errRemoteModelPayload
	}
	carrier.setRemoteAdaptive(data)
	return nil
}

// handleModelAPI dispatches on the pattern the mux matched, so the collection
// table stays the only inventory of what is served.
func (s *Server) handleModelAPI(w http.ResponseWriter, r *http.Request) {
	collection, ok := modelCollectionAt(r.Pattern)
	if !ok {
		s.serverError(w, "resolve the model collection route", fmt.Errorf("no model collection is served at %q", r.Pattern))
		return
	}
	switch collection.name {
	case "policies":
		s.apiModelPolicies(w, r)
	case "prefix-sets":
		s.apiModelPrefixSets(w, r)
	case "as-sets":
		s.apiModelASSets(w, r)
	case "communities":
		s.apiModelCommunities(w, r)
	case "static-routes":
		s.apiModelStaticRoutes(w, r)
	case "peer-templates":
		s.apiModelPeerTemplates(w, r)
	default:
		// A row without a writer would answer an empty 200, which a central Birdy
		// would relay as an empty collection.
		s.serverError(w, "serve the model collection", fmt.Errorf("no writer for the model collection %q", collection.name))
	}
}
