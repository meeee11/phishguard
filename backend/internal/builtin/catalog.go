package builtin

import (
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"

	domainflow "phishguard/internal/domain/flow"
	domainkit "phishguard/internal/domain/kit"
)

//go:embed data
var embeddedData embed.FS

type localizedText struct {
	ZH string `json:"zh"`
	EN string `json:"en"`
}

func (l localizedText) pick(isEN bool) string {
	if isEN && strings.TrimSpace(l.EN) != "" {
		return l.EN
	}
	if strings.TrimSpace(l.ZH) != "" {
		return l.ZH
	}
	return l.EN
}

type rawScenarioTransition struct {
	domainkit.ScenarioTransitionSnapshot
	ActionConfigEN string `json:"action_config_en,omitempty"`
}

type rawScenarioPage struct {
	Path           string                   `json:"path"`
	Title          localizedText            `json:"title"`
	PageType       string                   `json:"page_type"`
	HTMLBase       string                   `json:"html_base"`
	ConfigJSON     string                   `json:"config_json"`
	TrackBehaviors string                   `json:"track_behaviors,omitempty"`
	RequireToken   *int                     `json:"require_token,omitempty"`
	SortOrder      int                      `json:"sort_order"`
	Pos            domainflow.CanvasNodePos `json:"pos"`
	Transitions    []rawScenarioTransition  `json:"transitions"`
}

type loadedEmail struct {
	Type                           string        `json:"type"`
	Subject                        localizedText `json:"subject"`
	Notes                          localizedText `json:"notes"`
	LinkLabels                     string        `json:"link_labels"`
	zhHTML, zhText, enHTML, enText string
}

type loadedScenario struct {
	AccessPolicy     domainflow.AccessPolicy  `json:"access_policy"`
	CompletionPath   string                   `json:"completion_path"`
	ReentryPolicy    domainflow.ReentryPolicy `json:"reentry_policy"`
	DecisionHosts    []string                 `json:"decision_hosts,omitempty"`
	EntryPagePath    string                   `json:"entry_page_path"`
	LayoutHTML       string                   `json:"layout_html,omitempty"`
	Pages            []rawScenarioPage        `json:"pages"`
	themeCSS         string
	pagesZH, pagesEN map[string]string
}

type rawBlueprintMeta struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Order    int    `json:"order"`
}

type loadedKit struct {
	ID          string            `json:"id"`
	Order       int               `json:"order"`
	Name        localizedText     `json:"name"`
	Description localizedText     `json:"description"`
	Category    string            `json:"category"`
	Channel     string            `json:"channel"`
	Difficulty  string            `json:"difficulty"`
	AccentColor string            `json:"accent_color"`
	Tags        []string          `json:"tags"`
	Highlights  []string          `json:"highlights"`
	HasEmail    bool              `json:"has_email"`
	HasScenario bool              `json:"has_scenario"`
	Blueprint   *rawBlueprintMeta `json:"blueprint,omitempty"`
	email       *loadedEmail
	scenario    *loadedScenario
}

type loadedPagePreset struct {
	ID             string        `json:"id"`
	Order          int           `json:"order"`
	Name           localizedText `json:"name"`
	Description    localizedText `json:"description"`
	Category       string        `json:"category"`
	PageType       string        `json:"page_type"`
	DefaultPath    string        `json:"default_path"`
	ConfigJSON     string        `json:"config_json"`
	HTMLBase       string        `json:"html_base"`
	zhHTML, enHTML string
}

type catalogState struct {
	kits            []loadedKit
	kitsByID        map[string]loadedKit
	blueprints      []loadedKit
	blueprintsByID  map[string]loadedKit
	presets         []loadedPagePreset
	kitsZHOnce      sync.Once
	kitsENOnce      sync.Once
	kitsZH          []domainkit.DrillKit
	kitsEN          []domainkit.DrillKit
	presetsZHOnce   sync.Once
	presetsENOnce   sync.Once
	presetsZH       []domainkit.PagePreset
	presetsEN       []domainkit.PagePreset
	blueprintsOnce  sync.Once
	blueprintsCache []domainflow.ScenarioBlueprintSummary
	err             error
}

var (
	catalogOnce sync.Once
	catalog     *catalogState
)

