package web

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type internalOptionKind uint8

const (
	internalSwitch internalOptionKind = iota
	internalNumber
	internalLearn
	internalText
)

type internalOption struct {
	Key, Label, Hint, Help string
	Kind                   internalOptionKind
	Min, Max               int64
}

func (o internalOption) input() string { return "opt_" + strings.ReplaceAll(o.Key, " ", "_") }

const mergePathsLimit = "merge paths limit"

const kernelRestartHelp = " Changing it restarts the protocol; unless persist is on, BIRD removes its kernel routes for a moment."

var disabledOption = internalOption{Key: "disabled", Label: "Disabled", Hint: "BIRD default: off.",
	Help: "On keeps the protocol in the config, but BIRD does not start it."}

var descriptionOption = internalOption{Key: "description", Label: "Description", Kind: internalText}

// The defaults are those of BIRD 3.3.4.
var internalOptions = map[string][]internalOption{
	"kernel": {
		descriptionOption,
		{Key: "kernel table", Label: "Kernel table", Kind: internalNumber, Min: 1, Max: math.MaxUint32, Hint: "BIRD default: 254 (main).",
			Help: "Linux kernel routing table number for this protocol. Two kernel protocols of the same address family cannot share it; BIRD starts only the first one." + kernelRestartHelp},
		{Key: "persist", Label: "Persist", Hint: "BIRD default: off.",
			Help: "Leaves BIRD's kernel routes in the kernel when BIRD exits or the protocol stops, instead of removing them. Turn it on and apply it first before changing an option that restarts the protocol."},
		{Key: "metric", Label: "Metric", Kind: internalNumber, Max: math.MaxUint32, Hint: "BIRD default: 32.",
			Help: "Kernel metric (priority) for all routes BIRD installs; the lower value wins when several routes exist for a network. Metric 0 leaves the metric undefined, so the OS default or a per-route krt_metric applies." + kernelRestartHelp + " With persist, routes with the old metric stay until you delete them."},
		{Key: "merge paths", Label: "Merge paths (ECMP)", Hint: "BIRD default: off.",
			Help: "Exports the best route and equivalent non-best routes as one ECMP route with several next hops. Default: off." + kernelRestartHelp},
		{Key: mergePathsLimit, Label: "ECMP next hops", Kind: internalNumber, Min: 1, Max: 255, Hint: "BIRD default: 16. Used while merge paths is on.",
			Help: "Maximum number of next hops in one merged route, 1 to 255."},
		{Key: "learn", Label: "Learn", Kind: internalLearn, Hint: "BIRD default: off.",
			Help: "Imports routes added to the kernel by other routing daemons or the administrator. All also imports routes the kernel created itself." + kernelRestartHelp},
		{Key: "scan time", Label: "Scan time (s)", Kind: internalNumber, Max: math.MaxInt32, Hint: "BIRD default: 60. 0 scans only at startup.",
			Help: "Time in seconds between two scans of the kernel routing table." + kernelRestartHelp},
		{Key: "graceful restart", Label: "Graceful restart", Hint: "BIRD default: off.",
			Help: "During graceful restart recovery BIRD defers kernel table synchronization until recovery ends. Import of kernel routes into BIRD continues."},
		{Key: "netlink rx buffer", Label: "Netlink buffer (bytes)", Kind: internalNumber, Min: 1, Max: math.MaxUint32, Hint: "Default: from the operating system.",
			Help: "Size in bytes of the netlink socket receive buffer. The default is set by the OS; raise it if BIRD logs dropped netlink messages."},
		disabledOption,
	},
	"device": {
		descriptionOption,
		{Key: "scan time", Label: "Scan time (s)", Kind: internalNumber, Max: math.MaxInt32, Hint: "BIRD default: 60. 0 scans only at startup.",
			Help: "Time in seconds between scans of the interface list. Linux reports changes asynchronously, so scanning only covers lost notifications."},
		disabledOption,
	},
	"direct": {
		descriptionOption,
		{Key: "check link", Label: "Check link", Hint: "BIRD default: off.",
			Help: "Generates a route only while the interface link is up and withdraws it when the link goes down, for example with the cable unplugged. Changing it restarts the protocol."},
		disabledOption,
	},
}

type internalOptionView struct {
	internalOption
	Value, Written string
	ReadOnly       bool
}

