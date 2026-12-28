package lookup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseQuery(t *testing.T) {
	for text, want := range map[string]struct {
		kind Kind
		text string
		set  string
	}{
		"64500":                  {KindAS, "AS64500", ""},
		" as64500 ":              {KindAS, "AS64500", ""},
		"as-example":             {KindASSet, "AS-EXAMPLE", "AS-EXAMPLE"},
		"AS64500:AS-CUSTOMERS":   {KindASSet, "AS64500:AS-CUSTOMERS", "AS64500:AS-CUSTOMERS"},
		"AS-EXAMPLE:AS64500":     {KindASSet, "AS-EXAMPLE:AS64500", "AS-EXAMPLE:AS64500"},
		"RIPE::AS-EXAMPLE":       {KindASSet, "RIPE::AS-EXAMPLE", "AS-EXAMPLE"},
		"192.0.2.7/24":           {KindPrefix, "192.0.2.0/24", ""},
		"192.0.2.7":              {KindPrefix, "192.0.2.7/32", ""},
		"2001:db8::/32":          {KindPrefix, "2001:db8::/32", ""},
		"0":                      {},
		"AS4294967296":           {},
		"":                       {},
		"EXAMPLE":                {},
		"AS64500:AS64501":        {},
		"-AS-EXAMPLE":            {},
		"AS-EXAMPLE/../metadata": {},
		"AS-EXAMPLE?x=1":         {},
		"fe80::1%eth0":           {},
	} {
		got, ok := ParseQuery(text)
		if ok != (want.kind != "") || got.Kind != want.kind || got.Text != want.text || got.Set != want.set {
			t.Errorf("ParseQuery(%q) = %+v, %v; want %+v", text, got, ok, want)
		}
	}
}

// rdapServer answers every path from answers and counts the requests to the list.
func rdapServer(t *testing.T, answers map[string]string) (client *RDAP, lists *int) {
	t.Helper()
	lists = new(int)
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/asn.json" {
			*lists++
			w.Write([]byte(`{"services":[[["1-64499"],["https://192.0.2.1/"]],[["64500","64502-64510"],["http://192.0.2.2/","` + srv.URL + `/registry/"]]]}`))
			return
		}
		body, ok := answers[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &RDAP{BootstrapURL: srv.URL + "/asn.json", http: srv.Client()}, lists
}

func TestRDAPKeepsReachableContactsAndLeavesOutPeopleBehindARole(t *testing.T) {
	card := func(name, rest string) string {
		return `"vcardArray":["vcard",[["version",{},"text","4.0"],["fn",{},"text","` + name + `"]` + rest + `]]`
	}
	client, lists := rdapServer(t, map[string]string{"/registry/autnum/64500": `{"name":"EXAMPLE-AS","entities":[
		{"handle":"EX-MNT","roles":["registrant"],` + card("EX-MNT", "") + `},
		{"handle":"ORG-EX","roles":["registrant"],` + card("Example Networks", "") + `,"entities":[
			{"handle":"ABUSE-EX","roles":["abuse"],` + card("Abuse Desk", `,["email",{},"text","abuse@example.net"]`) + `}]},
		{"handle":"NOC-EX","roles":["technical"],` + card("Example NOC", `,["tel",{},"uri","tel:+1-555-0100"],["email",{},"text","noc@example.net"]`) + `,"entities":[
			{"handle":"PERSON-EX","roles":["technical"],` + card("Jane Example", "") + `}]},
		{"handle":"NOC-EX","roles":["administrative"],` + card("Example NOC", "") + `}
	]}`})
	for range 2 {
		reg, err := client.AS(context.Background(), 64500)
		if err != nil {
			t.Fatal(err)
		}
		if reg.Holder != "Example Networks" || reg.Name != "EXAMPLE-AS" {
			t.Errorf("registration = %+v", reg)
		}
		var names []string
		for _, contact := range reg.Contacts {
			names = append(names, contact.Name+" "+strings.Join(contact.Roles, "+"))
		}
		if got := strings.Join(names, ", "); got != "Example Networks registrant, Abuse Desk abuse, Example NOC technical+administrative" {
			t.Errorf("contacts = %s", got)
		}
		if noc := reg.Contacts[len(reg.Contacts)-1]; len(noc.Phones) != 1 || noc.Phones[0] != "+1-555-0100" || len(noc.Emails) != 1 {
			t.Errorf("NOC = %+v", noc)
		}
	}
	if *lists != 1 {
		t.Errorf("the list of registries was fetched %d times, want once", *lists)
	}
}

func TestRDAPSaysWhyThereIsNoRecord(t *testing.T) {
	client, _ := rdapServer(t, nil)
	for asn, want := range map[int64]string{64503: "no record of AS64503", 65000: "no registry is responsible for AS65000"} {
		if _, err := client.AS(context.Background(), asn); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AS%d: %v, want %q", asn, err, want)
		}
	}
}

func TestIRRExplorerSortsTroubleFirst(t *testing.T) {
	old := time.Now().Add(-10 * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05.999999-07:00")
	fresh := time.Now().UTC().Format("2006-01-02 15:04:05.999999-07:00")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/base/api/prefixes/asn/AS64500":
			w.Write([]byte(`{"directOrigin":[
				{"prefix":"192.0.2.0/24","bgpOrigins":[64500],"rpkiRoutes":[{"asn":64500,"rpkiMaxLength":24}],"irrRoutes":{"RIPE":[{"asn":64500}],"ARIN":[{"asn":64501}]},"categoryOverall":"success","messages":[{"text":"fine"}]},
				{"prefix":"198.51.100.0/24","categoryOverall":"danger","messages":[{"text":"bad"}]}],"overlaps":[]}`))
		case "/base/api/metadata/":
			w.Write([]byte(`{"last_update":{"irr":{"OLD":"` + old + `","FRESH":"` + fresh + `","ODD":"yesterday"}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := NewIRRExplorer(srv.URL + "/base/")
	got, err := client.AS(context.Background(), 64500)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Origin) != 2 || got.Origin[0].Prefix != "198.51.100.0/24" || got.Origin[0].Severity != SeverityDanger {
		t.Fatalf("origin = %+v", got.Origin)
	}
	if irr := got.Origin[1].IRR; len(irr) != 2 || irr[0].Source != "ARIN" || irr[1].ASNs[0] != 64500 {
		t.Errorf("IRR = %+v", irr)
	}
	stale, err := client.StaleSources(context.Background(), 72*time.Hour)
	if err != nil || len(stale) != 1 || stale[0].Source != "OLD" {
		t.Errorf("stale = %+v, %v", stale, err)
	}
}

func TestFetchRefusesAnOversizedAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[]` + strings.Repeat(" ", 2<<20)))
	}))
	defer srv.Close()
	var out []string
	if _, err := fetchJSON(context.Background(), srv.Client(), srv.URL, 1<<20, &out); err == nil || !strings.Contains(err.Error(), "larger than 1 MB") {
		t.Errorf("err = %v", err)
	}
}
