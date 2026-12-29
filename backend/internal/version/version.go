// Package version provides application version and build provenance.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Build-time variables synced from root VERSION via deploy/scripts/sync-version.mjs.
var (
	Version   = "v2.18.0"
	Commit    = ""
	BuildTime = ""
	Dirty     = ""
)

type Info struct {
	Version     string `json:"version"`
	Commit      string `json:"commit,omitempty"`
	ShortCommit string `json:"short_commit,omitempty"`
	BuildTime   string `json:"build_time,omitempty"`
	Dirty       bool   `json:"dirty,omitempty"`
	GoVersion   string `json:"go_version"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
}

func Get() Info {
	commit, buildTime, dirtyRaw := strings.TrimSpace(Commit), strings.TrimSpace(BuildTime), strings.TrimSpace(Dirty)
	if commit == "" || buildTime == "" || dirtyRaw == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			fill := func(dst *string, val string) {
				if *dst == "" {
					*dst = strings.TrimSpace(val)
				}
			}
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					fill(&commit, s.Value)
				case "vcs.time":
					fill(&buildTime, s.Value)
				case "vcs.modified":
					fill(&dirtyRaw, s.Value)
				}
			}
		}
	}
	shortCommit := commit
	if len(shortCommit) > 7 {
		shortCommit = shortCommit[:7]
	}
	return Info{Normalize(Version), commit, shortCommit, buildTime, strings.EqualFold(dirtyRaw, "true"), runtime.Version(), runtime.GOOS, runtime.GOARCH}
}

func Normalize(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "dev"
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

func (i Info) shortRef() string {
	if i.Dirty {
		return i.ShortCommit + "-dirty"
	}
	return i.ShortCommit
}

func (i Info) BannerLabel() string {
	if i.ShortCommit == "" {
		return i.Version
	}
	return fmt.Sprintf("%s (%s)", i.Version, i.shortRef())
}

func (i Info) CLIString() string {
	parts := make([]string, 0, 3)
	if i.ShortCommit != "" {
		parts = append(parts, "commit "+i.shortRef())
	}
	if i.BuildTime != "" {
		parts = append(parts, "built "+i.BuildTime)
	}
	parts = append(parts, fmt.Sprintf("%s %s/%s", i.GoVersion, i.OS, i.Arch))
	return fmt.Sprintf("phishguard %s (%s)", i.Version, strings.Join(parts, ", "))
}
