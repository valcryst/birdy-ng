package web

import (
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const directNeighborConf = `define lan_prefixes = [ 192.0.2.0/24 ];

template direct t_connected {
  check link;
  ipv4 { import all; };
}

protocol direct connected from t_connected {
  interface "eth0", -"eth*", "*";  # keep the order
}
`

const directSADRConf = `ipv6 sadr table sadr_first sorted;
protocol direct source_specific {
  ipv6 sadr { export in 2001:db8::/32 from ::/0 all; export all; };
  debug all;
}
ipv6 sadr table sadr_second;
`

func TestDirectProtocolCardsFollowBIRDChannelRules(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	// The full fixture holds configs BIRD rejects, so only this part is checked.
	valid := filepath.Join(t.TempDir(), "sadr.conf")
	writeAdaptiveFile(t, valid, directSADRConf)
	assertBirdParses(t, valid)
	writeAdaptiveFile(t, filepath.Join(filepath.Dir(env.confPath), "bgp.d", "direct.conf"), `protocol direct plain {
  ipv4;
}
protocol direct orphan from nowhere {
}
protocol direct unbound {
  ipv6 sadr;
}
`+directSADRConf)
	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}

	cards := directProtocolCards(source.parsed)

	if len(cards) != 4 {
		t.Fatalf("cards = %+v, want 4", cards)
	}
	preference := infrastructureRow{Setting: "ipv4 preference", Value: "240", Source: sourceDefault}
	if !slices.Contains(cards[0].Rows, preference) {
		t.Errorf("rows = %+v, want %+v", cards[0].Rows, preference)
	}
	channel := infrastructureRow{Setting: "channel", Value: "unknown"}
	if !slices.Contains(cards[1].Rows, channel) {
		t.Errorf("rows without parent = %+v, want %+v", cards[1].Rows, channel)
	}
	if want := "The ipv6 sadr channel names no table and none is declared before it; BIRD rejects this."; cards[2].Problem != want {
		t.Errorf("problem = %q, want %q", cards[2].Problem, want)
	}
	if cards[3].Problem != "" {
		t.Errorf("problem = %q with a table declared before the channel", cards[3].Problem)
	}
	got := make(map[string]string)
	for _, row := range cards[3].Rows {
		got[row.Setting] = row.Value
	}
	for setting, want := range map[string]string{
		"ipv6 sadr table": "sadr_first", "ipv6 sadr export": "all",
		"ipv6 sadr export prefilter": "unknown", "debug all": "not read",
	} {
		if got[setting] != want {
			t.Errorf("%s = %q, want %q", setting, got[setting], want)
		}
	}
}

func TestAdaptiveDirectProtocolSurvivesNeighborEdit(t *testing.T) {
	env, drafts := newAdaptiveEnv(t)
	path := filepath.Join(filepath.Dir(env.confPath), "bgp.d", "direct.conf")
	writeAdaptiveFile(t, path, directNeighborConf)
	saveTestDraft(t, env, drafts, configmap.Draft{PrefixSets: []configmap.SetDraft{{
		Name: "lan_prefixes", Kind: configmap.ChangeUpdate, Entries: []string{"198.51.100.0/24"},
	}}})

	rec := env.do(t, http.MethodGet, "/internal/direct/2", nil)

	page := rec.Body.String()
	for _, want := range []string{"protocol direct connected from t_connected {", "# keep the order", "Inherited from t_connected"} {
		if !strings.Contains(page, want) {
			t.Errorf("GET /internal/direct/2 = %d, page lacks %q", rec.Code, want)
		}
	}
	if strings.Contains(page, "direct.conf:") {
		t.Error("the page names declaration lines")
	}
	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	candidate, blockers, err := env.srv.adaptiveViewCandidate(source)
	if err != nil || len(blockers) != 0 {
		t.Fatalf("candidate: %v %v", err, blockers)
	}
	var changed string
	for _, file := range candidate.parsed.Files {
		if filepath.Base(file.Source.Path) == "direct.conf" {
			changed = file.Source.Text
		}
	}
	_, unchangedTail, _ := strings.Cut(directNeighborConf, "\n")
	edited, tail, _ := strings.Cut(changed, "\n")
	if !strings.Contains(edited, "198.51.100.0/24") || tail != unchangedTail {
		t.Fatalf("candidate changes more than the define:\n%s", changed)
	}
	// Reopening the written file must give the same direct protocols.
	before := directProtocolCards(source.parsed)
	writeAdaptiveFile(t, path, changed)
	reopened, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	after := directProtocolCards(reopened.parsed)
	// The define above grew, so only the position may differ.
	for at := range before {
		before[at].span = birdcfg.Span{}
	}
	for at := range after {
		after[at].span = birdcfg.Span{}
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("direct protocols after reopen = %+v, want %+v", after, before)
	}
}
