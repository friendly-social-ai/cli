// Package version names the version of the app.
package version

import "runtime/debug"

// build is the version that oku.pkg.toml sets, since oku builds without git.
var build string

// String returns the version the binary was built from, or unknown. It ends with the commit, and with +dirty for
// uncommitted changes.
func String() string {
	if build != "" {
		return build
	}

	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "unknown"
	}

	return info.Main.Version
}
