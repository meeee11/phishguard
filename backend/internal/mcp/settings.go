package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

const SettingsKey = "mcp"

var knownGroups = []string{
	"campaigns", "sites", "smtp", "templates", "scenarios", "attachments",
	"org-units", "persons", "rosters", "notifications", "audit", "drops",
	"beacon", "exetools", "llm", "settings", "dashboard", "search", "ops",
}

func KnownGroups() []string    { return slices.Clone(knownGroups) }
func GroupKnown(g string) bool { return slices.Contains(knownGroups, g) }

type GroupStat struct {
	ID                               string
	ToolCount, ReadCount, WriteCount int
}

var (
	groupStatsOnce sync.Once
	groupStatsList []GroupStat
)

func GroupStats() []GroupStat {
	groupStatsOnce.Do(func() {
		byGroup := make(map[string]*GroupStat, len(knownGroups))
		list := make([]GroupStat, len(knownGroups))
		for i, g := range knownGroups {
			list[i] = GroupStat{ID: g}
			byGroup[g] = &list[i]
		}
		for _, t := range registerTools() {
			if st, ok := byGroup[t.Group]; ok {
				st.ToolCount++
				if deriveReadOnly(t) {
					st.ReadCount++
				} else {
					st.WriteCount++
				}
			}
		}
		groupStatsList = list
	})
	return slices.Clone(groupStatsList)
}

type Settings struct {
	Enabled      bool     `json:"enabled"`
	Groups       []string `json:"groups"`
	AllowSending bool     `json:"allow_sending"`
}

func (s *Settings) Normalize() {
	seen := make(map[string]struct{}, len(s.Groups))
	out := make([]string, 0, len(s.Groups))
	for _, g := range s.Groups {
		if g = strings.TrimSpace(g); g == "" || !GroupKnown(g) {
			continue
		}
		if _, dup := seen[g]; !dup {
			seen[g] = struct{}{}
			out = append(out, g)
		}
	}
	s.Groups = out
}

func (s Settings) GroupAllowed(group string) bool { return slices.Contains(s.Groups, group) }

// NarrowGroups returns a copy of Settings whose allowed groups are intersected with
// a comma-separated client request (strictly narrowing — never expanding beyond server config).
func (s Settings) NarrowGroups(csv string) Settings {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return s
	}
	want := map[string]bool{}
	for g := range strings.SplitSeq(csv, ",") {
		if g = strings.TrimSpace(g); g != "" {
			want[g] = true
		}
	}
	out := make([]string, 0, len(s.Groups))
	for _, g := range s.Groups {
		if want[g] {
			out = append(out, g)
		}
	}
	s.Groups = out
	return s
}

type SettingsStore interface {
	GetSystemSetting(ctx context.Context, key string) (string, bool, error)
}

func LoadSettings(ctx context.Context, st SettingsStore) (Settings, error) {
	raw, ok, err := st.GetSystemSetting(ctx, SettingsKey)
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if ok {
		_ = json.Unmarshal([]byte(raw), &s)
	}
	s.Normalize()
	return s, nil
}
