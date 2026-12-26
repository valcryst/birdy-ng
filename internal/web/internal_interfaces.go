package web

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// internalInterfaceView shows a pattern list without the quotes BIRD needs.
type internalInterfaceView struct {
	Pattern, Preferred string
	WithPreferred      bool
	Disabled           bool
}

// plainPattern reports false for a pattern that is more than names, masks and
// prefixes, such as one built from a define.
func plainPattern(written string) (string, bool) {
	tokens, diagnostics := birdcfg.LexConfigText("interface", written)
	if len(diagnostics) != 0 {
		return "", false
	}
	var out strings.Builder
	for _, token := range tokens {
		switch {
		case token.Kind == birdcfg.TokenEOF:
		case token.Text == ",":
			out.WriteString(", ")
		case token.Text == "-":
			out.WriteString("-")
		case len(token.Text) > 2 && token.Text[0] == '"':
			out.WriteString(token.Text[1 : len(token.Text)-1])
		default:
			out.WriteString(token.Text)
		}
	}
	text := out.String()
	// Only a pattern the form writes back with the same meaning may be edited there.
	back, err := birdPattern(text, true)
	return text, err == nil && strings.Join(strings.Fields(back), "") == strings.Join(strings.Fields(written), "")
}

func birdPattern(text string, prefixes bool) (string, error) {
	var parts []string
	for part := range strings.SplitSeq(text, ",") {
		part = strings.TrimSpace(part)
		name, negated := strings.CutPrefix(part, "-")
		name = strings.Trim(strings.TrimSpace(name), `"`)
		if name == "" || strings.ContainsAny(name, "\"\\ \t\r\n;{}") {
			return "", fmt.Errorf("Interfaces: %q is not an interface name or mask such as eth0 or eth*.", part)
		}
		value := `"` + name + `"`
		if isAddressOrPrefix(name) {
			if !prefixes {
				return "", fmt.Errorf("Interfaces: %s is an address. Enter an interface name or mask here.", name)
			}
			value = name
		}
		if negated {
			value = "-" + value
		}
		parts = append(parts, value)
	}
	return strings.Join(parts, ", "), nil
}

func isAddressOrPrefix(text string) bool {
	if _, err := netip.ParseAddr(text); err == nil {
		return true
	}
	_, err := netip.ParsePrefix(text)
	return err == nil
}

func interfaceViews(fields configmap.InternalFields, device, disabled bool) ([]internalInterfaceView, bool) {
	views := make([]internalInterfaceView, 0, len(fields.Interfaces))
	for _, value := range fields.Interfaces {
		pattern, ok := plainPattern(value.Pattern)
		if !ok {
			return nil, false
		}
		views = append(views, internalInterfaceView{
			Pattern: pattern, Preferred: strings.Join(value.Preferred, ", "), WithPreferred: device, Disabled: disabled,
		})
	}
	return views, fields.InterfacesWritten == ""
}

func postedInterfaces(form url.Values, device bool) []internalInterfaceView {
	var views []internalInterfaceView
	preferred := form["ifacePreferred"]
	for at, pattern := range form["ifacePattern"] {
		view := internalInterfaceView{Pattern: strings.TrimSpace(pattern), WithPreferred: device}
		if at < len(preferred) {
			view.Preferred = strings.TrimSpace(preferred[at])
		}
		if view.Pattern != "" || view.Preferred != "" {
			views = append(views, view)
		}
	}
	return views
}

func interfaceStatements(views []internalInterfaceView, device bool) ([]string, error) {
	var out []string
	for _, view := range views {
		if view.Pattern == "" {
			return nil, errors.New("Interfaces: enter the interface the preferred address belongs to.")
		}
		pattern, err := birdPattern(view.Pattern, !device)
		if err != nil {
			return nil, err
		}
		addresses, err := preferredAddresses(view.Preferred)
		if err != nil {
			return nil, err
		}
		if len(addresses) == 0 {
			out = append(out, "interface "+pattern+";")
			continue
		}
		out = append(out, "interface "+pattern+" {\n    preferred "+strings.Join(addresses, ";\n    preferred ")+";\n  };")
	}
	return out, nil
}

// BIRD keeps the last preferred address of each class without a warning, so a
// second one of the same class is refused here.
func preferredAddresses(text string) ([]string, error) {
	var out []string
	seen := make(map[string]string)
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' }) {
		if birdc.SymbolName(word) {
			out = append(out, word)
			continue
		}
		addr, err := netip.ParseAddr(word)
		if err != nil || addr.Zone() != "" {
			return nil, fmt.Errorf("Preferred address: %s is not an IP address.", word)
		}
		class := "IPv4"
		switch {
		case addr.IsLinkLocalUnicast() && addr.Is6():
			class = "link-local IPv6"
		case addr.Is6():
			class = "IPv6"
		}
		if first := seen[class]; first != "" {
			return nil, fmt.Errorf("Preferred address: an interface takes one %s address, not %s and %s.", class, first, word)
		}
		seen[class] = word
		out = append(out, word)
	}
	return out, nil
}
