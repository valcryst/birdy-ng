package web

import (
	"net/url"
	"strings"
	"testing"
)

func TestBGPTemplateBuilderWritesAndReadsConnectionOptions(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	body, problems := parseBGPTemplateBuilder(builderForm(
		"localAS", "64500", "sourceAddress", "192.0.2.1", "interface", "eth0", "onlink", "on", "checkLink", "off", "strictBind", "on",
		"freeBind", "off", "connectRetryTime", "30", "rrClusterID", "192.0.2.7", "allowLocalAS", "unlimited",
	)).body(catalog, entry)
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	for _, want := range []string{
		"source address 192.0.2.1;", `interface "eth0";`, "onlink on;", "check link off;", "strict bind on;",
		"free bind off;", "connect retry time 30;", "rr cluster id 192.0.2.7;", "allow local as;",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	assertBirdParsesTemplateWith(t, entry, body, "protocol bgp probe from generated {\n  neighbor 192.0.2.2 as 64501;\n}\n", "")

	edit := readBGPTemplateEdit("\n"+body+"\n", catalog, entry)
	for input, want := range map[string]string{
		"sourceAddress": "192.0.2.1", "interface": "eth0", "rrClusterID": "192.0.2.7", "allowLocalAS": "unlimited",
	} {
		if got := edit.base.Session[input]; got != want || edit.shadowed[input] {
			t.Errorf("%s reads back as %q, want %q", input, got, want)
		}
	}
}

func TestBGPTemplateBuilderLocksASourceAddressOnTheLocalStatement(t *testing.T) {
	catalog, entry := bgpTemplateBuilderCatalog(t)
	if edit := readBGPTemplateEdit("local 192.0.2.1 as 64500;", catalog, entry); !edit.shadowed["sourceAddress"] {
		t.Error("a second source address could be added beside the local statement")
	}
	if edit := readBGPTemplateEdit("local as 64500;", catalog, entry); edit.shadowed["sourceAddress"] {
		t.Error("a local AS locks the source address")
	}
}

func TestAdaptivePeerEditStagesConnectionOptionsBesideANeighborPort(t *testing.T) {
	env := localPeerEnv(t)
	conf := strings.Replace(adaptivePeerConf, "neighbor 10.77.3.3 as 702;", "neighbor 10.77.3.3 as 702 port 1179;", 1)
	// BIRD binds only direct sessions to an interface.
	conf = strings.ReplaceAll(conf, "  multihop 2;\n", "")
	writeAdaptiveFile(t, peerFile(env), conf)
	const path = "/peers/AS702_SR3_V4/edit"
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{
		"neighbor": {"10.77.3.4"}, "remoteAS": {"703"}, "interface": {"eth0"}, "checkLink": {"off"},
		"connectRetryTime": {"30"}, "allowLocalAS": {"1"},
	}), "stage connection options")
	content := writtenCandidateContent(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf")
	for _, want := range []string{
		"neighbor 10.77.3.4 as 703 port 1179;", `interface "eth0";`, "check link off;", "connect retry time 30;", "allow local as 1;",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("candidate lacks %q:\n%s", want, content)
		}
	}
}
