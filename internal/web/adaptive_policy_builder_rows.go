package web

import (
	"strconv"

	"github.com/valcryst/birdy-ng/internal/store"
)

type policyLengthRow struct {
	peerOptionRow
	MaxInput, Max string
}

func policyOptionChoices(options []adaptivePolicyOption) []builderChoiceView {
	views := make([]builderChoiceView, 0, len(options))
	for _, option := range options {
		views = append(views, builderChoiceView{Value: option.Name, Label: option.Label})
	}
	return views
}

func (v adaptivePolicyBuilderView) selectRow(input, label, value, empty string, options []adaptivePolicyOption) peerOptionRow {
	return peerOptionRow{
		Input: input, Label: label, Value: value, EmptyChoice: empty, Width: "control-symbol",
		Choices: policyOptionChoices(options), Err: v.Errs[input],
	}
}

func (v adaptivePolicyBuilderView) switchRow(input, label string, on bool) peerOptionRow {
	row := peerOptionRow{
		Input: input, Label: label, EmptyChoice: "Off", Segmented: true,
		Choices: []builderChoiceView{{Value: "on", Label: "On"}}, Err: v.Errs[input],
	}
	if on {
		row.Value = "on"
	}
	return row
}

// numberRow leaves the field empty at 0, which is how these settings spell "not set".
func (v adaptivePolicyBuilderView) numberRow(input, label string, value int64, empty string) peerOptionRow {
	row := peerOptionRow{Input: input, Label: label, Empty: empty, Width: "control-number", Err: v.Errs[input]}
	if value != 0 {
		row.Value = strconv.FormatInt(value, 10)
	}
	return row
}

// familyField picks the control of the one address family an existing filter has. The other
// family's controls would post values the filter cannot hold.
func (v adaptivePolicyBuilderView) familyField(v4, v6 string) string {
	if v.FamilyV6 && !v.FamilyV4 {
		return v6
	}
	return v4
}

func (v adaptivePolicyBuilderView) familyPrefixes() []adaptivePolicyOption {
	if v.FamilyV6 && !v.FamilyV4 {
		return v.PrefixV6
	}
	return v.PrefixV4
}

func (v adaptivePolicyBuilderView) prefixRow(v4, v6, label, value4, value6, empty string) peerOptionRow {
	return v.selectRow(v.familyField(v4, v6), label, v.familyField(value4, value6), empty, v.familyPrefixes())
}

func (v adaptivePolicyBuilderView) BogonRow() peerOptionRow {
	row := v.prefixRow("bogonV4", "bogonV6", "Bogon prefixes", v.BogonV4, v.BogonV6, "No check")
	row.Hint = "Rejects routes inside this set."
	if v.Direction == store.DirExport {
		row.Hint = "Never announces routes inside this set."
	}
	return row
}

func (v adaptivePolicyBuilderView) AnnounceRows() []peerOptionRow {
	all := v.switchRow("announceEverything", "Full table", v.AnnounceEverything)
	all.Hint = "Only for customers buying transit."
	all.Help = "Announces every route not rejected by the bogon prefix check; no prefix set, role marker or community is needed. A full table toward an upstream or IX peer is a route leak."
	fallback := v.switchRow("announceDefault", "Default route", v.AnnounceDefault)
	fallback.Hint = "Announces the default route as well."
	own := v.prefixRow("announceV4", "announceV6", "Our prefixes", v.AnnounceV4, v.AnnounceV6, "None")
	own.Hint = "Announces routes inside this set."
	own.Help = "Announces routes whose prefix is in this set. An export policy accepts nothing unless a prefix set here, the default route, a role marker or a community match names it."
	return []peerOptionRow{own, fallback, all}
}

func (v adaptivePolicyBuilderView) LengthRow() policyLengthRow {
	low, high := v.MinLenV4, v.MaxLenV4
	row := policyLengthRow{MaxInput: v.familyField("maxLenV4", "maxLenV6")}
	row.Input, row.Label = v.familyField("minLenV4", "minLenV6"), "Prefix length"
	row.Hint, row.Help = "Shortest and longest accepted.", "Rejects routes whose prefix length is below the minimum or above the maximum. Leave both empty to skip the check."
	if v.FamilyV6 && !v.FamilyV4 {
		low, high = v.MinLenV6, v.MaxLenV6
		row.Help = "Rejects routes whose prefix length is below the minimum or above the maximum. Leave both empty to skip the check."
	}
	row.Err = v.Errs[v.familyField("lenV4", "lenV6")]
	if low != 0 || high != 0 {
		row.Value, row.Max = strconv.Itoa(low), strconv.Itoa(high)
	}
	return row
}

func (v adaptivePolicyBuilderView) DefaultRouteRow() peerOptionRow {
	row := v.selectRow("defaultRoute", "Default route", v.DefaultRoute, "No separate check", []adaptivePolicyOption{
		{Name: store.DefaultReject, Label: "Reject"},
		{Name: store.DefaultAccept, Label: "Skip length check"},
		{Name: store.DefaultOnly, Label: "Accept nothing else"},
	})
	row.Hint = "How the filter treats the default route."
	return row
}

