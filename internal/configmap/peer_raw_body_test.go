package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// rawBodyVerizon holds a template and the peer an edit addresses. The comment behind
// the peer's closing brace is there because a body edit must leave it where it stands.
const rawBodyVerizon = `template bgp verizon {
  multihop 2;
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.3 as 702;
  password "old-secret";
  passive;
} # staged from the 2024 review
`

func rawBodyFiles() map[string]string {
	return map[string]string{
		"bird.conf":    "include \"verizon.conf\";\n",
		"verizon.conf": rawBodyVerizon,
	}
}

func TestApplyDraftWritesRawPeerBodies(t *testing.T) {
	created := `  neighbor 10.77.3.9 as 3356;
  password "}";
  # } closes nothing
  ipv4 {
    import all;
    export all;
  };`
	runWriteCases(t, []writeCase{
		{
			// The braces inside the quoted password and the comment must not end the
			// block, and the body must arrive byte for byte.
			name:  "create from a template writes the body where the template stands",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS3356_SR3_V4", Kind: configmap.ChangeCreate, Template: "verizon", RawBody: &created,
			}}},
			want: map[string]string{
				"verizon.conf": rawBodyVerizon + `
protocol bgp AS3356_SR3_V4 from verizon {
  neighbor 10.77.3.9 as 3356;
  password "}";
  # } closes nothing
  ipv4 {
    import all;
    export all;
  };
}
`,
			},
		},
		{
			// The body is the whole content of the braces: a statement it leaves out
			// goes away, the head and the comment behind it stay, and a mask keeps the
			// secret the file holds.
			name:  "update replaces the body, keeping the head and a masked password",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate,
				RawBody: pointer("  neighbor 10.77.3.4 as 7020;\n  password \"********\";\n  hold time 90;"),
			}}},
			want: map[string]string{
				"verizon.conf": `template bgp verizon {
  multihop 2;
}

protocol bgp AS702_SR3_V4 from verizon {
  neighbor 10.77.3.4 as 7020;
  password "old-secret";
  hold time 90;
} # staged from the 2024 review
`,
			},
		},
	})
}

// A body the page shows must post back byte for byte: the edit form reads the block's
// body and saves it again while the operator changes nothing.
func TestApplyDraftWritesBackAnUnchangedPeerBody(t *testing.T) {
	parsed, root := parseConfigFiles(t, rawBodyFiles())

	body := peerBodyOf(t, parsed, "AS702_SR3_V4")
	candidate := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate, RawBody: &body,
	}}})

	if got := candidate["verizon.conf"]; got != rawBodyVerizon {
		t.Errorf("verizon.conf after the draft:\n%s\nwant the file unchanged:\n%s", got, rawBodyVerizon)
	}
}

func TestApplyDraftRefusesRawPeerBodyChanges(t *testing.T) {
	runRefusalCases(t, []refusalCase{
		{
			name:  "body that closes the block and opens another",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate,
				RawBody: pointer("  neighbor 10.77.3.3 as 702;\n}\nprotocol device {\n  scan time 10;"),
			}}},
			reason: "the body closes the block and writes outside it",
		},
		{
			name:  "body that leaves a block open",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate,
				RawBody: pointer("  ipv4 {\n    import all;"),
			}}},
			reason: "the body does not parse as statements inside the block",
		},
		{
			name:  "body beside a neighbor the draft also states",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate,
				RawBody: pointer("  neighbor 10.77.3.4 as 7020;"), Neighbor: pointer("10.77.3.5"),
			}}},
			reason: "a raw body carries the block's own statements, so a field beside it would write one of them twice",
		},
		{
			name:  "create whose body stands beside a role the draft also states",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS3356_SR3_V4", Kind: configmap.ChangeCreate, Template: "verizon",
				RawBody: pointer("  neighbor 10.77.3.9 as 3356;"), Role: pointer("customer"),
			}}},
			reason: "a raw body carries the block's own statements, so a field beside it would write one of them twice",
		},
		{
			name:  "rename beside a body",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS702_SR3_V4", Kind: configmap.ChangeUpdate,
				RawBody: pointer("  neighbor 10.77.3.4 as 7020;"), SetName: pointer("AS702_SR3_V4_NEW"),
			}}},
			reason: "a raw body edit keeps the block's name and its from clause, which stand outside the braces",
		},
		{
			name:  "create that posts a masked secret",
			files: birdConf("router id 10.99.0.1;\n"),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "AS3356_SR3_V4", Kind: configmap.ChangeCreate,
				RawBody: pointer("  neighbor 10.77.3.9 as 3356;\n  password \"********\";"),
			}}},
			reason: "enter a new value for any masked secret",
		},
		{
			name:  "body of a block that is a template",
			files: rawBodyFiles(),
			draft: configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "verizon", Kind: configmap.ChangeUpdate, RawBody: pointer("  multihop 3;"),
			}}},
			reason: "a raw body edits protocol bgp blocks; a template bgp block carries its own body editor",
		},
	})
}

// peerBodyOf reads the body the edit form shows, so the round-trip case posts back the
// code the file carries.
func peerBodyOf(t *testing.T, parsed *birdcfg.ParsedConfig, name string) string {
	t.Helper()
	for _, peer := range configmap.ProjectConfig(parsed).Peers {
		if peer.Name != name {
			continue
		}
		src, node, ok := configSourceNode(parsed, peer.Span)
		if !ok {
			t.Fatalf("the parsed config has no block at %s", peer.Span)
		}
		body, ok := configmap.PeerBodyText(src, node)
		if !ok {
			t.Fatalf("PeerBodyText reported no body for %s", peer.Span)
		}
		return body
	}
	t.Fatalf("the config declares no peer %s", name)
	return ""
}

func configSourceNode(parsed *birdcfg.ParsedConfig, span birdcfg.Span) (string, *birdcfg.Node, bool) {
	for _, file := range parsed.Files {
		if file.Source.Path != span.File {
			continue
		}
		for _, node := range file.Nodes {
			if node.Span == span {
				return file.Source.Text, node, true
			}
		}
	}
	return "", nil, false
}
