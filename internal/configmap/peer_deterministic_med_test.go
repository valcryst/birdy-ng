package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const deterministicMEDTemplate = "template bgp T {\n  deterministic med on;\n}\n\n"

func TestProjectDeterministicMEDReadsLiteralSwitchSpellings(t *testing.T) {
	tests := []struct {
		statement string
		want      string
	}{
		{"deterministic med;", "on"},
		{"deterministic med on;", "on"},
		{"deterministic med yes;", "on"},
		{"deterministic med true;", "on"},
		{"deterministic med off;", "off"},
		{"deterministic med no;", "off"},
		{"deterministic med false;", "off"},
	}
	for _, test := range tests {
		t.Run(test.statement, func(t *testing.T) {
			projection := projectSingleFile(t, "protocol bgp A {\n  neighbor 10.0.0.2 as 65001;\n  "+test.statement+"\n}\n")

			peer := projection.Peers[0]
			assertSessionValue(t, "deterministic med", peer.DeterministicMED, test.want, configmap.OriginLocal, "")
			requireEqual(t, "peer unsupported", len(peer.Unsupported), 0)
		})
	}
}

func TestProjectDeterministicMEDInheritsAndPeerOverrides(t *testing.T) {
	projection := projectSingleFile(t, deterministicMEDTemplate+
		"protocol bgp INHERIT from T {\n  neighbor 10.0.0.2 as 65001;\n}\n"+
		"protocol bgp OVERRIDE from T {\n  neighbor 10.0.0.3 as 65002;\n  deterministic med off;\n}\n")

	assertSessionValue(t, "template", projection.PeerTemplates[0].DeterministicMED, "on", configmap.OriginLocal, "")
	assertSessionValue(t, "inheriting peer", projection.Peers[0].DeterministicMED, "on", configmap.OriginInherited, "T")
	assertSessionValue(t, "overriding peer", projection.Peers[1].DeterministicMED, "off", configmap.OriginLocal, "")
}

func TestProjectDeterministicMEDKeepsUnreadableFormsUnsupported(t *testing.T) {
	projection := projectSingleFile(t, "protocol bgp A {\n  neighbor 10.0.0.2 as 65001;\n  deterministic med maybe;\n}\n")

	peer := projection.Peers[0]
	if peer.DeterministicMED.Origin != configmap.OriginUnsupported {
		t.Errorf("origin = %v, want OriginUnsupported", peer.DeterministicMED.Origin)
	}
	_ = findUnsupported(t, peer.Unsupported, "deterministic med maybe")
}

func TestApplyDraftWritesDeterministicMEDLosslessly(t *testing.T) {
	const peerHead = "protocol bgp A from T {\n  neighbor 10.0.0.2 as 65001; # keep\n"
	tests := []struct {
		name      string
		statement string
		value     bool
		want      string
	}{
		{"bare to off", "  deterministic med; # note\n", false, "  deterministic med off; # note\n"},
		{"on to off", "  deterministic med on;\n", false, "  deterministic med off;\n"},
		{"off to on", "  deterministic med off;\n", true, "  deterministic med on;\n"},
		{"yes to off", "  deterministic med yes;\n", false, "  deterministic med off;\n"},
		{"bare to on", "  deterministic med;\n", true, "  deterministic med on;\n"},
		{"added beside the template's", "", false, "  deterministic med off;\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			original := deterministicMEDTemplate + peerHead + test.statement + "}\n"
			parsed, root := parseConfigFiles(t, birdConf(original))

			candidate := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{{
				Name: "A", Kind: configmap.ChangeUpdate, DeterministicMED: pointer(test.value),
			}}})

			want := deterministicMEDTemplate + peerHead + test.want + "}\n"
			if got := candidate["bird.conf"]; got != want {
				t.Errorf("bird.conf after the draft:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestApplyDraftCreatesPeerWithDeterministicMED(t *testing.T) {
	parsed, root := parseConfigFiles(t, birdConf(deterministicMEDTemplate))

	candidate := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "A", Kind: configmap.ChangeCreate, Template: "T",
		Neighbor: pointer("10.0.0.2"), RemoteAS: pointer(int64(65001)), DeterministicMED: pointer(false),
	}}})

	parsedBack := projectSingleFile(t, candidate["bird.conf"])
	assertSessionValue(t, "deterministic med", parsedBack.Peers[0].DeterministicMED, "off", configmap.OriginLocal, "")
}

func TestApplyDraftRefusesADeterministicMEDStatementItCannotRewrite(t *testing.T) {
	files := birdConf("protocol bgp A {\n  neighbor 10.0.0.2 as 65001;\n  deterministic med on off;\n}\n")
	parsed, _ := parseConfigFiles(t, files)

	assertRefused(t, parsed, configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "A", Kind: configmap.ChangeUpdate, DeterministicMED: pointer(true),
	}}}, "the statement's shape is not the one birdy writes back")
}
