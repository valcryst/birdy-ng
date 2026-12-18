package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestApplyDraftWritesStaticBlocks(t *testing.T) {
	const namedConfig = `router id 192.0.2.1;

protocol static OLD4 {
  ipv4;
  route 192.0.2.0/24 via 192.0.2.1;
}

# keep between
protocol static OTHER6 {
  ipv6;
}
`
	parsed, root := parseConfigFiles(t, birdConf(namedConfig))
	block := configmap.StaticBlocks(parsed)[0]
	candidate := applyDraft(t, parsed, root, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeUpdate, File: block.File, FileHash: block.FileHash, Offset: block.Offset,
		Name: "NEW4", Block: "protocol static NEW4 {\n  ipv4;\n  route 192.0.2.0/24 blackhole;\n}",
	}}})
	wantNamed := with(namedConfig,
		"protocol static OLD4 {\n  ipv4;\n  route 192.0.2.0/24 via 192.0.2.1;\n}",
		"protocol static NEW4 {\n  ipv4;\n  route 192.0.2.0/24 blackhole;\n}")
	if got := candidate["bird.conf"]; got != wantNamed {
		t.Errorf("bird.conf after rename:\n%s\nwant:\n%s", got, wantNamed)
	}

	const anonymousConfig = `protocol static {
  ipv6;
  route 2001:db8::/48 unreachable;
}
`
	parsed, root = parseConfigFiles(t, birdConf(anonymousConfig))
	anonymous := configmap.StaticBlocks(parsed)[0]
	candidate = applyDraft(t, parsed, root, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeUpdate, File: anonymous.File, FileHash: anonymous.FileHash, Offset: anonymous.Offset,
		Name: "", Block: "protocol static {\n  ipv6;\n  route 2001:db8::/48 blackhole;\n}",
	}}})
	wantAnonymous := with(anonymousConfig, "route 2001:db8::/48 unreachable;", "route 2001:db8::/48 blackhole;")
	if got := candidate["bird.conf"]; got != wantAnonymous {
		t.Errorf("bird.conf after anonymous edit:\n%s\nwant:\n%s", got, wantAnonymous)
	}

	const deleteConfig = `router id 192.0.2.1;

protocol static GONE4 {
  ipv4;
}

protocol static KEEP6 {
  ipv6;
}
`
	parsed, root = parseConfigFiles(t, birdConf(deleteConfig))
	gone := configmap.StaticBlocks(parsed)[0]
	candidate = applyDraft(t, parsed, root, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeDelete, File: gone.File, FileHash: gone.FileHash, Offset: gone.Offset,
	}}})
	wantDelete := with(deleteConfig, "protocol static GONE4 {\n  ipv4;\n}\n\n", "")
	if got := candidate["bird.conf"]; got != wantDelete {
		t.Errorf("bird.conf after delete:\n%s\nwant:\n%s", got, wantDelete)
	}

	const includedConfig = "protocol static OLD4 {\n  ipv4;\n}\n"
	files := map[string]string{
		"bird.conf":   "include \"static.conf\";\nrouter id 192.0.2.1;\n",
		"static.conf": includedConfig,
	}
	newBlock := "protocol static NEW4 {\n  ipv4;\n  route 203.0.113.0/24 via 192.0.2.1;\n}"
	parsed, root = parseConfigFiles(t, files)
	candidate = applyDraft(t, parsed, root, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeCreate, File: "", Name: "NEW4", Block: newBlock,
	}}})
	if got, want := candidate["bird.conf"], files["bird.conf"]+"\n"+newBlock+"\n"; got != want {
		t.Errorf("bird.conf after create in entry:\n%s\nwant:\n%s", got, want)
	}
	if got := candidate["static.conf"]; got != includedConfig {
		t.Errorf("static.conf after create in entry = %q, want unchanged", got)
	}

	parsed, root = parseConfigFiles(t, files)
	loadedFile := configmap.StaticBlocks(parsed)[0].File
	candidate = applyDraft(t, parsed, root, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeCreate, File: loadedFile, Name: "NEW4", Block: newBlock,
	}}})
	if got, want := candidate["static.conf"], includedConfig+"\n"+newBlock+"\n"; got != want {
		t.Errorf("static.conf after create in loaded file:\n%s\nwant:\n%s", got, want)
	}

	const secretConfig = `protocol static SEC4 {
  ipv4;
  route 192.0.2.0/24 blackhole {
    password "old-secret";
  };
}
`
	parsed, root = parseConfigFiles(t, birdConf(secretConfig))
	secretBlock := configmap.StaticBlocks(parsed)[0]
	masked, err := birdcfg.MaskConfigSecrets(secretBlock.Code)
	if err != nil {
		t.Fatalf("MaskConfigSecrets: %v", err)
	}
	if !strings.Contains(masked, `"********"`) {
		t.Fatalf("masked block = %q, want the literal masked", masked)
	}
	updated := strings.Replace(masked, "blackhole", "unreachable", 1)
	candidate = applyDraft(t, parsed, root, configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
		Kind: configmap.ChangeUpdate, File: secretBlock.File, FileHash: secretBlock.FileHash,
		Offset: secretBlock.Offset, Name: "SEC4", Block: updated,
	}}})
	wantSecret := with(secretConfig, "blackhole", "unreachable")
	if got := candidate["bird.conf"]; got != wantSecret {
		t.Errorf("bird.conf after masked secret edit:\n%s\nwant:\n%s", got, wantSecret)
	}
}

