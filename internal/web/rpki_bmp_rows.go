package web

import "strconv"

func rpkiTimerRow(keyword, label string) peerOptionRow {
	row := peerOptionRow{Input: keyword, Label: label, Width: "control-number"}
	fallback := adaptiveRPKIExpireDefault
	switch keyword {
	case "retry":
		row.Hint, fallback = "Seconds between a failed query and the next attempt.", adaptiveRPKIRetryDefault
	case "refresh":
		row.Hint, fallback = "Seconds between two polls of the cache.", adaptiveRPKIRefreshDefault
	default:
		row.Hint = "Seconds without a successful refresh until BIRD drops the records."
	}
	row.Empty = strconv.FormatInt(fallback, 10)
	return row
}

func (v adaptiveRPKIFormView) TimerRows() []peerOptionRow {
	rows := make([]peerOptionRow, 0, len(v.Timers))
	for _, timer := range v.Timers {
		row := rpkiTimerRow(timer.Keyword, timer.Label)
		row.Help, row.Value, row.Err = timer.Origin, timer.Value, v.Errs[timer.Input]
		row.Disabled = !timer.Editable || !v.CanSave
		switch {
		case timer.stated.Value != "":
			// An emptied field of an existing block keeps the stated value, not BIRD's default.
			row.Empty = timer.stated.Value
		case rpkiHeadReason(v.server.Unsupported) != "":
			row.Empty = "Inherited"
		}
		rows = append(rows, row)
	}
	return rows
}

func (v rpkiFormView) TimerRows() []peerOptionRow {
	refresh, retry, expire := rpkiTimerRow("refresh", "Refresh"), rpkiTimerRow("retry", "Retry"), rpkiTimerRow("expire", "Expire")
	refresh.Value, retry.Value, expire.Value = numberOrEmpty(v.Server.Refresh), numberOrEmpty(v.Server.Retry), numberOrEmpty(v.Server.Expire)
	expire.Help = "Has to be longer than refresh, or the ROA table times out between updates and every route becomes unknown."
	rows := []peerOptionRow{retry, refresh, expire}
	for i := range rows {
		rows[i].Err = v.Errs[rows[i].Input]
	}
	return rows
}

func (v rpkiFormView) VersionRow() peerOptionRow {
	return peerOptionRow{
		Input: "maxVersion", Label: "Highest RTR version", Value: numberOrEmpty(v.Server.MaxVersion), Err: v.Errs["max_version"],
		Hint: "By default BIRD offers version 2 and steps down if the cache refuses it.",
		Help: "Choose 1 if the session never comes up against a cache that only speaks version 1," +
			" as seen with Cloudflare's public RTR. Needs BIRD 2.16 or later.",
		Segmented: true, Choices: []builderChoiceView{{Value: "1", Label: "1"}, {Value: "2", Label: "2"}},
	}
}

func (v rpkiFormView) EnabledRow() peerOptionRow {
	return enabledRow(v.Server.Enabled, "A disabled server is left out of the config.", v.Errs)
}

func (v bmpFormView) EnabledRow() peerOptionRow {
	return enabledRow(v.Station.Enabled, "A disabled station is left out of the config.", v.Errs)
}

func enabledRow(enabled bool, hint string, errs map[string]string) peerOptionRow {
	return peerOptionRow{Input: "enabled", Label: "Enabled", Hint: hint, Value: onOrEmpty(enabled), Err: errs["enabled"]}
}

// numberOrEmpty shows the 0 that stands for BIRD's default as an empty field.
func numberOrEmpty(value int) string {
	if value == 0 {
		return ""
	}
	return strconv.Itoa(value)
}

func onOrEmpty(on bool) string {
	if on {
		return "on"
	}
	return ""
}

func bmpMonitorRows(pre, post bool) []peerOptionRow {
	return []peerOptionRow{
		{Input: "monitorPre", Label: "Pre-policy routes", Value: onOrEmpty(pre),
			Hint: "What the peer sent. Needs the import table on the peer's channel.",
			Help: "With both views off, the collector still sees sessions go up and down, but no routes."},
		{Input: "monitorPost", Label: "Post-policy routes", Value: onOrEmpty(post),
			Hint: "What the import filters kept."},
	}
}

func (v bmpFormView) MonitorRows() []peerOptionRow {
	return bmpMonitorRows(v.Station.PrePolicy, v.Station.PostPolicy)
}

func (v adaptiveBMPFormView) MonitorRows() []peerOptionRow {
	rows := bmpMonitorRows(v.PrePolicy, v.PostPolicy)
	for i := range rows {
		rows[i].Disabled = !v.IsNew || !v.CanSave
		if !v.IsNew {
			rows[i].Hint += " Read-only here, edit the config file to change it."
		}
	}
	return rows
}

func bmpTxBufferRow(value string, errs map[string]string) peerOptionRow {
	return peerOptionRow{
		Input: "txBufferLimit", Label: "Send buffer limit", Value: value, Empty: "1024",
		Hint: "Megabytes queued for a slow collector before BIRD restarts the session.",
		Help: "Empty keeps BIRD's default of 1024 MB.",
		Err:  errs["txBufferLimit"], Width: "control-number",
	}
}

func (v bmpFormView) TxBufferRow() peerOptionRow {
	return bmpTxBufferRow(numberOrEmpty(v.Station.TxBufferLimit), v.Errs)
}

func (v adaptiveBMPFormView) TxBufferRow() peerOptionRow {
	row := bmpTxBufferRow(v.TxBufferLimit, v.Errs)
	row.Disabled = !v.CanSave || v.TxReadOnly
	switch {
	case v.TxReason != "":
		row.Hint, row.Help = v.TxReason, ""
	case v.TxPresent:
		row.Help = "birdy can change this statement but not remove it. Edit the config file to drop it."
	}
	return row
}
