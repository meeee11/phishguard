// Package i18n loads embedded translation catalogs and renders localized messages.
package i18n

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"phishguard/pkg/msg"
)

//go:embed translations/*.json
var translationFS embed.FS

type Language string

const (
	ZH           Language = "zh"
	EN           Language = "en"
	defaultLang           = ZH
	serverPrefix          = "server."
)

type contextKey struct{}

var (
	serverOnlyNamespaces = []string{"report.", "export.", "mailer."}
	catalog              = make(map[Language]map[string]string)
	loadOnce             sync.Once
	loadErr              error
)

func (l Language) ListSeparator() string {
	if l == EN {
		return ", "
	}
	return "、"
}

func IsServerOnly(key string) bool {
	for _, ns := range serverOnlyNamespaces {
		if strings.HasPrefix(key, ns) {
			return true
		}
	}
	return false
}

func Load() error {
	loadOnce.Do(func() {
		entries, err := translationFS.ReadDir("translations")
		if err != nil {
			loadErr = fmt.Errorf("i18n: read translations dir: %w", err)
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			base := strings.TrimPrefix(strings.TrimSuffix(e.Name(), ".json"), serverPrefix)
			if base == "" {
				loadErr = fmt.Errorf("i18n: catalog %q does not name a language", e.Name())
				return
			}
			data, err := translationFS.ReadFile("translations/" + e.Name())
			if err != nil {
				loadErr = fmt.Errorf("i18n: read %s: %w", e.Name(), err)
				return
			}
			var kv map[string]string
			if err := json.Unmarshal(data, &kv); err != nil {
				loadErr = fmt.Errorf("i18n: parse %s: %w", e.Name(), err)
				return
			}
			lang := Language(base)
			if catalog[lang] == nil {
				catalog[lang] = make(map[string]string, len(kv))
			}
			for k, v := range kv {
				if _, dup := catalog[lang][k]; dup {
					loadErr = fmt.Errorf("i18n: key %q declared twice for %s", k, lang)
					return
				}
				catalog[lang][k] = v
			}
		}
	})
	return loadErr
}

func WithLang(ctx context.Context, lang Language) context.Context {
	return context.WithValue(ctx, contextKey{}, lang)
}

func ParseLanguage(tag string) (Language, bool) {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexByte(tag, ';'); i >= 0 {
		tag = tag[:i]
	}
	if i := strings.IndexAny(tag, "-_"); i >= 0 {
		tag = tag[:i]
	}
	switch strings.TrimSpace(tag) {
	case "zh":
		return ZH, true
	case "en":
		return EN, true
	default:
		return "", false
	}
}

func LanguageFromAcceptHeader(header string) Language {
	var bestLang Language
	bestQ, found := -1.0, false
	for part := range strings.SplitSeq(header, ",") {
		tok := strings.TrimSpace(part)
		if tok == "" {
			continue
		}
		q := 1.0
		if tag, params, hasParams := strings.Cut(tok, ";"); hasParams {
			tok = strings.TrimSpace(tag)
			for p := range strings.SplitSeq(params, ";") {
				p = strings.TrimSpace(p)
				if len(p) >= 2 && (p[0] == 'q' || p[0] == 'Q') && p[1] == '=' {
					if v, err := strconv.ParseFloat(strings.TrimSpace(p[2:]), 64); err == nil {
						q = v
					}
					break
				}
			}
		}
		if q <= 0 {
			continue
		}
		if lang, ok := ParseLanguage(tok); ok && (!found || q > bestQ) {
			bestLang, bestQ, found = lang, q, true
		}
	}
	if found {
		return bestLang
	}
	return defaultLang
}

func RequestLang(r *http.Request) Language {
	if r == nil {
		return defaultLang
	}
	if lang, ok := ParseLanguage(r.URL.Query().Get("lang")); ok {
		return lang
	}
	return LanguageFromAcceptHeader(r.Header.Get("Accept-Language"))
}

func Lang(ctx context.Context) Language {
	if v, ok := ctx.Value(contextKey{}).(Language); ok {
		return v
	}
	return defaultLang
}

func Render(lang Language, m msg.Message) string {
	if !m.Key.Valid() {
		return m.Text
	}
	tmpl := Template(lang, string(m.Key))
	if tmpl == string(m.Key) {
		return tmpl
	}
	if out, err := msg.Render(tmpl, m.Params, lang.ListSeparator()); err == nil {
		return out
	}
	return tmpl
}

func Template(lang Language, key string) string {
	if Load() != nil {
		return key
	}
	if v, ok := catalog[lang][key]; ok {
		return v
	}
	if lang != defaultLang {
		if v, ok := catalog[defaultLang][key]; ok {
			return v
		}
	}
	return key
}

func RenderCtx(ctx context.Context, m msg.Message) string { return Render(Lang(ctx), m) }
func T(ctx context.Context, key string) string            { return Template(Lang(ctx), key) }
func TL(lang Language, key string) string                 { return Template(lang, key) }