func (o internalOptionView) Row() peerOptionRow {
	row := peerOptionRow{Input: o.input(), Label: o.Label, Hint: o.Hint, Help: o.Help, Value: o.Value, Disabled: o.ReadOnly}
	switch o.Kind {
	case internalNumber:
		row.Width = "control-number"
	case internalSwitch:
		row.Choices = peerOptionChoices(builderSwitchChoices)
	case internalLearn:
		row.Choices = peerOptionChoices([]string{"on", "off", "all"})
	case internalText:
	}
	if len(row.Choices) == 0 {
		return row
	}
	row.Segmented = o.Value == "" || slices.ContainsFunc(row.Choices, func(c builderChoiceView) bool { return c.Value == o.Value })
	if !row.Segmented {
		row.Choices = append(row.Choices, builderChoiceView{Value: o.Value, Label: o.Value})
	}
	return row
}

func readInternalOptions(protocol string, fields configmap.InternalFields, readOnly bool) []*internalOptionView {
	var views []*internalOptionView
	limit := ""
	for _, option := range internalOptions[protocol] {
		view := &internalOptionView{internalOption: option, ReadOnly: readOnly}
		stored := fields.Option(option.Key)
		view.Value, view.Written = stored.Value, stored.Written
		switch {
		case option.Key == "merge paths" && stored.Value != "":
			var readable bool
			if view.Value, limit, readable = splitMergePaths(stored.Value); !readable {
				view.Written = option.Key + " " + stored.Value
			}
		case option.Key == mergePathsLimit:
			// The limit is part of the merge paths statement, so it is locked with it.
			if view.Value = limit; fields.Option("merge paths").Written != "" {
				continue
			}
		case option.Kind == internalText && stored.Value != "":
			text, err := strconv.Unquote(stored.Value)
			if err != nil || strings.ContainsAny(text, "\"\\") {
				view.Written = option.Key + " " + stored.Value
			}
			view.Value = text
		}
		if option.Kind == internalSwitch || option.Kind == internalLearn {
			view.Value = plainSwitch(view.Value)
		}
		views = append(views, view)
	}
	return views
}

func plainSwitch(value string) string {
	switch value {
	case "yes", "true":
		return "on"
	case "no", "false":
		return "off"
	}
	return value
}

func splitMergePaths(value string) (state, limit string, ok bool) {
	words := strings.Fields(value)
	if words[0] == "limit" {
		words = append([]string{"on"}, words...)
	}
	switch {
	case len(words) == 1:
		return words[0], "", true
	case len(words) == 3 && words[1] == "limit":
		return words[0], words[2], true
	}
	return "", "", false
}

func postInternalOptions(form url.Values, options []*internalOptionView) (map[string]string, error) {
	statements := make(map[string]string)
	var problem error
	changed := make(map[string]bool)
	values := make(map[string]string)
	for _, option := range options {
		if option.Written != "" || !form.Has(option.input()) {
			values[option.Key] = option.Value
			continue
		}
		value := strings.TrimSpace(form.Get(option.input()))
		if value != option.Value {
			changed[option.Key], option.Value = true, value
			if err := option.check(); err != nil && problem == nil {
				problem = err
			}
		}
		values[option.Key] = value
	}
	for _, option := range options {
		if !changed[option.Key] || option.Key == mergePathsLimit {
			continue
		}
		statements[option.Key] = option.statement()
	}
	if changed["merge paths"] || changed[mergePathsLimit] {
		statements["merge paths"] = mergePathsStatement(values["merge paths"], values[mergePathsLimit])
		if values["merge paths"] == "" && values[mergePathsLimit] != "" && problem == nil {
			problem = errors.New("ECMP next hops: turn on merge paths first.")
		}
	}
	return statements, problem
}

func mergePathsStatement(state, limit string) string {
	switch {
	case state == "":
		return ""
	case limit == "" || state == "off":
		return "merge paths " + state + ";"
	}
	return "merge paths " + state + " limit " + limit + ";"
}

func (o internalOptionView) statement() string {
	switch {
	case o.Value == "":
		return ""
	case o.Kind == internalText:
		return o.Key + ` "` + o.Value + `";`
	}
	return o.Key + " " + o.Value + ";"
}

func (o internalOptionView) check() error {
	if o.Value == "" {
		return nil
	}
	switch o.Kind {
	case internalText:
		if strings.ContainsAny(o.Value, "\"\\\r\n\x00") {
			return fmt.Errorf("%s: enter text without quotes, backslashes or line breaks.", o.Label)
		}
	case internalNumber:
		number, err := strconv.ParseInt(o.Value, 10, 64)
		if err != nil && !birdc.SymbolName(o.Value) || err == nil && (number < o.Min || number > o.Max) {
			return fmt.Errorf("%s: enter a number from %d to %d, or a define.", o.Label, o.Min, o.Max)
		}
	case internalSwitch, internalLearn:
		if o.Value != "on" && o.Value != "off" && (o.Kind != internalLearn || o.Value != "all") {
			return fmt.Errorf("%s: choose one of the options.", o.Label)
		}
	}
	return nil
}
