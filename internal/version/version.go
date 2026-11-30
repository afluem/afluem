// Package version reports the afluem version.
package version

import "runtime/debug"

// version is set at release time with
// -ldflags "-X github.com/afluem/afluem/internal/version.version=v0.1.0".
var version = ""

// String returns the release tag, the module version when built with go
// install, or "dev".
func String() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}
