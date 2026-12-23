package web

import (
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/federation"
	"github.com/valcryst/birdy-ng/internal/store"
)

const (
	adaptiveModelNativeMessage            = "This Birdy runs in native mode; the adaptive read view reads its config files only in adaptive mode."
	adaptiveModelUnreadableMessage        = "The target cannot read its config files; review them on the target."
	adaptiveModelUnknownCollectionMessage = "This Birdy has no adaptive model collection with that name."
	adaptiveModelConfigModeUnreadable     = "The target could not read its config mode."
)

// handleAdaptiveModelAPI serves the read-only adaptive config-file views and
// never sends filter or function bodies, parser diagnostics or peer credentials.
func (s *Server) handleAdaptiveModelAPI(w http.ResponseWriter, r *http.Request) {
	collection := r.PathValue("collection")
	if _, ok := federation.AdaptiveModelCollectionPath(collection); !ok {
		writeJSONError(w, http.StatusNotFound, adaptiveModelUnknownCollectionMessage)
		return
	}
	if !s.serveAdaptiveModelContract(w) {
		return
	}
	source, err := s.readAdaptiveConfig()
	if err != nil {
		// Parser diagnostics can quote config lines, which may hold session secrets.
		s.log.Warn("cannot read the config files for the adaptive model read", "collection", collection)
		writeJSONError(w, http.StatusConflict, adaptiveModelUnreadableMessage)
		return
	}
	switch collection {
	case "policies":
		writeJSON(w, adaptiveModelPolicies(source))
	case "prefix-sets":
		writeJSON(w, s.adaptiveModelPrefixSets(source))
	case "as-sets":
		writeJSON(w, s.adaptiveModelASSets(source))
	case "communities":
		writeJSON(w, s.adaptiveModelCommunities(source))
	case "static-routes":
		writeJSON(w, adaptiveModelStaticRoutes(source))
	case "peer-templates":
		writeJSON(w, adaptiveModelPeerTemplates(source))
	case "rpki":
		writeJSON(w, s.adaptiveModelRPKI(source))
	case "bmp":
		writeJSON(w, s.adaptiveModelBMP(source))
	default:
		s.log.Error("no adaptive model builder for collection", "collection", collection)
		writeJSONError(w, http.StatusNotFound, adaptiveModelUnknownCollectionMessage)
	}
}

// serveAdaptiveModelContract refuses a native-mode target instead of reading files
// that are not its source of truth.
func (s *Server) serveAdaptiveModelContract(w http.ResponseWriter) bool {
	mode, err := s.configMode()
	if err != nil {
		s.log.Error("cannot read the config mode for the adaptive model read", "error", err)
		writeJSONError(w, http.StatusInternalServerError, adaptiveModelConfigModeUnreadable)
		return false
	}
	if mode != store.ConfigModeAdaptive {
		writeJSONError(w, http.StatusConflict, adaptiveModelNativeMessage)
		return false
	}
	return true
}

func adaptiveModelPolicies(source adaptiveConfig) federation.AdaptivePolicies {
	payload := federation.AdaptivePolicies{
		Source:    federation.AdaptiveModelSource,
		Filters:   make([]federation.AdaptivePolicyFilterRow, 0),
		Functions: make([]federation.AdaptivePolicyFunctionRow, 0),
	}
	pending := configmap.Draft{}
	projection := configmap.ProjectConfig(source.parsed)
	usage := adaptivePolicyUsageData(source, projection, pending)
	for _, row := range adaptivePolicyRows(projection, pending, usage.users) {
		users := make([]string, 0, len(row.Users))
		for _, user := range row.Users {
			users = append(users, user.Name)
		}
		payload.Filters = append(payload.Filters, federation.AdaptivePolicyFilterRow{
			Name: row.Name, Kind: row.Kind, Section: adaptiveModelFilterSection(usage, row.Name), Users: users,
		})
	}
	for _, row := range adaptiveFunctionRows(source.parsed, configmap.Draft{}) {
		users := make([]string, 0, len(row.Users))
		for _, user := range row.Users {
			users = append(users, user.Label)
		}
		payload.Functions = append(payload.Functions, federation.AdaptivePolicyFunctionRow{
			Name: row.Name, Users: users,
		})
	}
	return payload
}

func adaptiveModelFilterSection(usage adaptivePolicyUsage, name string) string {
	imported := len(usage.imports[name]) != 0
	exported := len(usage.exports[name]) != 0
	switch {
	case imported && exported:
		return "both"
	case imported:
		return "import"
	case exported:
		return "export"
	default:
		return "unused"
	}
}

