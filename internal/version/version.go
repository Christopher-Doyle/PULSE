// Package version exposes build metadata injected at link time.
//
// Release builds set these with:
//
//	-ldflags "-X github.com/Christopher-Doyle/PULSE/internal/version.Version=1.0.0
//	          -X github.com/Christopher-Doyle/PULSE/internal/version.Commit=<sha>"
package version

import "runtime/debug"

var (
	// Version is the semantic version of this build ("dev" for local builds).
	Version = "dev"
	// Commit is the VCS revision the binary was built from.
	Commit = ""
)

// Info describes the running build.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// Get returns build metadata, falling back to the VCS stamp embedded by the
// Go toolchain when no commit was injected.
func Get() Info {
	commit := Commit
	if commit == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				if s.Key == "vcs.revision" {
					commit = s.Value
				}
			}
		}
	}
	if commit == "" {
		commit = "unknown"
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}
	return Info{Version: Version, Commit: commit}
}
