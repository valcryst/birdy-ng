package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

func TestPeerReloadSendsTheChosenDirection(t *testing.T) {
	env := adaptiveSessionEnv(t, adaptivePeerConf)
	for _, tc := range []struct {
		form           url.Values
		sent, location string
		flash          string
	}{
		{url.Values{}, "AS702_SR3_V4 ", "/peers", "sent ours again"},
		{url.Values{"direction": {"in"}, "back": {"session"}}, "AS702_SR3_V4 in", "/peer/AS702_SR3_V4", "to send its routes again"},
		{url.Values{"direction": {"out"}, "back": {"session"}}, "AS702_SR3_V4 out", "/peer/AS702_SR3_V4", "Sent our routes"},
	} {
		env.fc.reloads = nil
		rec := env.do(t, "POST", "/peers/AS702_SR3_V4/reload", tc.form)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != tc.location {
			t.Fatalf("%v: code=%d location=%q", tc.form, rec.Code, rec.Header().Get("Location"))
		}
		if !slices.Equal(env.fc.reloads, []string{tc.sent}) || !strings.Contains(flashOf(rec), tc.flash) {
			t.Errorf("%v: sent %q, flash %q", tc.form, env.fc.reloads, flashOf(rec))
		}
	}
	env.fc.reloadSkipped = []string{"AS702_SR3_V4: not reloading, route refresh unavailable"}
	if flash := flashOf(env.do(t, "POST", "/peers/AS702_SR3_V4/reload", url.Values{})); !strings.Contains(flash, "only in part") ||
		!strings.Contains(flash, "route refresh unavailable") {
		t.Errorf("flash = %q, want what BIRD skipped", flash)
	}
	assertPeerFileUnchanged(t, env, adaptivePeerConf)
}

func TestPeerReloadRefusesWhatItCannotAddress(t *testing.T) {
	env := adaptiveSessionEnv(t, adaptivePeerConf)
	if rec := env.do(t, "POST", "/peers/device1/reload", url.Values{}); !strings.Contains(flashOf(rec), "not running a BGP protocol") {
		t.Errorf("flash = %q", flashOf(rec))
	}
	if rec := env.do(t, "POST", "/peers/AS702_SR3_V4/reload", url.Values{"direction": {"all"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown direction: code=%d", rec.Code)
	}
	env.srv.readOnly = true
	if rec := env.do(t, "POST", "/peers/AS702_SR3_V4/reload", url.Values{}); rec.Code == http.StatusOK {
		t.Errorf("read-only: code=%d", rec.Code)
	}
	if len(env.fc.reloads) != 0 {
		t.Fatalf("sent %q", env.fc.reloads)
	}
}

func TestPeerReloadIsOfferedForAnEstablishedSession(t *testing.T) {
	const offer = `data-post="/peers/AS702_SR3_V4/reload?direction=`
	env := adaptiveSessionEnv(t, adaptivePeerConf)
	page := env.do(t, "GET", "/peers", nil).Body.String()
	for _, direction := range []string{"in", "out"} {
		if !strings.Contains(page, offer+direction+`"`) {
			t.Errorf("the row lacks reload %s", direction)
		}
		confirm := env.do(t, "GET", "/confirm?do=peer-session-reload-"+direction+"&target=AS702_SR3_V4", nil).Body.String()
		if !strings.Contains(confirm, `action="/peers/AS702_SR3_V4/reload?direction=`+direction+`"`) {
			t.Errorf("the confirm page posts elsewhere: %s", confirm)
		}
		env.do(t, "POST", "/peers/AS702_SR3_V4/reload?direction="+direction, url.Values{})
	}
	if want := []string{"AS702_SR3_V4 in", "AS702_SR3_V4 out"}; !slices.Equal(env.fc.reloads, want) {
		t.Errorf("sent %q, want %q", env.fc.reloads, want)
	}
	idle := adaptiveSessionWith(t, adaptivePeerConf, birdc.ProtocolSummary{Name: "AS702_SR3_V4", Proto: "BGP", State: "start", Info: "Active"})
	if page := idle.do(t, "GET", "/peers", nil).Body.String(); strings.Contains(page, offer) {
		t.Error("the row offers a reload BIRD would refuse")
	}
}
