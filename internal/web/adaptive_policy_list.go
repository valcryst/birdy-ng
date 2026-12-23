package web

import (
	"net/http"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	policiesTabFilters   = "filters"
	policiesTabFunctions = "functions"
)

const adaptiveFilterKind = "CUSTOM"

type adaptivePolicyRow struct {
	Name  string
	Kind  string
	Users []adaptivePolicyPeerUse
	// ReadOnlyReason names why no draft can address this row; empty when the name
	// is declared exactly once.
	ReadOnlyReason string
	// PendingEdit and PendingRemoval mark what a pending draft stages; the files
	// still declare the filter as it stands.
	PendingEdit    bool
	PendingRemoval bool
	PendingCreate  bool
}

// Each table needs its own offset parameter so paging one does not move another.
type adaptivePolicySection struct {
	Title string
	Param string
	Rows  []adaptivePolicyRow
	Pager Pager
}

type adaptivePoliciesView struct {
	Active    string
	ReadOnly  bool
	Flash     string
	Err       string
	Ownership string
	CanEdit   bool
	Sections  []adaptivePolicySection
	Functions []adaptiveFunctionRow
	Pager     Pager
	Draft     *adaptiveDraftStatus
	DraftErr  string
	DraftView string
}

func (v adaptivePoliciesView) HasFilters() bool {
	for _, section := range v.Sections {
		if len(section.Rows) != 0 {
			return true
		}
	}
	return false
}

func (s *Server) handleAdaptivePoliciesList(w http.ResponseWriter, r *http.Request) {
	v := adaptivePoliciesView{
		Active:   "policies/" + tabParam(r, policiesTabFilters, policiesTabFunctions),
		ReadOnly: s.readOnly, Flash: s.flashMsg(w, r),
	}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		v.Err = err.Error()
		render(w, s.log, "adaptive_policies.html", v)
		return
	}
	state := adaptiveAuthorship(source)
	v.Ownership = state.String()
	held, err := s.readAdaptiveObjectDraft(source)
	if err != nil {
		v.DraftErr = err.Error()
	}
	if held.Present {
		v.Draft = &held.Status
	}
	v.DraftView = held.Status.ViewToken
	v.CanEdit = !v.ReadOnly && err == nil && adaptiveObjectRefusal(v.Draft) == ""
	if v.Active == "policies/functions" {
		v.Functions = pageModelRowsRecovering(r, "offset", adaptiveFunctionRows(source.parsed, held.Pending), &v.Pager)
	} else {
		v.Sections = pagedPolicySections(r, adaptivePolicySections(source, held.Pending))
	}
	render(w, s.log, "adaptive_policies.html", v)
}

func pagedPolicySections(r *http.Request, sections []adaptivePolicySection) []adaptivePolicySection {
	for at := range sections {
		sections[at].Rows = pageModelRowsRecovering(r, sections[at].Param, sections[at].Rows, &sections[at].Pager)
	}
	return sections
}

// A named filter declares no direction of its own; these sections state only where
// peers currently assign it.
func adaptivePolicySections(source adaptiveConfig, pending configmap.Draft) []adaptivePolicySection {
	projection := configmap.ProjectConfig(source.parsed)
	users := adaptivePolicyUsers(projection, pending, adaptiveFilterDirections...)
	imports := adaptivePolicyUsers(projection, pending, "import")
	exports := adaptivePolicyUsers(projection, pending, "export")
	pipeImports, pipeExports := adaptivePipeUsers(source.parsed)
	mergePolicyUsers(imports, pipeImports)
	mergePolicyUsers(exports, pipeExports)
	mergePolicyUsers(users, pipeImports)
	mergePolicyUsers(users, pipeExports)
	sections := []adaptivePolicySection{
		{Title: "Used on import only", Param: "offset"},
		{Title: "Used on export only", Param: "eoffset"},
		{Title: "Used in both directions", Param: "boffset"},
		{Title: "Unused", Param: "uoffset"},
	}
	for _, row := range adaptivePolicyRows(projection, pending, users) {
		at := policySectionIndex(len(imports[row.Name]) != 0, len(exports[row.Name]) != 0)
		sections[at].Rows = append(sections[at].Rows, row)
	}
	return sections
}

const (
	sectionImportOnly = iota
	sectionExportOnly
	sectionBoth
	sectionUnused
)

func policySectionIndex(imported, exported bool) int {
	switch {
	case imported && exported:
		return sectionBoth
	case imported:
		return sectionImportOnly
	case exported:
		return sectionExportOnly
	}
	return sectionUnused
}

// adaptivePolicyRows lists every named filter the files declare. A name declared
// twice stays one row per declaration and carries the reason no draft can address
// it, because a removal names a filter and the updater refuses the double.
func adaptivePolicyRows(projection *configmap.Projection, pending configmap.Draft,
	users map[string][]adaptivePolicyPeerUse) []adaptivePolicyRow {
	policies := projection.Policies
	declared := make(map[string]int, len(policies))
	for _, policy := range policies {
		declared[policy.Name]++
	}
	staged := stagedPolicies(pending)
	rows := make([]adaptivePolicyRow, 0, len(policies))
	for _, policy := range policies {
		row := adaptivePolicyRow{Name: policy.Name, Kind: adaptiveFilterKind, Users: users[policy.Name]}
		if declared[policy.Name] > 1 {
			row.ReadOnlyReason = adaptivePolicyDuplicateProblem(policy.Name)
		}
		if change, changed := staged[policy.Name]; changed {
			row.PendingEdit = change.Kind == configmap.ChangeUpdate
			row.PendingRemoval = change.Kind == configmap.ChangeDelete
		}
		rows = append(rows, row)
	}
	for _, change := range pending.Policies {
		if change.Kind == configmap.ChangeCreate && declared[change.Name] == 0 {
			rows = append(rows, adaptivePolicyRow{Name: change.Name, Kind: adaptiveFilterKind, PendingCreate: true, Users: users[change.Name]})
		}
	}
	return rows
}
