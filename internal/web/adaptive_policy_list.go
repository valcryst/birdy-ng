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

type adaptivePoliciesView struct {
	Active    string
	ReadOnly  bool
	Flash     string
	Err       string
	Ownership string
	CanEdit   bool
	Filters   []adaptivePolicyRow
	Functions []adaptiveFunctionRow
	Pager     Pager
	Draft     *adaptiveDraftStatus
	DraftErr  string
	DraftView string
}

func (v adaptivePoliciesView) HasFilters() bool {
	return len(v.Filters) != 0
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
		v.Filters = pageModelRowsRecovering(r, "offset", adaptivePolicyFilterRows(source, held.Pending), &v.Pager)
	}
	render(w, s.log, "adaptive_policies.html", v)
}

type adaptivePolicyUsage struct {
	users   map[string][]adaptivePolicyPeerUse
	imports map[string][]adaptivePolicyPeerUse
	exports map[string][]adaptivePolicyPeerUse
}

// The named filter itself carries no direction; users come from channel and pipe
// assignments in either direction. Imports and exports remain only for the
// federation payload older readers still classify.
func adaptivePolicyUsageData(source adaptiveConfig, projection *configmap.Projection,
	pending configmap.Draft) adaptivePolicyUsage {
	usage := adaptivePolicyUsage{
		users:   adaptivePolicyUsers(projection, pending, adaptiveFilterDirections...),
		imports: adaptivePolicyUsers(projection, pending, "import"),
		exports: adaptivePolicyUsers(projection, pending, "export"),
	}
	pipeImports, pipeExports := adaptivePipeUsers(source.parsed)
	mergePolicyUsers(usage.imports, pipeImports)
	mergePolicyUsers(usage.exports, pipeExports)
	mergePolicyUsers(usage.users, pipeImports)
	mergePolicyUsers(usage.users, pipeExports)
	return usage
}

func adaptivePolicyFilterRows(source adaptiveConfig, pending configmap.Draft) []adaptivePolicyRow {
	projection := configmap.ProjectConfig(source.parsed)
	usage := adaptivePolicyUsageData(source, projection, pending)
	return adaptivePolicyRows(projection, pending, usage.users)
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
