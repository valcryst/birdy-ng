package web

import "time"

func (v SettingsView) LocalASNHelp() string {
	if v.AdaptiveMode {
		return "The AS shown on the dashboard. It does not change the local as in your files."
	}
	return "Rendered as define LOCAL_ASN and used in the AS-path loop guard."
}

// IdentityDeferred makes the tab script load the General tab instead of revealing it:
// only a request for that tab reads the config files.
func (v SettingsView) IdentityDeferred() bool {
	return v.AdaptiveMode && v.ConfigIdentity == nil && v.ConfigIdentityErr == ""
}

func (v SettingsView) KernelSwitchRows() []peerOptionRow {
	const help = "Exports only the route BIRD selected for each prefix. Routes that cover configured peers or local" +
		" control-plane addresses are left out. Linux forwarding and the firewall are configured separately."
	return []peerOptionRow{
		{Input: "kernelExportBgpV4", Label: "Install IPv4 BGP routes", Value: onOrEmpty(v.Settings.KernelExportBGPV4),
			Hint: "Can put a full Internet table into the FIB.", Help: help},
		{Input: "kernelExportBgpV6", Label: "Install IPv6 BGP routes", Value: onOrEmpty(v.Settings.KernelExportBGPV6),
			Hint: "Can put a full Internet table into the FIB.", Help: help},
	}
}

func (v SettingsView) KernelValueRows() []peerOptionRow {
	const help = "Sets krt_prefsrc on every route birdy installs into the kernel, static routes included. Typically a loopback."
	return []peerOptionRow{
		{Input: "kernelPrefsrcV4", Label: "IPv4 source address", Hint: "Blank leaves the choice to the kernel.", Help: help,
			Value: v.Settings.KernelPrefSrcV4, Empty: "optional", Width: "control-symbol", Err: v.IdentityErrs["kernelPrefsrcV4"]},
		{Input: "kernelPrefsrcV6", Label: "IPv6 source address", Hint: "Blank leaves the choice to the kernel.", Help: help,
			Value: v.Settings.KernelPrefSrcV6, Empty: "optional", Width: "control-symbol", Err: v.IdentityErrs["kernelPrefsrcV6"]},
		{Input: "kernelNetlinkRxBufferMb", Label: "Netlink receive buffer", Hint: "MiB. Blank keeps the host default.",
			Help: "Raise it if BIRD logs \"Kernel dropped some netlink messages, will resync on next scan\"." +
				" Until that scan the FIB is out of step with BIRD. 16 to 64 MiB is a common fix. Linux only.",
			Value: numberOrEmpty(v.Settings.KernelNetlinkRxBufferMB), Width: "control-number",
			Err: v.IdentityErrs["kernelNetlinkRxBufferMb"]},
	}
}

func (v alertFormView) EnabledRow() peerOptionRow {
	return enabledRow(v.Dest.Enabled, "A disabled destination receives no alerts.", v.Errs)
}

func tokenTime(stamp string) string {
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return stamp
	}
	return at.UTC().Format("2006-01-02 15:04 UTC")
}
