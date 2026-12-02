// Package buildinfo identifies the executable serving a command or control request.
package buildinfo

import (
	"fmt"
	"runtime/debug"
)

// Set by the release build after verifying the tag against HEAD.
var release, revision, timestamp string

type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Built   string `json:"built"`
}

func Current() Info {
	info := Info{Version: "dev", Commit: "unknown", Built: "unknown"}
	if b, ok := debug.ReadBuildInfo(); ok {
		dirty := false
		for _, s := range b.Settings {
			switch s.Key {
			case "vcs.revision":
				info.Commit = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
		if dirty {
			info.Version = "dev-dirty"
		}
	}
	if release != "" && revision != "" && timestamp != "" {
		return Info{Version: release, Commit: revision, Built: timestamp}
	}
	if revision != "" {
		info.Commit = revision
	}
	if timestamp != "" {
		info.Built = timestamp
	}
	return info
}

// Label is the short build identity shown in the dashboard and splash screen.
func (i Info) Label() string {
	if i.Version != "dev" && i.Version != "dev-dirty" {
		return i.Version
	}
	if i.Commit != "" && i.Commit != "unknown" {
		return i.Version + " " + i.Commit[:min(len(i.Commit), 8)]
	}
	if i.Built != "" && i.Built != "unknown" {
		return i.Version + " " + i.Built
	}
	return i.Version + " (unidentified)"
}

func (i Info) String() string {
	return fmt.Sprintf("%s (commit %s, built %s)", i.Version, i.Commit, i.Built)
}
