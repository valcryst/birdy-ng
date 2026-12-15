package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const bgpTemplateConfig = `template bgp transit {
  local as 65547;
  password "s3cret";
}
protocol bgp P from transit {
  neighbor 192.0.2.1 as 65001;
}
`

func TestApplyDraftWritesBGPTemplates(t *testing.T) {
	runWriteCases(t, []writeCase{
		{
			// The edit form only ever shows the mask, so saving it must keep the
			// stored password instead of writing the mask into the config.
			name:  "update keeps a masked password",
			files: birdConf(bgpTemplateConfig),
			draft: configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{{
				Name: "transit", Kind: configmap.ChangeUpdate,
				Body: "  local as 65547;\n  password \"" + birdcfg.MaskedSecret + "\";\n  multihop 2;",
			}}},
			want: birdConf(`template bgp transit {
  local as 65547;
  password "s3cret";
  multihop 2;
}
protocol bgp P from transit {
  neighbor 192.0.2.1 as 65001;
}
`),
		},
		{
			name:  "create with a parent lands at the end of the file",
			files: birdConf(bgpTemplateConfig),
			draft: configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{{
				Name: "child", Kind: configmap.ChangeCreate, Parent: "transit", Body: "  multihop 3;",
			}}},
			want: birdConf(bgpTemplateConfig + "\ntemplate bgp child from transit {\n  multihop 3;\n}\n"),
		},
	})
}

func TestApplyDraftRenamesABGPTemplateAndItsInheritors(t *testing.T) {
	const config = `template bgp transit {
  local as 65547;
  ipv4 { import all; export all; };
}

template bgp child from transit {
  multihop 2;
}

protocol bgp P from transit {
  neighbor 192.0.2.1 as 65001;
}
`
	target := "upstream"
	runWriteCases(t, []writeCase{
		{
			name:  "rename updates the declaration and every from clause",
			files: birdConf(config),
			draft: configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{{
				Name: "transit", Kind: configmap.ChangeUpdate, SetName: &target,
				Body: "  local as 65547;\n  ipv4 { import all; export all; };\n  multihop 3;",
			}}},
			want: birdConf(`template bgp upstream {
  local as 65547;
  ipv4 { import all; export all; };
  multihop 3;
}

template bgp child from upstream {
  multihop 2;
}

protocol bgp P from upstream {
  neighbor 192.0.2.1 as 65001;
}
`),
		},
	})
	runRefusalCases(t, []refusalCase{
		{
			name:   "the new name is already declared",
			files:  birdConf(config + "\ntemplate bgp upstream {\n  multihop 1;\n}\n"),
			draft:  configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{{Name: "transit", Kind: configmap.ChangeUpdate, SetName: &target}}},
			reason: "the config already declares this name",
		},
		{
			name:   "the old name appears outside a BGP head",
			files:  birdConf(config + "\ndefine PROTO_NAME = transit;\n"),
			draft:  configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{{Name: "transit", Kind: configmap.ChangeUpdate, SetName: &target}}},
			reason: "another statement of the config uses this name",
		},
		{
			name:   "a create carrying a rename",
			files:  birdConf(bgpTemplateConfig),
			draft:  configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{{Name: "copy", Kind: configmap.ChangeCreate, SetName: &target, Body: "  multihop 2;"}}},
			reason: "a create has no name to change",
		},
	})
}

func TestApplyDraftRefusesBGPTemplateChanges(t *testing.T) {
	template := func(draft configmap.BGPTemplateDraft) configmap.Draft {
		return configmap.Draft{BGPTemplates: []configmap.BGPTemplateDraft{draft}}
	}
	runRefusalCases(t, []refusalCase{
		{
			name:   "delete of a template a peer still uses",
			files:  birdConf(bgpTemplateConfig),
			draft:  template(configmap.BGPTemplateDraft{Name: "transit", Kind: configmap.ChangeDelete}),
			reason: "another statement of the config uses this name",
		},
		{
			name:   "create that copies a masked password",
			files:  birdConf(bgpTemplateConfig),
			draft:  template(configmap.BGPTemplateDraft{Name: "copy", Kind: configmap.ChangeCreate, Body: "  password \"" + birdcfg.MaskedSecret + "\";"}),
			reason: "enter a new value for any masked secret",
		},
		{
			name:   "body that closes the block early",
			files:  birdConf(bgpTemplateConfig),
			draft:  template(configmap.BGPTemplateDraft{Name: "transit", Kind: configmap.ChangeUpdate, Body: "  multihop 2;\n}\nprotocol device {"}),
			reason: "enter the options of one BGP template",
		},
	})
}