func (v adaptivePolicyBuilderView) AcceptRows() []peerOptionRow {
	allow := v.prefixRow("acceptOnlyV4", "acceptOnlyV6", "Allow-list", v.AcceptOnlyV4, v.AcceptOnlyV6, "None")
	allow.Hint = "Rejects routes outside this set."
	origin := v.selectRow("originASSet", "Origin AS", v.OriginASSet, "Any", v.ASSets)
	origin.Hint = "Accepts only origins in this AS set."
	origin.Help = "Checks that the last AS in the AS path (bgp_path.last) is in this AS set. AS sets are managed under Library."
	blackhole := v.switchRow("acceptBlackhole", "Customer blackholing", v.AcceptBlackhole)
	blackhole.Hint = "RFC 7999, needs an allow-list."
	blackhole.Help = "Honours RFC 7999 blackhole requests: accepts a host route tagged 65535:666 as a discard. The allow-list must cover the host route, for example 192.0.2.0/24+; the prefix-length and ROV checks do not apply."
	return []peerOptionRow{allow, origin, blackhole}
}

func (v adaptivePolicyBuilderView) ROVRows() []peerOptionRow {
	mode := peerOptionRow{
		Input: "rov", Label: "Origin validation", EmptyChoice: "Off", Segmented: true, Err: v.Errs["rov"],
		Hint:    "Applies to invalid routes only.",
		Help:    "Uses roa_check() with bgp_path.last. Log tags invalid routes and keeps using them; Reject drops them. Invalid means a covering ROA exists but its ASN or max length does not match; routes without a covering ROA are unknown and never dropped.",
		Choices: []builderChoiceView{{Value: store.ROVLog, Label: "Log"}, {Value: store.ROVReject, Label: "Reject"}},
	}
	if v.ROV != store.ROVOff {
		mode.Value = v.ROV
	}
	tables := v.ROATablesV4
	if v.FamilyV6 && !v.FamilyV4 {
		tables = v.ROATablesV6
	}
	table := v.selectRow(v.familyField("roa4", "roa6"), "ROA table", v.familyField(v.ROA4, v.ROA6), "None", tables)
	table.Hint = "Required for Log and Reject."
	tag := v.communityRow("rovLogTag", "Tag for invalid routes", v.ROVLogTag)
	tag.Hint = "Required for Log, otherwise leave empty."
	return []peerOptionRow{mode, table, tag}
}

func (v adaptivePolicyBuilderView) communityRow(input, label, value string) peerOptionRow {
	return peerOptionRow{
		Input: input, Label: label, Value: value, Empty: "None", Width: "control-symbol", List: "community-names", Err: v.Errs[input],
		Help: "Standard community such as 64496:100, large community such as 64496:1:100, or the name of a community from the Library.",
	}
}

func (v adaptivePolicyBuilderView) ASPathRows() []peerOptionRow {
	loop := v.switchRow("rejectOwnAsn", "Reject own AS", v.RejectOwnASN)
	loop.Hint = "Drops routes with our AS in the path."
	local := v.numberRow("localASN", "Our AS number", v.LocalASN, "Not set")
	local.Hint = "Required for Reject own AS."
	reserved := v.selectRow("bogonASSet", "Reserved AS numbers", v.BogonASSet, "No check", v.ASSets)
	reserved.Hint = "Rejects paths containing an AS of this set."
	reserved.Help = "Rejects routes whose AS path contains any AS number in this set. If the peer itself uses a private AS in the set, every route from that peer is rejected."
	length := v.numberRow("maxAsPathLen", "Maximum path length", int64(v.MaxASPathLen), "No limit")
	length.Hint = "Up to 255."
	return []peerOptionRow{loop, local, reserved, length}
}

func (v adaptivePolicyBuilderView) LocalPrefRow() peerOptionRow {
	row := v.numberRow("setLocalPref", "Local preference", v.SetLocalPref, "Unchanged")
	row.Hint = "The higher value wins."
	return row
}

func (v adaptivePolicyBuilderView) MatchCommunityRow() peerOptionRow {
	row := v.communityRow("matchCommunity", "Reject by community", v.MatchCommunity)
	row.Hint = "Rejects routes carrying it."
	if v.Direction == store.DirExport {
		row.Label, row.Hint = "Announce by community", "Announces routes carrying it."
	}
	return row
}

func (v adaptivePolicyBuilderView) ClearCommunityRows() []peerOptionRow {
	standard := v.switchRow("clearCommunities", "Standard communities", v.ClearCommunities)
	large := v.switchRow("clearLargeCommunities", "Large communities", v.ClearLargeCommunities)
	return []peerOptionRow{standard, large}
}