func TestApplyDraftAppliesStaticBlockAndUnrelatedLegacyRouteTogether(t *testing.T) {
	const conf = `protocol static BLOCK4 {
  ipv4;
  route 192.0.2.0/24 via 192.0.2.1;
}

protocol static LEGACY4 {
  ipv4;
  route 198.51.100.0/24 blackhole;
}
`
	parsed, root := parseConfigFiles(t, birdConf(conf))
	block := configmap.StaticBlocks(parsed)[0]
	candidate := applyDraft(t, parsed, root, configmap.Draft{
		StaticBlocks: []configmap.StaticBlockDraft{{
			Kind: configmap.ChangeUpdate, File: block.File, FileHash: block.FileHash, Offset: block.Offset,
			Name: "BLOCK4", Block: "protocol static BLOCK4 {\n  ipv4;\n  route 192.0.2.0/24 blackhole;\n}",
		}},
		StaticRoutes: []configmap.StaticRouteDraft{{
			Protocol: "LEGACY4", Kind: configmap.ChangeUpdate,
			Prefix: "198.51.100.0/24", Action: configmap.StaticRouteVia, NextHop: "192.0.2.9",
		}},
	})
	want := with(conf,
		"route 192.0.2.0/24 via 192.0.2.1;", "route 192.0.2.0/24 blackhole;",
		"route 198.51.100.0/24 blackhole;", "route 198.51.100.0/24 via 192.0.2.9;")
	if got := candidate["bird.conf"]; got != want {
		t.Errorf("bird.conf after combined draft:\n%s\nwant:\n%s", got, want)
	}
}