func loadCatalog() *catalogState {
	catalogOnce.Do(func() {
		st, err := buildCatalog()
		st.err = err
		catalog = st
	})
	return catalog
}

func readFileStr(p string) (string, error) {
	b, err := fs.ReadFile(embeddedData, p)
	return string(b), err
}

func readJSON(p string, dst any) error {
	raw, err := fs.ReadFile(embeddedData, p)
	if err != nil {
		return fmt.Errorf("read %s: %w", p, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("parse %s: %w", p, err)
	}
	return nil
}

func readHTMLPair(base string) (string, string, error) {
	zh, err := readFileStr(base + ".zh.html")
	if err != nil {
		return "", "", fmt.Errorf("read %s.zh.html: %w", base, err)
	}
	en, err := readFileStr(base + ".en.html")
	if err != nil {
		return "", "", fmt.Errorf("read %s.en.html: %w", base, err)
	}
	return zh, en, nil
}

func orderLess(aOrd int, aID string, bOrd int, bID string) bool {
	return aOrd < bOrd || (aOrd == bOrd && aID < bID)
}

func buildCatalog() (*catalogState, error) {
	st := &catalogState{
		kitsByID:       make(map[string]loadedKit),
		blueprintsByID: make(map[string]loadedKit),
	}
	kitEntries, err := fs.ReadDir(embeddedData, "data/kits")
	if err != nil {
		return st, fmt.Errorf("read embedded kits dir: %w", err)
	}
	for _, ent := range kitEntries {
		if !ent.IsDir() {
			continue
		}
		dir := path.Join("data/kits", ent.Name())
		var lk loadedKit
		if err := readJSON(path.Join(dir, "kit.json"), &lk); err != nil {
			return st, err
		}
		if lk.HasEmail {
			em := &loadedEmail{}
			if err := readJSON(path.Join(dir, "email/manifest.json"), em); err != nil {
				return st, err
			}
			for _, f := range []struct {
				name string
				dst  *string
			}{{"zh.html", &em.zhHTML}, {"zh.txt", &em.zhText}, {"en.html", &em.enHTML}, {"en.txt", &em.enText}} {
				if *f.dst, err = readFileStr(path.Join(dir, "email", f.name)); err != nil {
					return st, fmt.Errorf("read %s/email/%s: %w", dir, f.name, err)
				}
			}
			lk.email = em
		}
		if lk.HasScenario {
			ls := &loadedScenario{}
			if err := readJSON(path.Join(dir, "scenario/manifest.json"), ls); err != nil {
				return st, err
			}
			ls.themeCSS, _ = readFileStr(path.Join(dir, "scenario/theme.css"))
			ls.pagesZH, ls.pagesEN = make(map[string]string, len(ls.Pages)), make(map[string]string, len(ls.Pages))
			for _, pg := range ls.Pages {
				if pg.HTMLBase != "" {
					if ls.pagesZH[pg.HTMLBase], ls.pagesEN[pg.HTMLBase], err = readHTMLPair(path.Join(dir, "scenario/pages", pg.HTMLBase)); err != nil {
						return st, err
					}
				}
			}
			lk.scenario = ls
		}
		st.kits = append(st.kits, lk)
		st.kitsByID[lk.ID] = lk
		if lk.Blueprint != nil && strings.TrimSpace(lk.Blueprint.ID) != "" && lk.scenario != nil {
			st.blueprints = append(st.blueprints, lk)
			st.blueprintsByID[lk.Blueprint.ID] = lk
		}
	}
	sort.Slice(st.kits, func(i, j int) bool {
		return orderLess(st.kits[i].Order, st.kits[i].ID, st.kits[j].Order, st.kits[j].ID)
	})
	sort.Slice(st.blueprints, func(i, j int) bool {
		return orderLess(st.blueprints[i].Blueprint.Order, st.blueprints[i].Blueprint.ID, st.blueprints[j].Blueprint.Order, st.blueprints[j].Blueprint.ID)
	})
	presetEntries, err := fs.ReadDir(embeddedData, "data/page_presets")
	if err != nil {
		return st, fmt.Errorf("read embedded page_presets dir: %w", err)
	}
	for _, ent := range presetEntries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		var lp loadedPagePreset
		if err := readJSON(path.Join("data/page_presets", ent.Name()), &lp); err != nil {
			return st, err
		}
		if lp.zhHTML, lp.enHTML, err = readHTMLPair(path.Join("data/page_presets", lp.HTMLBase)); err != nil {
			return st, err
		}
		st.presets = append(st.presets, lp)
	}
	sort.Slice(st.presets, func(i, j int) bool {
		return orderLess(st.presets[i].Order, st.presets[i].ID, st.presets[j].Order, st.presets[j].ID)
	})
	return st, nil
}

