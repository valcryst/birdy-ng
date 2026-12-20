package web

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

// inferFamily prefers the name suffix, then the block's family, then what the body
// names. Sources that disagree are a refusal, not a vote.
func (f projectedFacts) inferFamily(b adaptivePolicyBindings, suffixFamily, hint string) (string, error) {
	if hint != "" && hint != store.FamilyV4 && hint != store.FamilyV6 {
		return "", fmt.Errorf("family %q is neither %q nor %q", hint, store.FamilyV4, store.FamilyV6)
	}
	if suffixFamily != "" && hint != "" && suffixFamily != hint {
		return "", fmt.Errorf("the name says %s, the block says %s", suffixFamily, hint)
	}
	for _, chosen := range []string{suffixFamily, hint} {
		if chosen != "" {
			return chosen, nil
		}
	}
	evidence := f.familyEvidence(b)
	if len(evidence) != 1 {
		return "", fmt.Errorf("the family cannot be inferred: the name has no _v4 or _v6 suffix and the body points at %v", evidence)
	}
	return evidence[0], nil
}

func (f projectedFacts) familyEvidence(b adaptivePolicyBindings) []string {
	var found []string
	note := func(family string) {
		if family != "" && !slices.Contains(found, family) {
			found = append(found, family)
		}
	}
	note(map[string]string{"0.0.0.0/0": store.FamilyV4, "::/0": store.FamilyV6}[f.anyRoute])
	note(map[int]string{32: store.FamilyV4, 128: store.FamilyV6}[f.hostBits])
	for _, name := range []string{f.bogonSet, f.allowSet, f.announceSet} {
		note(b.prefixSets[name].Family)
	}
	if inV4, inV6 := b.roaV4[f.roaTable], b.roaV6[f.roaTable]; f.roaTable != "" && inV4 != inV6 {
		note(map[bool]string{true: store.FamilyV4, false: store.FamilyV6}[inV4])
	}
	return found
}

// A key the direction has no place for is only written when the body stated it, so
// the refusal names it.
func (f projectedFacts) builderForm(direction, name, family string, in adaptiveProjectionInput) (url.Values, error) {
	suffix, roa, familyKey := "V4", "roa4", "familyV4"
	if family == store.FamilyV6 {
		suffix, roa, familyKey = "V6", "roa6", "familyV6"
	}
	form := url.Values{"direction": {direction}, "name": {name}, familyKey: {"on"}}
	setFormText(form, "file", in.File)
	setFormText(form, "bogon"+suffix, f.bogonSet)
	setFormText(form, "acceptOnly"+suffix, f.allowSet)
	setFormText(form, "announce"+suffix, f.announceSet)
	setFormText(form, roa, f.roaTable)
	f.writeImportControls(form, suffix)
	f.writeExportControls(form)
	if err := f.writeCommunityControls(form, direction); err != nil {
		return nil, err
	}
	return form, nil
}

func (f projectedFacts) writeImportControls(form url.Values, suffix string) {
	setFormText(form, "defaultRoute", f.defaultRoute)
	setFormText(form, "originASSet", f.originSet)
	setFormText(form, "bogonASSet", f.bogonASSet)
	setFormText(form, "rov", f.rov)
	setFormText(form, "rovLogTag", f.rovLogTag)
	setFormNumber(form, "minLen"+suffix, int64(f.minLen))
	setFormNumber(form, "maxLen"+suffix, int64(f.maxLen))
	setFormNumber(form, "maxAsPathLen", int64(f.asPathLen))
	setFormNumber(form, "setLocalPref", f.localPref)
	setFormNumber(form, "localASN", f.ownASN)
	setFormFlag(form, "rejectOwnAsn", f.rejectOwnASN)
	setFormFlag(form, "acceptBlackhole", f.acceptBlackhole)
}

func (f projectedFacts) writeExportControls(form url.Values) {
	setFormFlag(form, "announceDefault", f.announceDefault)
	setFormFlag(form, "announceEverything", f.announceEverything)
}

// Export permit conditions all go to the role tag textarea: it takes any number of
// entries and renders the same condition as a match community would.
func (f projectedFacts) writeCommunityControls(form url.Values, direction string) error {
	matches, roles := f.matches, []string(nil)
	if direction == store.DirExport {
		roles = f.permitCommunities
	}
	if len(matches) > 1 {
		return errors.New("the builder holds one match community, the body has " + strconv.Itoa(len(matches)))
	}
	setFormText(form, "matchCommunity", strings.Join(matches, ""))
	setFormText(form, "roleTag", strings.Join(roles, "\n"))
	setFormText(form, "addCommunity", strings.Join(f.adds, "\n"))
	setFormText(form, "removeCommunity", strings.Join(f.removes, "\n"))
	setFormFlag(form, "clearCommunities", f.clearStandard)
	setFormFlag(form, "clearLargeCommunities", f.clearLarge)
	return nil
}

func setFormText(form url.Values, key, value string) {
	if value != "" {
		form.Set(key, value)
	}
}

func setFormNumber(form url.Values, key string, value int64) {
	if value != 0 {
		form.Set(key, strconv.FormatInt(value, 10))
	}
}

func setFormFlag(form url.Values, key string, on bool) {
	if on {
		form.Set(key, "on")
	}
}
