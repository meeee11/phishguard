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
	"overview", "audience", "content", "sites",
	"smtp", "campaigns", "beacon", "builder",
}

func KnownGroups() []string    { return slices.Clone(knownGroups) }
func GroupKnown(g string) bool { return slices.Contains(knownGroups, g) }

type GroupStat struct {
	ID                               string
	ToolCount, ReadCount, WriteCount int
}

var (
	compiledToolsOnce sync.Once
	compiledTools     []Tool
	groupStatsList    []GroupStat
)

func sharedCompiledTools() []Tool {
	compiledToolsOnce.Do(func() {
		tools := registerTools()
		byGroup := make(map[string]*GroupStat, len(knownGroups))
		list := make([]GroupStat, len(knownGroups))
		for i, g := range knownGroups {
			list[i] = GroupStat{ID: g}
			byGroup[g] = &list[i]
		}
		for i := range tools {
			tools[i].readOnly = deriveReadOnly(tools[i])
			tools[i].cachedSchema = tools[i].buildInputSchema()
			ann := map[string]any{"readOnlyHint": tools[i].readOnly, "destructiveHint": !tools[i].readOnly && tools[i].RequiresConfirm}
			if tools[i].readOnly {
				ann["idempotentHint"] = true
			}
			tools[i].cachedAnn = ann
			tools[i].nameLower = strings.ToLower(tools[i].Name)
			tools[i].nameParts = strings.Split(tools[i].nameLower, "_")
			tools[i].groupLower = strings.ToLower(tools[i].Group)
			tools[i].descLower = strings.ToLower(tools[i].Description)
			if st, ok := byGroup[tools[i].Group]; ok {
				st.ToolCount++
				if tools[i].readOnly {
					st.ReadCount++
				} else {
					st.WriteCount++
				}
			}
		}
		compiledTools = tools
		groupStatsList = list
	})
	return compiledTools
}

func GroupStats() []GroupStat {
	sharedCompiledTools()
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