func isEnglishLocale(locale string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en")
}
func pickStr(isEN bool, zh, en string) string {
	if isEN {
		return en
	}
	return zh
}
func maybeAccent(s, accent string, resolve bool) string {
	if resolve {
		return domainkit.ApplyAccent(s, accent)
	}
	return s
}

func (lk loadedKit) materialize(locale string, resolveAccent bool) domainkit.DrillKit {
	isEN, accent := isEnglishLocale(locale), domainkit.SanitizeAccentColor(lk.AccentColor)
	out := domainkit.DrillKit{
		ID: lk.ID, Source: domainkit.SourceBuiltin, Name: lk.Name.pick(isEN), Description: lk.Description.pick(isEN),
		Category: lk.Category, Channel: lk.Channel, Difficulty: lk.Difficulty, AccentColor: accent,
		Tags: append([]string{}, lk.Tags...), Highlights: append([]string{}, lk.Highlights...),
	}
	if lk.email != nil {
		out.Email = &domainkit.EmailSnapshot{
			Name: out.Name, Type: lk.email.Type, Subject: lk.email.Subject.pick(isEN),
			HTMLBody: maybeAccent(pickStr(isEN, lk.email.zhHTML, lk.email.enHTML), accent, resolveAccent),
			TextBody: pickStr(isEN, lk.email.zhText, lk.email.enText), Notes: lk.email.Notes.pick(isEN), LinkLabels: lk.email.LinkLabels,
		}
	}
	if ls := lk.scenario; ls != nil {
		layout := make(map[string]domainflow.CanvasNodePos, len(ls.Pages))
		pages := make([]domainkit.ScenarioPageSnapshot, len(ls.Pages))
		for i, pg := range ls.Pages {
			trans := make([]domainkit.ScenarioTransitionSnapshot, len(pg.Transitions))
			for j, tr := range pg.Transitions {
				snap := tr.ScenarioTransitionSnapshot
				if isEN && strings.TrimSpace(tr.ActionConfigEN) != "" {
					snap.ActionConfig = tr.ActionConfigEN
				}
				trans[j] = snap
			}
			layout[strings.TrimPrefix(pg.Path, "/")] = pg.Pos
			var reqTokPtr *int
			if pg.RequireToken != nil {
				v := *pg.RequireToken
				reqTokPtr = &v
			} else {
				v := 1
				reqTokPtr = &v
			}
			pages[i] = domainkit.ScenarioPageSnapshot{
				Path: pg.Path, Title: pg.Title.pick(isEN), PageType: pg.PageType,
				HTMLContent: domainflow.EnsureViewportMeta(maybeAccent(pickStr(isEN, ls.pagesZH[pg.HTMLBase], ls.pagesEN[pg.HTMLBase]), accent, resolveAccent)),
				ConfigJSON:  pg.ConfigJSON, TrackBehaviors: pg.TrackBehaviors, RequireToken: reqTokPtr, SortOrder: pg.SortOrder, Transitions: trans,
			}
		}
		out.Scenario = &domainkit.ScenarioSnapshot{
			FormatVersion: "1.0", Name: out.Name, Description: out.Description, LayoutHTML: ls.LayoutHTML, ThemeCSS: maybeAccent(ls.themeCSS, accent, resolveAccent),
			EntryPagePath: ls.EntryPagePath, AccessPolicy: string(ls.AccessPolicy), CompletionPath: ls.CompletionPath,
			Config: &domainkit.ScenarioConfigSnapshot{ReentryPolicy: ls.ReentryPolicy, DecisionHosts: append([]string(nil), ls.DecisionHosts...), CanvasLayout: layout},
			Pages:  pages,
		}
	}
	out.Normalize()
	return out
}

