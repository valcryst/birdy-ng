package configmap

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// renameDefine schedules a new name for a define. Its references are written in
// finish, because other changes of the draft may rewrite or add some of them.
func (u *draftBuilder) renameDefine(old, name, object string) bool {
	if !u.claim("define:"+name, object, "name") || !u.newNameWritable(object, name) {
		return false
	}
	u.defineRenames = append(u.defineRenames, defineRename{old: old, name: name, object: object})
	return true
}

type defineRename struct {
	old, name, object string
}

// followDefineRenames also renames inside the text other edits write: a form saved
// before or after the rename still shows the name the files declare.
func (u *draftBuilder) followDefineRenames(edits []birdcfg.Edit) []birdcfg.Edit {
	if len(u.defineRenames) == 0 {
		return edits
	}
	out := slices.Clone(edits)
	for at := range out {
		tokens, _ := birdcfg.LexConfigText("draft edit", out[at].Text)
		renames := u.renamedTokens(tokens)
		for _, rename := range slices.Backward(renames) {
			text := out[at].Text
			out[at].Text = text[:rename.Span.Start.Offset] + rename.Text + text[rename.Span.End.Offset:]
		}
	}
	for _, file := range u.index.files {
		tokens, _ := birdcfg.LexConfigText(file.Source.Path, file.Source.Text)
		for _, rename := range u.renamedTokens(tokens) {
			if !insideEdit(edits, file.Source.Path, rename.Span.Start.Offset) {
				out = append(out, rename)
			}
		}
	}
	return out
}

func (u *draftBuilder) renamedTokens(tokens []birdcfg.Token) []birdcfg.Edit {
	var edits []birdcfg.Edit
	for at, token := range tokens {
		if token.Kind != birdcfg.TokenIdentifier {
			continue
		}
		for _, rename := range u.defineRenames {
			if strings.Trim(token.Text, "'") != rename.old {
				continue
			}
			// A local of the same name hides the define, so later uses may mean either.
			if declaresLocal(tokens[:at]) {
				u.block(rename.object, "name", reasonDefineShadowed, token.Span)
				continue
			}
			edits = append(edits, birdcfg.Edit{Span: token.Span, Text: rename.name})
		}
	}
	return edits
}

// declaresLocal reports whether the tokens in front of a name end in a BIRD type,
// which makes the name a variable, a parameter or a custom attribute.
func declaresLocal(before []birdcfg.Token) bool {
	if len(before) == 0 {
		return false
	}
	switch before[len(before)-1].Text {
	case "int", "bool", "ip", "rd", "mac", "prefix", "pair", "quad", "ec", "lc", "string",
		"bytestring", "bgpmask", "bgppath", "clist", "eclist", "lclist", "route", "set":
		return true
	}
	return len(before) > 1 && before[len(before)-2].Text == "enum"
}
