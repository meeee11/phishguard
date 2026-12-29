package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"phishguard/internal/doctime"
	domainkit "phishguard/internal/domain/kit"
)

type (
	DrillKit       = domainkit.DrillKit
	DrillKitFilter = domainkit.Filter
)

const drillKitCols = `id, kind, name, description, category, channel, difficulty, accent_color, tags_json, highlights_json, email_snapshot_json, scenario_snapshot_json, created_by, created_at, updated_at`

func encodeJSONSlice(items []string) string {
	if len(items) > 0 {
		if raw, err := json.Marshal(items); err == nil {
			return string(raw)
		}
	}
	return "[]"
}
func decodeJSONSlice(raw string) []string {
	var out []string
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &out) != nil || out == nil {
		return []string{}
	}
	return out
}
func scanDrillKit(r rowScanner) (DrillKit, error) {
	var k DrillKit
	var kindStr, tagsRaw, highlightsRaw, emailRaw, scenarioRaw string
	if err := r.Scan(&k.ID, &kindStr, &k.Name, &k.Description, &k.Category, &k.Channel, &k.Difficulty, &k.AccentColor,
		&tagsRaw, &highlightsRaw, &emailRaw, &scenarioRaw, &k.CreatedBy, &k.CreatedAt, &k.UpdatedAt); err != nil {
		return DrillKit{}, err
	}
	k.Source, k.Kind, k.Tags, k.Highlights = domainkit.SourceCustom, domainkit.Kind(kindStr), decodeJSONSlice(tagsRaw), decodeJSONSlice(highlightsRaw)
	if strings.TrimSpace(emailRaw) != "" {
		var em domainkit.EmailSnapshot
		if json.Unmarshal([]byte(emailRaw), &em) == nil {
			k.Email = &em
		}
	}
	if strings.TrimSpace(scenarioRaw) != "" {
		var sc domainkit.ScenarioSnapshot
		if json.Unmarshal([]byte(scenarioRaw), &sc) == nil {
			k.Scenario = &sc
		}
	}
	k.Normalize()
	return k, nil
}
func (s *Store) ListDrillKits(ctx context.Context, f DrillKitFilter) ([]DrillKit, error) {
	var w whereBuilder
	w.eq("kind", strings.TrimSpace(f.Kind))
	w.eq("category", strings.TrimSpace(f.Category))
	w.eq("channel", strings.TrimSpace(f.Channel))
	w.eq("difficulty", strings.TrimSpace(f.Difficulty))
	w.like(strings.TrimSpace(f.Search), "name", "description", "category", "tags_json")
	out, err := queryAll(ctx, s.reader(ctx), `SELECT `+drillKitCols+` FROM drill_kits`+w.sql()+` ORDER BY updated_at DESC, created_at DESC`, w.args, scanDrillKit)
	return out, wrapErr("list drill kits", err)
}
func (s *Store) GetDrillKit(ctx context.Context, id string) (DrillKit, error) {
	k, err := getOne(ctx, s.reader(ctx), `SELECT `+drillKitCols+` FROM drill_kits WHERE id = ?`, []any{id}, scanDrillKit)
	return k, wrapErr("get drill kit", err)
}
func (s *Store) CreateDrillKit(ctx context.Context, k DrillKit) (DrillKit, error) {
	k.Source = domainkit.SourceCustom
	k.Normalize()
	if !k.Kind.Valid() {
		return DrillKit{}, fmt.Errorf("create drill kit: invalid kind %q", k.Kind)
	}
	if strings.TrimSpace(k.ID) == "" {
		k.ID = ""
		if err := ensureID(&k.ID); err != nil {
			return DrillKit{}, err
		}
	}
	now := doctime.Now()
	k.CreatedAt, k.UpdatedAt = now, now
	emailRaw, scenarioRaw, err := marshalKitSnapshots(k)
	if err != nil {
		return DrillKit{}, err
	}
	return execRet(ctx, s.executor(ctx), k, "create drill kit",
		`INSERT INTO drill_kits (`+drillKitCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, string(k.Kind), k.Name, k.Description, k.Category, k.Channel, k.Difficulty, k.AccentColor,
		encodeJSONSlice(k.Tags), encodeJSONSlice(k.Highlights), emailRaw, scenarioRaw, k.CreatedBy, k.CreatedAt, k.UpdatedAt)
}
func (s *Store) UpdateDrillKit(ctx context.Context, k DrillKit) (DrillKit, error) {
	k.Source = domainkit.SourceCustom
	k.Normalize()
	if !k.Kind.Valid() {
		return DrillKit{}, fmt.Errorf("update drill kit: invalid kind %q", k.Kind)
	}
	k.UpdatedAt = doctime.Now()
	emailRaw, scenarioRaw, err := marshalKitSnapshots(k)
	if err != nil {
		return DrillKit{}, err
	}
	if err := execMustAffect(ctx, s.executor(ctx),
		`UPDATE drill_kits SET kind=?, name=?, description=?, category=?, channel=?, difficulty=?, accent_color=?, tags_json=?, highlights_json=?, email_snapshot_json=?, scenario_snapshot_json=?, updated_at=? WHERE id=?`,
		string(k.Kind), k.Name, k.Description, k.Category, k.Channel, k.Difficulty, k.AccentColor,
		encodeJSONSlice(k.Tags), encodeJSONSlice(k.Highlights), emailRaw, scenarioRaw, k.UpdatedAt, k.ID); err != nil {
		return DrillKit{}, wrapErr("update drill kit", err)
	}
	return s.GetDrillKit(ctx, k.ID)
}
func (s *Store) DeleteDrillKit(ctx context.Context, id string) error {
	return wrapErr("delete drill kit", deleteByID(ctx, s.executor(ctx), "drill_kits", id))
}
func marshalKitSnapshots(k DrillKit) (emailRaw, scenarioRaw string, err error) {
	if k.HasEmail && k.Email != nil {
		b, err := json.Marshal(k.Email)
		if err != nil {
			return "", "", fmt.Errorf("marshal email snapshot: %w", err)
		}
		emailRaw = string(b)
	}
	if k.HasScenario && k.Scenario != nil {
		b, err := json.Marshal(k.Scenario)
		if err != nil {
			return "", "", fmt.Errorf("marshal scenario snapshot: %w", err)
		}
		scenarioRaw = string(b)
	}
	return emailRaw, scenarioRaw, nil
}
