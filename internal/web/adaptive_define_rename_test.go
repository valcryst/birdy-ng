package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const adaptiveDefineRenameConf = `router id 10.99.0.1;
define EDGE_NETS = [ 192.0.2.0/24 ];
define EDGE_AS = [ 64500 ];
define EDGE_TAG = (64500, 1);
filter edge_in {
  if net ~ EDGE_NETS && bgp_path.last ~ EDGE_AS then { bgp_community.add(EDGE_TAG); accept; }
  reject;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

func TestAdaptiveLibraryRenameStagesTheNameAndItsReferences(t *testing.T) {
	for _, c := range []struct {
		base, old, field, value string
	}{
		{"/library/prefix-sets", "EDGE_NETS", "entries", "192.0.2.0/24"},
		{"/library/as-sets", "EDGE_AS", "entries", "64500"},
		{"/library/communities", "EDGE_TAG", "value", "(64500, 1)"},
	} {
		t.Run(c.old, func(t *testing.T) {
			env := localPeerEnv(t)
			writeAdaptiveFile(t, env.confPath, adaptiveDefineRenameConf)
			adoptValidAdaptiveConfig(t, env)
			edit := c.base + "/" + c.old + "/edit"
			post := func(name string) url.Values { return url.Values{"name": {name}, c.field: {c.value}} }

			rec := postAdaptiveForm(t, env, edit, post("9 bad"))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `action="`+edit+`"`) ||
				!strings.Contains(rec.Body.String(), `value="9 bad"`) {
				t.Fatalf("a refused name should stay in a form that posts to the declared one: %d", rec.Code)
			}

			assertSeeOther(t, postAdaptiveForm(t, env, edit, post("RENAMED")), "rename")
			assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf",
				strings.ReplaceAll(adaptiveDefineRenameConf, c.old, "RENAMED"))
			if form := env.do(t, "GET", edit, nil).Body.String(); !strings.Contains(form, `value="RENAMED"`) {
				t.Error("the form does not show the staged name")
			}

			// A form without the field must not undo the staged name.
			if rec := postAdaptiveForm(t, env, edit, url.Values{c.field: {c.value}}); !strings.Contains(flashOf(rec), "changed nothing") {
				t.Errorf("flash = %q, want the unchanged refusal", flashOf(rec))
			}

			assertSeeOther(t, postAdaptiveForm(t, env, edit, post(c.old)), "rename back")
			assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bird.conf", adaptiveDefineRenameConf)
		})
	}
}
