package web

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var peerRawBlockField = regexp.MustCompile(`(?s)<textarea id="block"[^>]*>(.*?)</textarea>`)

// shownPeerBlock is the text the raw editor renders, so a test posts back the code the
// page carried instead of code it invented.
func shownPeerBlock(t *testing.T, page string) string {
	t.Helper()
	match := peerRawBlockField.FindStringSubmatch(page)
	if match == nil {
		t.Fatal("the page renders no BIRD block textarea")
	}
	return html.UnescapeString(match[1])
}

const peerEditHead = "protocol bgp AS702_SR3_V4 from verizon {\n"

func withPeerStatement(block, statement string) string {
	return strings.TrimSuffix(block, "}") + statement + "\n}"
}

// The raw editor shows the block the file declares and a save of that text writes the
// block back: the masked password line is restored from the file, and the secret reaches
// neither the page nor the stored draft.
func TestAdaptivePeerRawBodySavesTheBlockThePageShows(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfWithPassword)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/AS702_SR3_V4/edit"

	page := env.do(t, "GET", path, nil).Body.String()
	body := shownPeerBlock(t, page)
	if !strings.Contains(body, "neighbor 10.77.3.3 as 702;") || !strings.Contains(body, `password "********";`) {
		t.Fatalf("the raw editor holds %q, want the block's statements with the secret masked", body)
	}
	if !strings.HasPrefix(body, peerEditHead) || !strings.HasSuffix(body, "\n}") {
		t.Error("the editor should hold the whole declaration")
	}
	assertMaskedSecret(t, "the page", page, "old-secret")

	edited := withPeerStatement(body, "  hold time 90;")
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {edited}}), "a block as typed")

	draft := storedDraft(t, env)
	change := onlyPeerChange(t, draft)
	if change.RawBody == nil || peerEditHead+*change.RawBody+"\n}" != edited || change.Head != nil {
		t.Fatalf("the draft stages %v, want the text the form posted", change.RawBody)
	}
	assertMaskedSecret(t, "the draft", *change.RawBody, "old-secret")
	assertAdaptiveCandidateFile(t, env, draft.Changes, "bgp.d/verizon.conf", `password "old-secret";`, "hold time 90;")
}

// A block that closes the peer early is refused by the updater, and the form has to
// show the text back: the operator fixes what he typed, not a block he never wrote.
func TestAdaptivePeerRawBodyRefusalKeepsTheTypedBlock(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfWithoutTemplate)
	adoptValidAdaptiveConfig(t, env)
	const path = "/peers/AS702_SR3_V4/edit"

	typed := "protocol bgp AS702_SR3_V4 {\n  neighbor 10.77.3.3 as 702;\n  password \"new-secret\";\n}\nprotocol device {\n  scan time 10;\n}"
	rec := postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {typed}})
	page := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(page, "write exactly one protocol bgp block") {
		t.Fatalf("code=%d, want the refusal on the page:\n%s", rec.Code, page)
	}
	if got, want := shownPeerBlock(t, page), strings.Replace(typed, `"new-secret"`, `"********"`, 1); got != want {
		t.Errorf("the raw editor holds %q, want the text that was refused, with the secret masked: %q", got, want)
	}
	assertMaskedSecret(t, "the refused page", page, "new-secret")
	if !strings.Contains(page, `name="rawEdited" value="1"`) {
		t.Error("a refused save should mark the text as typed, so a fresh block never replaces it")
	}
	assertNoPeerDraft(t, env, "a refused block")
}

// BIRD reads the candidate before the draft stores code the operator wrote, and a
// refusal leaves the form usable: the block is what has to change, not the page.
func TestAdaptivePeerRawBodyCheckRefusalKeepsTheFormEditable(t *testing.T) {
	env := localPeerEnv(t)
	writeAdaptiveFile(t, peerFile(env), adaptivePeerConfWithoutTemplate)
	adoptValidAdaptiveConfig(t, env)
	env.srv.birdBinary = failingBirdBinary(t, "bird: bird.conf:7:6 syntax error, unexpected CF_SYM_UNDEFINED")
	const path = "/peers/AS702_SR3_V4/edit"

	typed := "protocol bgp AS702_SR3_V4 {\n  neighbor 10.77.3.3 as 702;\n  hold time 90;\n}"
	rec := postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {typed}})
	page := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(page, "BIRD rejected the config") {
		t.Fatalf("code=%d, want the checker's refusal on the page:\n%s", rec.Code, page)
	}
	if got := shownPeerBlock(t, page); got != typed {
		t.Errorf("the raw editor holds %q, want the text BIRD refused", got)
	}
	if !strings.Contains(page, `<textarea id="block" name="block" class="mono" rows="18" spellcheck="false" data-raw-edited>`) {
		t.Error("a refused block should leave the textarea editable, so it can be fixed")
	}
	assertNoPeerDraft(t, env, "a block BIRD refused")
}

