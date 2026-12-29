// Package version holds build-time identity stamped with -ldflags -X.
package version

import (
	"fmt"
	"runtime/debug"
	"strings"
)

// Version, Commit, and BuildTime are set at link time. Unstamped builds keep
// the defaults below and fill missing commit data from Go VCS build info.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

// Info is the resolved version identity for logs, the CLI, and the admin API.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
}

// Current returns the stamped identity, filling gaps from debug.ReadBuildInfo
// when the binary was built without -ldflags -X.
func Current() Info {
	info := Info{
		Version:   strings.TrimSpace(Version),
		Commit:    strings.TrimSpace(Commit),
		BuildTime: strings.TrimSpace(BuildTime),
	}
	if info.Version == "" {
		info.Version = "dev"
	}
	if info.Commit == "" {
		info.Commit = "unknown"
	}
	if info.BuildTime == "" {
		info.BuildTime = "unknown"
	}

	build, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	var revision, vcsTime string
	dirty := false
	for _, setting := range build.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.time":
			vcsTime = setting.Value
		case "vcs.modified":
			dirty = setting.Value == "true"
		}
	}
	if info.Commit == "unknown" && revision != "" {
		info.Commit = revision
	}
	if info.BuildTime == "unknown" && vcsTime != "" {
		info.BuildTime = vcsTime
	}
	if info.Version == "dev" && revision != "" {
		short := revision
		if len(short) > 7 {
			short = short[:7]
		}
		info.Version = "dev-" + short
		if dirty {
			info.Version += "-dirty"
		}
	}
	return info
}

// String formats the identity for the version subcommand.
func String() string {
	info := Current()
	return fmt.Sprintf("version: %s\ncommit: %s\nbuild_time: %s\n", info.Version, info.Commit, info.BuildTime)
}
