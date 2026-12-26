package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

const internalEditConf = `router id 192.0.2.254;
ipv4 table t_edge;
define OWN_IP = 192.0.2.1;
filter to_kernel { accept; }
protocol device {
  scan time 10; # often
}
protocol direct {
  ipv4;
  ipv6;
}
protocol kernel k_main {
  persist;
  ipv4 {
    export filter to_kernel; # policy
  };
}
protocol kernel k_edge {
  kernel table 100;
  ipv4 { table t_edge; export all; };
}
`

func internalEditEnv(t *testing.T) *testEnv {
	t.Helper()
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, env.confPath, internalEditConf)
	if bin := os.Getenv("BIRDY_TEST_BIRD_BINARY"); bin != "" {
		env.srv.birdBinary = bin
	}
	assertBirdParses(t, env.confPath)
	return env
}

func internalEditPaths(t *testing.T, env *testEnv, kind string) []string {
	t.Helper()
	page := env.do(t, http.MethodGet, "/internal/"+kind, nil).Body.String()
	var paths []string
	for _, match := range regexp.MustCompile(`a-primary" href="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		paths = append(paths, match[1])
	}
	return paths
}

func internalPreviewOf(t *testing.T, env *testEnv, path string, form url.Values) previewResp {
	t.Helper()
	form.Set("draftView", shownDraftView(t, env, path))
	form.Set("mode", pipeModeFields)
	rec := env.do(t, http.MethodPost, path+"/preview", form)
	var result previewResp
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("preview %d %s: %v", rec.Code, rec.Body, err)
	}
	return result
}

func TestInternalKernelFormStagesOnlyWhatChanged(t *testing.T) {
	env := internalEditEnv(t)
	path := internalEditPaths(t, env, "kernel")[0]
	page := env.do(t, http.MethodGet, path, nil).Body.String()
	for _, want := range []string{`name="opt_persist" value="on" checked`, `value="source-address"`, `value="to_kernel" selected`} {
		if !strings.Contains(page, want) {
			t.Errorf("the kernel form lacks %q", want)
		}
	}
	form := url.Values{
		"mode": {pipeModeFields}, "action": {"save"}, "name": {"k_main"}, "table": {""},
		"opt_persist": {"on"}, "opt_merge_paths": {"on"}, "opt_merge_paths_limit": {"8"}, "exportMode": {"chain"}, "pipe_export_limit": {"5000"}, "pipe_export_limit_action": {"warn"},
		"pipe_export_default_action": {"accept"}, "pipe_export_default_act_0_kind": {"source-address"}, "pipe_export_default_act_0_text": {"OWN_IP"},
	}
	rec := postAdaptiveForm(t, env, path, form)
	assertSeeOther(t, rec, "kernel edit")
	want := strings.Replace(internalEditConf, "    export filter to_kernel; # policy\n  };\n", `    export filter {
      krt_prefsrc = OWN_IP;
      accept;
    }; # policy
    export limit 5000 action warn;
  };
  merge paths on limit 8;
`, 1)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
	page = env.do(t, http.MethodGet, path, nil).Body.String()
	for _, want := range []string{"pending edit", `value="chain" selected`, `value="OWN_IP"`, `name="opt_merge_paths_limit" class="mono control-number" inputmode="numeric" value="8"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the staged form lacks %q", want)
		}
	}
	if rec := postAdaptiveForm(t, env, path, form); !strings.Contains(rec.Body.String(), "Nothing changed.") {
		t.Errorf("an unchanged form was staged again: %d", rec.Code)
	}
}

func TestInternalKernelPreviewWarnsAboutRunningRoutes(t *testing.T) {
	env := internalEditEnv(t)
	paths := internalEditPaths(t, env, "kernel")
	for _, c := range []struct {
		name, path string
		form       url.Values
		note, err  string
	}{
		{"restart without persist", paths[1], url.Values{"opt_scan_time": {"20"}}, "removes all its kernel routes", ""},
		// BIRD stops the old protocol with its old options.
		{"persist in the same change", paths[1], url.Values{"opt_scan_time": {"20"}, "opt_persist": {"on"}}, "removes all its kernel routes", ""},
		{"persist alone", paths[1], url.Values{"opt_persist": {"on"}}, "", ""},
		{"metric with persist", paths[0], url.Values{"opt_metric": {"50"}}, "stay until you delete them", ""},
		{"scan time with persist", paths[0], url.Values{"opt_scan_time": {"20"}}, "", ""},
		{"disabled without persist", paths[1], url.Values{"opt_disabled": {"on"}}, "stops the protocol and removes its routes", ""},
		{"kernel table in use", paths[0], url.Values{"opt_kernel_table": {"100"}}, "stay until", "More than one kernel protocol uses ipv4 kernel table 100"},
		{"number out of range", paths[0], url.Values{"opt_merge_paths": {"on"}, "opt_merge_paths_limit": {"256"}}, "", "from 1 to 255"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := internalPreviewOf(t, env, c.path, c.form)
			note := ""
			if len(got.Warnings) != 0 {
				note = got.Warnings[0].Message
			}
			if (c.note == "") != (note == "") || !strings.Contains(note, c.note) {
				t.Errorf("warning = %q, want %q", note, c.note)
			}
			if (c.err == "") != (got.Err == "") || !strings.Contains(got.Err, c.err) {
				t.Errorf("err = %q, want %q", got.Err, c.err)
			}
		})
	}
}

