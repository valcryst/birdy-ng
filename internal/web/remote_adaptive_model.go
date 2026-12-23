package web

import (
	"encoding/json"

	"github.com/valcryst/birdy-ng/internal/federation"
)

type remoteAdaptiveData struct {
	Policies      *remoteAdaptivePoliciesView
	PrefixSets    *federation.AdaptivePrefixSets
	ASSets        *federation.AdaptiveASSets
	Communities   *federation.AdaptiveCommunities
	StaticRoutes  *remoteAdaptiveStaticsView
	PeerTemplates *federation.AdaptivePeerTemplates
}

type remoteAdaptivePoliciesView struct {
	Sections  []remoteAdaptivePolicySection
	Functions []federation.AdaptivePolicyFunctionRow
}

type remoteAdaptivePolicySection struct {
	Title string
	Rows  []federation.AdaptivePolicyFilterRow
}

func (v remoteAdaptivePoliciesView) HasFilters() bool {
	for _, section := range v.Sections {
		if len(section.Rows) != 0 {
			return true
		}
	}
	return false
}

type remoteAdaptiveStaticsView struct {
	Blocks []remoteAdaptiveStaticBlock
}

type remoteAdaptiveStaticBlock struct {
	federation.AdaptiveStaticBlock
	Label          string
	EffectiveTable string
}

func newRemoteAdaptivePoliciesView(payload federation.AdaptivePolicies) (remoteAdaptivePoliciesView, error) {
	view := remoteAdaptivePoliciesView{
		Sections: []remoteAdaptivePolicySection{
			{Title: "Used on import only"},
			{Title: "Used on export only"},
			{Title: "Used in both directions"},
			{Title: "Unused"},
		},
		Functions: payload.Functions,
	}
	for _, row := range payload.Filters {
		section, ok := adaptiveModelPolicySection(row.Section)
		if !ok {
			return remoteAdaptivePoliciesView{}, errRemoteModelPayload
		}
		view.Sections[section].Rows = append(view.Sections[section].Rows, row)
	}
	return view, nil
}

func adaptiveModelPolicySection(section string) (int, bool) {
	switch section {
	case "import":
		return sectionImportOnly, true
	case "export":
		return sectionExportOnly, true
	case "both":
		return sectionBoth, true
	case "unused", "uncategorized":
		return sectionUnused, true
	default:
		return 0, false
	}
}

func decodeRemoteAdaptiveModel(collection string, body []byte) (*remoteAdaptiveData, error) {
	switch collection {
	case "policies":
		return decodeRemoteAdaptivePolicies(body)
	case "prefix-sets":
		return decodeRemoteAdaptivePrefixSets(body)
	case "as-sets":
		return decodeRemoteAdaptiveASSets(body)
	case "communities":
		return decodeRemoteAdaptiveCommunities(body)
	case "static-routes":
		return decodeRemoteAdaptiveStaticRoutes(body)
	case "peer-templates":
		return decodeRemoteAdaptivePeerTemplates(body)
	default:
		return nil, errRemoteModelPayload
	}
}

func decodeAdaptiveJSON[T any](body []byte, source func(T) string) (T, error) {
	var payload T
	if err := json.Unmarshal(body, &payload); err != nil {
		var zero T
		return zero, errRemoteModelPayload
	}
	if source(payload) != federation.AdaptiveModelSource {
		var zero T
		return zero, errRemoteModelPayload
	}
	return payload, nil
}

func decodeRemoteAdaptivePolicies(body []byte) (*remoteAdaptiveData, error) {
	payload, err := decodeAdaptiveJSON(body, func(p federation.AdaptivePolicies) string { return p.Source })
	if err != nil {
		return nil, err
	}
	view, err := newRemoteAdaptivePoliciesView(payload)
	if err != nil {
		return nil, err
	}
	return &remoteAdaptiveData{Policies: &view}, nil
}

func decodeRemoteAdaptivePrefixSets(body []byte) (*remoteAdaptiveData, error) {
	payload, err := decodeAdaptiveJSON(body, func(p federation.AdaptivePrefixSets) string { return p.Source })
	if err != nil {
		return nil, err
	}
	return &remoteAdaptiveData{PrefixSets: &payload}, nil
}

func decodeRemoteAdaptiveASSets(body []byte) (*remoteAdaptiveData, error) {
	payload, err := decodeAdaptiveJSON(body, func(p federation.AdaptiveASSets) string { return p.Source })
	if err != nil {
		return nil, err
	}
	return &remoteAdaptiveData{ASSets: &payload}, nil
}

func decodeRemoteAdaptiveCommunities(body []byte) (*remoteAdaptiveData, error) {
	payload, err := decodeAdaptiveJSON(body, func(p federation.AdaptiveCommunities) string { return p.Source })
	if err != nil {
		return nil, err
	}
	return &remoteAdaptiveData{Communities: &payload}, nil
}

func decodeRemoteAdaptiveStaticRoutes(body []byte) (*remoteAdaptiveData, error) {
	payload, err := decodeAdaptiveJSON(body, func(p federation.AdaptiveStaticRoutes) string { return p.Source })
	if err != nil {
		return nil, err
	}
	view := remoteAdaptiveStaticsView{Blocks: make([]remoteAdaptiveStaticBlock, 0, len(payload.Blocks))}
	for _, block := range payload.Blocks {
		label := block.Name
		if label == "" {
			label = "Unnamed static protocol"
		}
		view.Blocks = append(view.Blocks, remoteAdaptiveStaticBlock{
			AdaptiveStaticBlock: block,
			Label:               label,
			EffectiveTable:      staticBlockEffectiveTable(block.Table, block.Family),
		})
	}
	return &remoteAdaptiveData{StaticRoutes: &view}, nil
}

func decodeRemoteAdaptivePeerTemplates(body []byte) (*remoteAdaptiveData, error) {
	payload, err := decodeAdaptiveJSON(body, func(p federation.AdaptivePeerTemplates) string { return p.Source })
	if err != nil {
		return nil, err
	}
	return &remoteAdaptiveData{PeerTemplates: &payload}, nil
}

func staticBlockEffectiveTable(table, family string) string {
	if table != "" {
		return table
	}
	switch family {
	case "ipv4":
		return "master4"
	case "ipv6":
		return "master6"
	}
	return ""
}