func (s *Server) adaptiveModelPrefixSets(source adaptiveConfig) federation.AdaptivePrefixSets {
	sets := configmap.ProjectConfig(source.parsed).PrefixSets
	payload := federation.AdaptivePrefixSets{
		Source: federation.AdaptiveModelSource,
		Sets:   make([]federation.AdaptivePrefixSetRow, 0, len(sets)),
	}
	for _, set := range sets {
		payload.Sets = append(payload.Sets, federation.AdaptivePrefixSetRow{
			Name: set.Name, Entries: len(set.Entries), Where: s.adaptiveModelLocation(set.Span),
		})
	}
	return payload
}

func (s *Server) adaptiveModelASSets(source adaptiveConfig) federation.AdaptiveASSets {
	sets := configmap.ProjectConfig(source.parsed).ASSets
	payload := federation.AdaptiveASSets{
		Source: federation.AdaptiveModelSource,
		Sets:   make([]federation.AdaptiveASSetRow, 0, len(sets)),
	}
	for _, set := range sets {
		payload.Sets = append(payload.Sets, federation.AdaptiveASSetRow{
			Name: set.Name, Members: len(set.Entries), Where: s.adaptiveModelLocation(set.Span),
		})
	}
	return payload
}

func (s *Server) adaptiveModelCommunities(source adaptiveConfig) federation.AdaptiveCommunities {
	communities := configmap.ProjectConfig(source.parsed).Communities
	payload := federation.AdaptiveCommunities{
		Source:      federation.AdaptiveModelSource,
		Communities: make([]federation.AdaptiveCommunityRow, 0, len(communities)),
	}
	for _, community := range communities {
		payload.Communities = append(payload.Communities, federation.AdaptiveCommunityRow{
			Name:  community.Name,
			Value: community.Value.Value,
			Where: s.adaptiveModelLocation(community.Span),
		})
	}
	return payload
}

func adaptiveModelStaticRoutes(source adaptiveConfig) federation.AdaptiveStaticRoutes {
	blocks := configmap.StaticBlocks(source.parsed)
	payload := federation.AdaptiveStaticRoutes{
		Source: federation.AdaptiveModelSource,
		Blocks: make([]federation.AdaptiveStaticBlock, 0, len(blocks)),
	}
	for _, block := range blocks {
		row := federation.AdaptiveStaticBlock{
			Name: block.Name, Family: block.Family, Table: block.Table, ReadOnly: block.ReadOnly,
			Routes: make([]federation.AdaptiveStaticRouteRow, 0, len(block.Routes)),
		}
		for _, route := range block.Routes {
			row.Routes = append(row.Routes, federation.AdaptiveStaticRouteRow{
				Prefix: route.Prefix, Clause: birdcfg.RedactConfigSecrets(route.Clause),
			})
		}
		payload.Blocks = append(payload.Blocks, row)
	}
	return payload
}

func adaptiveModelPeerTemplates(source adaptiveConfig) federation.AdaptivePeerTemplates {
	rows := adaptivePeerTemplateRows(configmap.ProjectConfig(source.parsed))
	payload := federation.AdaptivePeerTemplates{
		Source:    federation.AdaptiveModelSource,
		Templates: make([]federation.AdaptivePeerTemplateRow, 0, len(rows)),
	}
	for _, row := range rows {
		template := federation.AdaptivePeerTemplateRow{
			Name: row.Name, Parent: row.Parent,
			Channels: adaptiveModelTemplateChannels(row.Channels),
			Peers:    make([]string, 0, len(row.Peers)),
		}
		for _, peer := range row.Peers {
			template.Peers = append(template.Peers, peer.Name)
		}
		payload.Templates = append(payload.Templates, template)
	}
	return payload
}

func adaptiveModelTemplateChannels(channels []configmap.Channel) []federation.AdaptiveTemplateChannelRow {
	rows := make([]federation.AdaptiveTemplateChannelRow, 0, len(channels))
	for _, channel := range channels {
		rows = append(rows, federation.AdaptiveTemplateChannelRow{
			Family: channel.Family,
			Import: adaptiveModelChannelPolicy(channel.Import),
			Export: adaptiveModelChannelPolicy(channel.Export),
		})
	}
	return rows
}

func adaptiveModelChannelPolicy(filter configmap.ChannelFilter) string {
	switch filter.Mode {
	case configmap.FilterNamed:
		return filter.Name
	case configmap.FilterAll:
		return "all"
	case configmap.FilterNone:
		return "none"
	case configmap.FilterInline:
		return "inline"
	default:
		return ""
	}
}

func (s *Server) adaptiveModelLocation(span birdcfg.Span) string {
	path, err := birdcfg.ConfigRelativePath(s.configDir(), span.File)
	if err != nil {
		path = filepath.Base(span.File)
	}
	if span.Start.Line == 0 {
		return path
	}
	return fmt.Sprintf("%s:%d", path, span.Start.Line)
}