func TestInternalDeviceAndDirectForms(t *testing.T) {
	env := internalEditEnv(t)
	device := internalEditPaths(t, env, "device")[0]
	if got := internalPreviewOf(t, env, device, url.Values{
		"ifacePattern": {"", "eth0"}, "ifacePreferred": {"", "192.0.2.1, 192.0.2.2"},
	}); !strings.Contains(got.Err, "takes one IPv4 address") {
		t.Errorf("two preferred IPv4 addresses: %+v", got)
	}
	assertSeeOther(t, postAdaptiveForm(t, env, device, url.Values{
		"mode": {pipeModeFields}, "action": {"save"},
		"ifacePattern": {"", "eth0"}, "ifacePreferred": {"", "192.0.2.1 2001:db8::1"},
	}), "device edit")
	direct := internalEditPaths(t, env, "direct")[0]
	assertSeeOther(t, postAdaptiveForm(t, env, direct, url.Values{
		"mode": {pipeModeFields}, "action": {"save"}, "opt_check_link": {"on"},
		"channel_ipv4": {"on"}, "table_ipv4": {"t_edge"}, "channel_ipv6": {"off"}, "table_ipv6": {""},
		"ifacePattern": {"", "-eth9, eth*, 192.0.2.0/24"},
	}), "direct edit")
	want := strings.NewReplacer(
		"  scan time 10; # often\n", "  scan time 10; # often\n  interface \"eth0\" {\n    preferred 192.0.2.1;\n    preferred 2001:db8::1;\n  };\n",
		"  ipv4;\n  ipv6;\n", "  ipv4 {\n    table t_edge;\n  };\n  check link on;\n  interface -\"eth9\", \"eth*\", 192.0.2.0/24;\n",
	).Replace(internalEditConf)
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", want)
}

func TestInternalDeviceWarningAndRemoval(t *testing.T) {
	env := internalEditEnv(t)
	if page := env.do(t, http.MethodGet, "/internal/device", nil).Body.String(); strings.Contains(page, "/internal/device/new") {
		t.Error("a second device protocol is offered, which BIRD rejects")
	}
	path := internalEditPaths(t, env, "device")[0]
	if page := env.do(t, http.MethodGet, path+"?delete=1", nil).Body.String(); !strings.Contains(page, "BIRD knows no interfaces") {
		t.Error("the removal does not say what breaks")
	}
	writeAdaptiveFile(t, env.confPath, strings.Replace(internalEditConf, "protocol device {\n  scan time 10; # often\n}\n", "", 1))
	if page := env.do(t, http.MethodGet, "/internal/kernel", nil).Body.String(); !strings.Contains(page, `href="/internal/device/new"`) {
		t.Error("a config without a device protocol gets no warning")
	}
	assertSeeOther(t, postAdaptiveForm(t, env, "/internal/device/new", url.Values{
		"mode": {pipeModeFields}, "action": {"save"}, "name": {"dev"}, "opt_scan_time": {"10"},
	}), "device create")
	if page := env.do(t, http.MethodGet, "/internal/device", nil).Body.String(); !strings.Contains(page, "Pending creation") || strings.Contains(page, "/internal/device/new") {
		t.Error("the staged device protocol is not taken into account")
	}
}

func TestInternalNewKernelProtocol(t *testing.T) {
	env := internalEditEnv(t)
	assertSeeOther(t, postAdaptiveForm(t, env, "/internal/kernel/new", url.Values{
		"mode": {pipeModeFields}, "action": {"save"}, "name": {"k6"}, "family": {"ipv6"}, "table": {""}, "exportMode": {"all"},
	}), "kernel create")
	assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf",
		internalEditConf+"\nprotocol kernel k6 {\n  ipv6 {\n    export all;\n  };\n}\n")
}
