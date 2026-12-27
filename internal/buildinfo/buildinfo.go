// Package buildinfo holds birdy's version string.
package buildinfo

// Version is the build version. The release build overrides it with the git
// tag via -ldflags "-X github.com/valcryst/birdy-ng/internal/buildinfo.Version=...".
// A source build leaves it at this default. labrunner-ng states the same number,
// a test over there and the release workflow compare them.
var Version = "1.0.0"

// Commit identifies the exact source revision for development-channel update
// checks. Release builds may leave it empty because their version tag is enough.
var Commit = "unknown"