// A save from the fields replaces no block a raw save staged: the draft keeps the text it
// holds, so no edit of another page drops it without a word.
func TestAdaptivePeerRawBodyStaysStagedAcrossAFieldSave(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/AS702_SR3_V4/edit"
	edited := withPeerStatement(shownPeerBlock(t, env.do(t, "GET", path, nil).Body.String()), "  hold time 90;")
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {edited}}), "a block as typed")

	rec := postAdaptiveForm(t, env, path, url.Values{"mode": {"fields"}, "neighbor": {"10.77.3.9"}})
	change := onlyPeerChange(t, storedDraft(t, env))
	if change.RawBody == nil || peerEditHead+*change.RawBody+"\n}" != edited || change.Head != nil {
		t.Errorf("the draft stages %v, want the block the first save wrote", change.RawBody)
	}
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "a field beside it would write one of them twice") {
		t.Errorf("code=%d, want the refusal that names the block the draft already states", rec.Code)
	}
}

// The raw editor starts from the block the pending draft leaves, so a save of that text
// cannot hand the files a value they no longer carry.
func TestAdaptivePeerRawBodySeedsFromThePendingDraft(t *testing.T) {
	env := localPeerEnv(t)
	const path = "/peers/AS702_SR3_V4/edit"
	assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"fields"}, "neighbor": {"10.77.3.9"}}), "a staged neighbor")

	body := shownPeerBlock(t, env.do(t, "GET", path, nil).Body.String())
	if !strings.Contains(body, "neighbor 10.77.3.9 as 702;") {
		t.Fatalf("the raw editor holds %q, want the neighbor the draft already stages", body)
	}
}

func TestAdaptivePeerRawBlockChangesTheDeclaration(t *testing.T) {
	const shown = "protocol bgp AS702_SR3_V4 from verizon {\n  source address 10.77.3.1;\n  neighbor 10.77.3.3 as 702;\n}"
	for name, block := range map[string]string{
		"name":     strings.Replace(shown, "AS702_SR3_V4", "EDGE_V4", 1),
		"template": strings.Replace(shown, " from verizon {\n", " {\n  local as 65547;\n", 1),
		"comments": "# primary uplink\n" + strings.Replace(shown, "bgp AS702", "bgp /* v4 */ AS702", 1),
	} {
		t.Run(name, func(t *testing.T) {
			env := localPeerEnv(t)
			const path = "/peers/AS702_SR3_V4/edit"
			assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {block}}), "a block as typed")
			assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
				strings.Replace(adaptivePeerConf, shown, block, 1))

			page := env.do(t, "GET", path, nil).Body.String()
			if got := shownPeerBlock(t, page); got != block {
				t.Fatalf("reopening shows %q, want %q", got, block)
			}
			next := strings.Replace(block, "10.77.3.1", "192.0.2.2", 1)
			assertSeeOther(t, postAdaptiveForm(t, env, path, url.Values{"mode": {"source"}, "block": {next}}), "a second edit")
			assertAdaptiveCandidateExact(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf",
				strings.Replace(adaptivePeerConf, shown, next, 1))
		})
	}
}

func TestAdaptivePeerNewBlockIgnoresTheBuilderFields(t *testing.T) {
	env := localPeerEnv(t)
	page := env.do(t, "GET", "/peers/new", nil).Body.String()
	placeholder := shownPeerBlock(t, page)
	rec := postAdaptiveForm(t, env, "/peers/new", url.Values{"mode": {"source"}, "block": {placeholder}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "replace PEER_NAME with a name of your own") {
		t.Fatalf("code=%d, want the placeholder refused", rec.Code)
	}

	const block = "# second uplink\nprotocol bgp EDGE from verizon {\n  neighbor 192.0.2.1 as 64500;\n}"
	assertSeeOther(t, postAdaptiveForm(t, env, "/peers/new", url.Values{
		"mode": {"source"}, "name": {"OTHER"}, "template": {""}, "neighbor": {"nonsense"}, "block": {block},
	}), "a new block as typed")
	assertAdaptiveCandidateFile(t, env, storedDraft(t, env).Changes, "bgp.d/verizon.conf", block)
}
