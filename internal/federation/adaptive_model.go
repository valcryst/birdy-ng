package federation

import (
	"context"
	"fmt"
)

// AdaptiveModelSource marks every adaptive config-file view so a reader can
// reject a native model answer or an unrelated JSON object.
const AdaptiveModelSource = "adaptive"

type AdaptiveModelCollection struct {
	Name string
	Path string
}

// AdaptiveModelCollections is the whitelist of read-only adaptive config-file
// views; the native ModelCollections keep their own paths and store-backed meaning.
var AdaptiveModelCollections = [...]AdaptiveModelCollection{
	{Name: "policies", Path: "/api/adaptive/model/policies"},
	{Name: "prefix-sets", Path: "/api/adaptive/model/prefix-sets"},
	{Name: "as-sets", Path: "/api/adaptive/model/as-sets"},
	{Name: "communities", Path: "/api/adaptive/model/communities"},
	{Name: "static-routes", Path: "/api/adaptive/model/static-routes"},
	{Name: "peer-templates", Path: "/api/adaptive/model/peer-templates"},
	{Name: "rpki", Path: "/api/adaptive/model/rpki"},
	{Name: "bmp", Path: "/api/adaptive/model/bmp"},
}

// AdaptiveModelCollectionPath resolves an adaptive view path by name, never a caller-supplied path.
func AdaptiveModelCollectionPath(collection string) (string, bool) {
	for _, c := range AdaptiveModelCollections {
		if c.Name == collection {
			return c.Path, true
		}
	}
	return "", false
}

// AdaptivePolicies carries no filter code, so a custom body cannot ride off the
// target.
type AdaptivePolicies struct {
	Source    string                      `json:"source"`
	Filters   []AdaptivePolicyFilterRow   `json:"filters"`
	Functions []AdaptivePolicyFunctionRow `json:"functions"`
}

type AdaptivePolicyFilterRow struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Section string   `json:"section"`
	Users   []string `json:"users"`
}

type AdaptivePolicyFunctionRow struct {
	Name  string   `json:"name"`
	Users []string `json:"users"`
}

type AdaptivePrefixSets struct {
	Source string                 `json:"source"`
	Sets   []AdaptivePrefixSetRow `json:"sets"`
}

type AdaptivePrefixSetRow struct {
	Name    string `json:"name"`
	Entries int    `json:"entries"`
	Where   string `json:"where,omitempty"`
}

type AdaptiveASSets struct {
	Source string             `json:"source"`
	Sets   []AdaptiveASSetRow `json:"sets"`
}

type AdaptiveASSetRow struct {
	Name    string `json:"name"`
	Members int    `json:"members"`
	Where   string `json:"where,omitempty"`
}

type AdaptiveCommunities struct {
	Source      string                 `json:"source"`
	Communities []AdaptiveCommunityRow `json:"communities"`
}

// AdaptiveCommunityRow keeps Value in the config's own spelling.
type AdaptiveCommunityRow struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Where string `json:"where,omitempty"`
}

type AdaptiveStaticRoutes struct {
	Source string                `json:"source"`
	Blocks []AdaptiveStaticBlock `json:"blocks"`
}

type AdaptiveStaticBlock struct {
	Name     string                   `json:"name"`
	Family   string                   `json:"family,omitempty"`
	Table    string                   `json:"table,omitempty"`
	ReadOnly bool                     `json:"readOnly,omitempty"`
	Routes   []AdaptiveStaticRouteRow `json:"routes"`
}

// AdaptiveStaticRouteRow carries Clause redacted before it leaves the target.
type AdaptiveStaticRouteRow struct {
	Prefix string `json:"prefix"`
	Clause string `json:"clause"`
}

type AdaptivePeerTemplates struct {
	Source    string                    `json:"source"`
	Templates []AdaptivePeerTemplateRow `json:"templates"`
}

type AdaptivePeerTemplateRow struct {
	Name     string                       `json:"name"`
	Parent   string                       `json:"parent,omitempty"`
	Channels []AdaptiveTemplateChannelRow `json:"channels"`
	Peers    []string                     `json:"peers"`
}

// AdaptiveTemplateChannelRow keeps Import and Export as a policy name, "all",
// "none", "inline" or empty.
type AdaptiveTemplateChannelRow struct {
	Family string `json:"family"`
	Import string `json:"import,omitempty"`
	Export string `json:"export,omitempty"`
}

// FetchAdaptiveModel returns ErrNotOffered for a target that predates this view.
func (c Client) FetchAdaptiveModel(ctx context.Context, collection string) ([]byte, error) {
	path, ok := AdaptiveModelCollectionPath(collection)
	if !ok {
		return nil, fmt.Errorf("remote Birdy does not serve the adaptive model collection %q", collection)
	}
	return c.getJSONAnswer(ctx, path, maxModelBytes, "adaptive model "+collection, readRefusal)
}
