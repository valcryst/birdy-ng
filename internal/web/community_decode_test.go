package web

import (
	"bytes"
	"database/sql"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

func TestDecodeCommunities(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.store.SaveSettings(store.Settings{
		RouterID: "192.0.2.1", LocalASN: sql.NullInt64{Int64: 64496, Valid: true},
		BirdSocketPath: "/run/bird/bird.ctl", ListenAddr: "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.CreateCommunityDef(store.CommunityDef{
		Name: "CUSTOMER_EU", Large: false, A: 65000, B: 100,
	}); err != nil {
		t.Fatal(err)
	}

	semantic, named := env.srv.routeCommunityLabels()
	got := decodeCommunities([]birdc.Community{
		{A: 65000, B: 100},                     // operator-named library entry
		{A: 65535, B: 666},                     // RFC 7999 well-known (also seeded, named BLACKHOLE)
		{A: 65535, B: 65281},                   // RFC 1997 well-known, not in the library
		{Large: true, A: 64496, B: 1, C: 1000}, // birdy FROM_UPSTREAM tag
		{Large: true, A: 64496, B: 2, C: 1},    // birdy RPKI_INVALID tag
		{A: 65001, B: 7},                       // unknown
	}, semantic, named)

	want := []commChip{
		{Text: "(65000, 100)", Name: "CUSTOMER_EU", Kind: "named"},
		// well-known meaning keeps its colour; the seeded name is shown
		{Text: "(65535, 666)", Name: "BLACKHOLE", Kind: "wellknown"},
		{Text: "(65535, 65281)", Name: "NO_EXPORT", Kind: "wellknown"},
		{Text: "(64496, 1, 1000)", Name: "FROM_UPSTREAM", Kind: "origin"},
		{Text: "(64496, 2, 1)", Name: "RPKI_INVALID", Kind: "rpki"},
		{Text: "(65001, 7)", Name: "", Kind: ""},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d chips, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("chip[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// The operator's own name for a value is shown as the label, but a well-known
// community keeps its operational colour so a blackhole still reads as one.
func TestDecodeCommunitiesNamePrefersOperatorKeepsColour(t *testing.T) {
	env := newTestEnv(t, false)
	// Give NO_EXPORT (not in the seed pack) the operator's own name.
	if _, err := env.store.CreateCommunityDef(store.CommunityDef{
		Name: "STAY_LOCAL", A: 65535, B: 65281,
	}); err != nil {
		t.Fatal(err)
	}
	semantic, named := env.srv.routeCommunityLabels()
	got := decodeCommunities([]birdc.Community{{A: 65535, B: 65281}}, semantic, named)
	if len(got) != 1 || got[0].Name != "STAY_LOCAL" || got[0].Kind != "wellknown" {
		t.Fatalf("operator name not shown with well-known colour: %+v", got)
	}
}

const adaptiveLookingGlassConf = `router id 10.99.0.1;
define FILE_TAG = (65001, 7);
define DROP_ALL = (65535, 666);
define HEX_TAG = (0xFDE9, /* between fields */ 0x9);
define COMMENT_TAG = (65001, # before value
  0xA);
define LARGE_HEX = (0xFDE9, /* fields */ 0x1, 0x0BB8);
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

func adaptiveLookingGlassEnv(t *testing.T) *testEnv {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, adaptiveLookingGlassConf)
	adoptValidAdaptiveConfig(t, env)
	if _, err := env.store.CreateCommunityDef(store.CommunityDef{Name: "NATIVE_OLD", A: 65001, B: 7}); err != nil {
		t.Fatal(err)
	}
	sabotageDB(t, env, "UPDATE settings SET local_asn = 64496 WHERE id = 1")
	env.fc.routes["protocol:AS702_SR3_V4"] = []birdc.RouteTable{{
		Name: "master4",
		Routes: []birdc.RouteEntry{{
			Network: "203.0.113.0/24", Protocol: "AS702_SR3_V4", Type: "unicast", Primary: true,
			Communities: []birdc.Community{
				{A: 65001, B: 7},
				{A: 65535, B: 666},
				{A: 65001, B: 9},
				{A: 65001, B: 10},
				{Large: true, A: 65001, B: 1, C: 3000},
				{Large: true, A: 65547, B: 1, C: 3000},
				{Large: true, A: 64496, B: 1, C: 1000},
			},
		}},
	}}
	return env
}

func TestAdaptiveLookingGlassCommunityLabelsUseConfigDefines(t *testing.T) {
	env := adaptiveLookingGlassEnv(t)
	page := env.do(t, http.MethodGet, "/lg?type=protocol&target=AS702_SR3_V4&all=1", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("GET /lg: %d", page.Code)
	}
	body := page.Body.String()
	for _, want := range []string{
		`<span class="chip comm-named" title="(65001, 7)"><b>FILE_TAG</b>`,
		`<span class="chip comm-wellknown" title="(65535, 666)"><b>DROP_ALL</b>`,
		`<span class="chip comm-named" title="(65001, 9)"><b>HEX_TAG</b>`,
		`<span class="chip comm-named" title="(65001, 10)"><b>COMMENT_TAG</b>`,
		`<span class="chip comm-named" title="(65001, 1, 3000)"><b>LARGE_HEX</b>`,
		`<span class="chip comm-origin" title="(65547, 1, 3000)"><b>FROM_CUSTOMER</b>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("adaptive looking glass lacks %q", want)
		}
	}
	for _, unwanted := range []string{"<b>NATIVE_OLD</b>", "<b>BLACKHOLE</b>", "<b>FROM_UPSTREAM</b>"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("adaptive looking glass carries stale native label %q", unwanted)
		}
	}
}

func TestAdaptiveLookingGlassConfigReadFailureLogsNoSecret(t *testing.T) {
	env := localPeerEnv(t)
	var logs bytes.Buffer
	env.srv.log = slog.New(slog.NewTextHandler(&logs, nil))
	writeAdaptiveFile(t, env.confPath, `router id 10.99.0.1;
protocol bgp LEAK {
  password "LG-LOG-CANARY-SECRET";
}
filter leak {
  case 1 {
    "LG-LOG-CANARY-SECRET" accept;
  }
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`)

	page := env.do(t, http.MethodGet, "/lg?type=protocol&target=AS702_SR3_V4&all=1", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("GET /lg: %d", page.Code)
	}
	if !strings.Contains(logs.String(), "could not read the config files for route community labels") {
		t.Errorf("the looking glass did not log the config read failure: %s", logs.String())
	}
	if strings.Contains(logs.String(), "LG-LOG-CANARY-SECRET") {
		t.Errorf("a config secret reached the log: %s", logs.String())
	}
}