func TestApplyDraftRefusesUnsafeStaticBlockChanges(t *testing.T) {
	const base = `router id 192.0.2.1;

protocol static OLD4 {
  ipv4;
  route 192.0.2.0/24 via 192.0.2.1;
}

protocol static NEW4 {
  ipv4;
}
`
	const flow = `protocol static FLOW4 {
  flow4;
  route flow4 {
    dst 10.0.0.0/8;
  };
}
`
	blockDraft := func(parsed *birdcfg.ParsedConfig, change configmap.StaticBlockDraft) configmap.Draft {
		blocks := configmap.StaticBlocks(parsed)
		change.File, change.FileHash, change.Offset = blocks[0].File, blocks[0].FileHash, blocks[0].Offset
		return configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{change}}
	}
	parsedBase, _ := parseConfigFiles(t, birdConf(base))
	parsedFlow, _ := parseConfigFiles(t, birdConf(flow))
	referencedBase, _ := parseConfigFiles(t, birdConf(base+"define KEEP = OLD4;\n"))

	cases := []struct {
		name   string
		parsed *birdcfg.ParsedConfig
		draft  configmap.Draft
		reason string
	}{
		{
			name:   "update of a flow block stays read-only",
			parsed: parsedFlow,
			draft:  blockDraft(parsedFlow, configmap.StaticBlockDraft{Kind: configmap.ChangeUpdate, Name: "FLOW4", Block: flow}),
			reason: "the config declares this static block for another BIRD static type, which the editor shows read-only",
		},
		{
			name:   "delete of a flow block stays read-only",
			parsed: parsedFlow,
			draft:  blockDraft(parsedFlow, configmap.StaticBlockDraft{Kind: configmap.ChangeDelete}),
			reason: "the config declares this static block for another BIRD static type, which the editor shows read-only",
		},
		{
			name:   "rename when the old name is referenced",
			parsed: referencedBase,
			draft: blockDraft(referencedBase, configmap.StaticBlockDraft{
				Kind: configmap.ChangeUpdate, Name: "RENAMED4",
				Block: "protocol static RENAMED4 {\n  ipv4;\n  route 192.0.2.0/24 via 192.0.2.1;\n}",
			}),
			reason: "another statement of the config uses this name",
		},
		{
			name:   "rename to a declared name",
			parsed: parsedBase,
			draft: blockDraft(parsedBase, configmap.StaticBlockDraft{
				Kind: configmap.ChangeUpdate, Name: "NEW4",
				Block: "protocol static NEW4 {\n  ipv4;\n  route 192.0.2.0/24 via 192.0.2.1;\n}",
			}),
			reason: "the config already declares this name",
		},
		{
			name:   "draft name and block head differ",
			parsed: parsedBase,
			draft: blockDraft(parsedBase, configmap.StaticBlockDraft{
				Kind: configmap.ChangeUpdate, Name: "OLD4",
				Block: "protocol static OTHER4 {\n  ipv4;\n  route 192.0.2.0/24 via 192.0.2.1;\n}",
			}),
			reason: "the block's name does not match the draft name",
		},
		{
			name:   "update without identity",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeUpdate, Name: "OLD4", Block: "protocol static OLD4 {\n  ipv4;\n}",
			}}},
			reason: "a static block draft needs the file, its digest and the byte offset of the block",
		},
		{
			name:   "update with a stale digest",
			parsed: parsedBase,
			draft: func() configmap.Draft {
				draft := blockDraft(parsedBase, configmap.StaticBlockDraft{
					Kind: configmap.ChangeUpdate, Name: "OLD4", Block: "protocol static OLD4 {\n  ipv4;\n}",
				})
				draft.StaticBlocks[0].FileHash = "stale"
				return draft
			}(),
			reason: "the config no longer matches the static block at this file and offset",
		},
		{
			name:   "update at an offset inside no block",
			parsed: parsedBase,
			draft: func() configmap.Draft {
				draft := blockDraft(parsedBase, configmap.StaticBlockDraft{
					Kind: configmap.ChangeUpdate, Name: "OLD4", Block: "protocol static OLD4 {\n  ipv4;\n}",
				})
				draft.StaticBlocks[0].Offset++
				return draft
			}(),
			reason: "the config no longer matches the static block at this file and offset",
		},
		{
			name:   "two drafts for one block",
			parsed: parsedBase,
			draft: func() configmap.Draft {
				draft := blockDraft(parsedBase, configmap.StaticBlockDraft{
					Kind: configmap.ChangeUpdate, Name: "OLD4", Block: "protocol static OLD4 {\n  ipv4;\n}",
				})
				second := draft.StaticBlocks[0]
				draft.StaticBlocks = append(draft.StaticBlocks, second)
				return draft
			}(),
			reason: "the draft changes the same object twice",
		},
		{
			name:   "delete carrying a name",
			parsed: parsedBase,
			draft: blockDraft(parsedBase, configmap.StaticBlockDraft{
				Kind: configmap.ChangeDelete, Name: "OLD4",
			}),
			reason: "a delete carries no name",
		},
		{
			name:   "delete carrying block source",
			parsed: parsedBase,
			draft: blockDraft(parsedBase, configmap.StaticBlockDraft{
				Kind: configmap.ChangeDelete, Block: "protocol static OLD4 {\n  ipv4;\n}",
			}),
			reason: "a delete carries no block source",
		},
		{
			name:   "create with a declared name",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeCreate, Name: "OLD4", Block: "protocol static OLD4 {\n  ipv4;\n}",
			}}},
			reason: "the config already declares this name",
		},
		{
			name:   "create in a file the config did not parse",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeCreate, File: "/elsewhere.conf", Name: "FRESH4",
				Block: "protocol static FRESH4 {\n  ipv4;\n}",
			}}},
			reason: "a create needs the path of a file the config parsed",
		},
		{
			name:   "create whose block writes another top-level statement",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeCreate, Name: "FRESH4",
				Block: "protocol static FRESH4 {\n  ipv4;\n}\nprotocol static EVIL4 {\n  ipv4;\n}",
			}}},
			reason: "the block writes outside one protocol static block",
		},
		{
			name:   "create whose block carries an include",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeCreate, Name: "FRESH4",
				Block: "protocol static FRESH4 {\n  ipv4;\n  include \"elsewhere.conf\";\n}",
			}}},
			reason: "the block carries an include, which the draft does not allow",
		},
		{
			name:   "create with a masked secret and no literal to restore",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeCreate, Name: "FRESH4",
				Block: "protocol static FRESH4 {\n  ipv4;\n  route 10.0.0.0/8 blackhole {\n    password \"********\";\n  };\n}",
			}}},
			reason: "enter a new value for any masked secret",
		},
		{
			name:   "create of another static type",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeCreate, Name: "FLOW4",
				Block: "protocol static FLOW4 {\n  flow4;\n  route flow4 {\n    dst 10.0.0.0/8;\n  };\n}",
			}}},
			reason: "the config declares this static block for another BIRD static type, which the editor shows read-only",
		},
		{
			name:   "create whose block does not parse",
			parsed: parsedBase,
			draft: configmap.Draft{StaticBlocks: []configmap.StaticBlockDraft{{
				Kind: configmap.ChangeCreate, Name: "FRESH4",
				Block: "protocol static FRESH4 {\n  ipv4;\n  route 192.0.2.0/24 blackhole;",
			}}},
			reason: "the block does not parse as one protocol static block",
		},
		{
			name:   "static block and legacy route change one protocol",
			parsed: parsedBase,
			draft: func() configmap.Draft {
				draft := blockDraft(parsedBase, configmap.StaticBlockDraft{
					Kind: configmap.ChangeUpdate, Name: "OLD4",
					Block: "protocol static OLD4 {\n  ipv4;\n  route 192.0.2.0/24 blackhole;\n}",
				})
				draft.StaticRoutes = []configmap.StaticRouteDraft{{
					Protocol: "OLD4", Kind: configmap.ChangeUpdate,
					Prefix: "192.0.2.0/24", Action: configmap.StaticRouteProhibit,
				}}
				return draft
			}(),
			reason: "the draft changes the same object twice",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			assertRefused(t, test.parsed, test.draft, test.reason)
		})
	}
}