func ListKits(locale string) []domainkit.DrillKit {
	st := loadCatalog()
	if st.err != nil {
		return nil
	}
	if isEnglishLocale(locale) {
		st.kitsENOnce.Do(func() {
			out := make([]domainkit.DrillKit, len(st.kits))
			for i, lk := range st.kits {
				out[i] = lk.materialize("en-US", true)
			}
			st.kitsEN = out
		})
		return append([]domainkit.DrillKit(nil), st.kitsEN...)
	}
	st.kitsZHOnce.Do(func() {
		out := make([]domainkit.DrillKit, len(st.kits))
		for i, lk := range st.kits {
			out[i] = lk.materialize("zh-CN", true)
		}
		st.kitsZH = out
	})
	return append([]domainkit.DrillKit(nil), st.kitsZH...)
}

func getKit(id, locale string, resolveAccent bool) (domainkit.DrillKit, bool) {
	if st := loadCatalog(); st.err == nil {
		if lk, ok := st.kitsByID[id]; ok {
			return lk.materialize(locale, resolveAccent), true
		}
	}
	return domainkit.DrillKit{}, false
}

func GetKit(id, locale string) (domainkit.DrillKit, bool)    { return getKit(id, locale, true) }
func GetKitRaw(id, locale string) (domainkit.DrillKit, bool) { return getKit(id, locale, false) }
func IsBuiltinID(id string) bool {
	st := loadCatalog()
	_, ok := st.kitsByID[id]
	return st.err == nil && ok
}

func (lk loadedKit) blueprintSummary() domainflow.ScenarioBlueprintSummary {
	pageCount := 0
	if lk.scenario != nil {
		pageCount = len(lk.scenario.Pages)
	}
	return domainflow.ScenarioBlueprintSummary{
		ID:          lk.Blueprint.ID,
		Name:        lk.Name.ZH,
		NameEN:      lk.Name.EN,
		Description: lk.Description.ZH,
		DescEN:      lk.Description.EN,
		Category:    cmp.Or(lk.Blueprint.Category, lk.Category),
		PageCount:   pageCount,
		Highlights:  append([]string{}, lk.Highlights...),
	}
}

func ListScenarioBlueprints() []domainflow.ScenarioBlueprintSummary {
	st := loadCatalog()
	if st.err != nil {
		return nil
	}
	st.blueprintsOnce.Do(func() {
		out := make([]domainflow.ScenarioBlueprintSummary, len(st.blueprints))
		for i, lk := range st.blueprints {
			out[i] = lk.blueprintSummary()
		}
		st.blueprintsCache = out
	})
	return append([]domainflow.ScenarioBlueprintSummary(nil), st.blueprintsCache...)
}

func GetScenarioBlueprint(id, locale string) (domainkit.DrillKit, domainflow.ScenarioBlueprintSummary, bool) {
	if st := loadCatalog(); st.err == nil {
		if lk, ok := st.blueprintsByID[id]; ok {
			return lk.materialize(locale, true), lk.blueprintSummary(), true
		}
	}
	return domainkit.DrillKit{}, domainflow.ScenarioBlueprintSummary{}, false
}

func ListPagePresets(locale string) []domainkit.PagePreset {
	st := loadCatalog()
	if st.err != nil {
		return nil
	}
	build := func(isEN bool) []domainkit.PagePreset {
		out := make([]domainkit.PagePreset, len(st.presets))
		for i, lp := range st.presets {
			out[i] = domainkit.PagePreset{
				ID: lp.ID, Name: lp.Name.pick(isEN), Description: lp.Description.pick(isEN),
				Category: lp.Category, PageType: lp.PageType, DefaultPath: lp.DefaultPath, ConfigJSON: lp.ConfigJSON,
				HTMLContent: domainkit.ApplyAccent(pickStr(isEN, lp.zhHTML, lp.enHTML), domainkit.DefaultAccentColor),
			}
		}
		return out
	}
	if isEnglishLocale(locale) {
		st.presetsENOnce.Do(func() { st.presetsEN = build(true) })
		return append([]domainkit.PagePreset(nil), st.presetsEN...)
	}
	st.presetsZHOnce.Do(func() { st.presetsZH = build(false) })
	return append([]domainkit.PagePreset(nil), st.presetsZH...)
}
