package exebuild

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"fishtool/internal/logutil"
)

type StepDefinitionMeta struct {
	Name         string          `json:"name"`
	Label        string          `json:"label"`
	Description  string          `json:"description"`
	Schema       json.RawMessage `json:"params"`
	Requires     []string        `json:"requires"`
	TemplateVars []string        `json:"template_vars"`
}

type StepRegistry struct {
	mu             sync.RWMutex
	defs           map[string]StepDefinition
	varOwnersCache map[string]string
}

func NewStepRegistry() *StepRegistry {
	return &StepRegistry{
		defs:           make(map[string]StepDefinition),
		varOwnersCache: make(map[string]string),
	}
}

func (r *StepRegistry) Register(def StepDefinition) {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := def.Name()
	if _, exists := r.defs[name]; exists {
		panic(fmt.Sprintf("exebuild: step definition %q registered twice", name))
	}
	r.defs[name] = def
	owners := make(map[string]string, len(r.varOwnersCache))
	for k, v := range r.varOwnersCache {
		owners[k] = v
	}
	if p, ok := def.(TemplateVarsProvider); ok {
		for _, key := range p.TemplateVarKeys() {
			owners[key] = name
		}
	}
	r.varOwnersCache = owners
}

func (r *StepRegistry) List() []StepDefinitionMeta {
	r.mu.RLock()
	defer r.mu.RUnlock()
	meta := make([]StepDefinitionMeta, 0, len(r.defs))
	for _, d := range r.defs {
		m := StepDefinitionMeta{Name: d.Name(), Label: d.Label(), Description: d.Description(), Schema: d.Schema()}
		if p, ok := d.(RequiresProvider); ok {
			m.Requires = MarkerList(p.Requires())
		}
		if p, ok := d.(TemplateVarsProvider); ok {
			m.TemplateVars = p.TemplateVarKeys()
		}
		meta = append(meta, m)
	}
	sort.Slice(meta, func(i, j int) bool { return meta[i].Name < meta[j].Name })
	return meta
}

func (r *StepRegistry) TemplateVarOwners() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.varOwnersCache
}

func (r *StepRegistry) Resolve(configs []StepConfig) ([]Step, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	steps := make([]Step, 0, len(configs))
	for _, cfg := range configs {
		def, ok := r.defs[cfg.Step]
		if !ok {
			return nil, fmt.Errorf("exebuild: unknown step %q", cfg.Step)
		}
		step, err := def.New(cfg.Params)
		if err != nil {
			return nil, fmt.Errorf("exebuild: step %q: %w", cfg.Step, err)
		}
		steps = append(steps, step)
	}
	return steps, nil
}

func (r *StepRegistry) Get(name string) StepDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.defs[name]
}

func SortSteps(steps []Step) {
	sort.SliceStable(steps, func(i, j int) bool {
		if oi, oj := stageOrdinal(steps[i].Stage()), stageOrdinal(steps[j].Stage()); oi != oj {
			return oi < oj
		}
		return steps[i].Priority() < steps[j].Priority()
	})
}

func ValidateCompatibility(steps []Step, template Template) error {
	for _, s := range steps {
		if r, ok := s.(RequiresProvider); ok {
			for _, p := range r.Requires() {
				if !strings.Contains(template.Source, Marker(p)) {
					return fmt.Errorf("step %q requires marker %s which is missing from template %q — add the marker at the documented position or disable the step",
						s.Name(), Marker(p), template.Name)
				}
			}
		}
		if c, ok := s.(TemplateContractProvider); ok {
			for _, id := range c.TemplateContract() {
				if !strings.Contains(template.Source, id) {
					return fmt.Errorf("step %q requires template identifier %q which is missing from template %q", s.Name(), id, template.Name)
				}
			}
		}
	}
	return nil
}

func InjectAll(source string, steps []Step, stepCtx StepContext) (string, error) {
	collected := make(map[InjectPoint][]string)
	for _, s := range steps {
		inj, err := s.Inject(stepCtx)
		if err != nil {
			return source, fmt.Errorf("step %q inject: %w", s.Name(), err)
		}
		for point, code := range inj.Code {
			if strings.TrimSpace(code) != "" {
				collected[point] = append(collected[point], code)
			}
		}
	}
	for point, fragments := range collected {
		marker := Marker(point)
		if !strings.Contains(source, marker) {
			return source, fmt.Errorf("injection point %q not found in template", point)
		}
		source = strings.ReplaceAll(source, marker, strings.Join(fragments, "\n"))
	}
	for _, point := range AllInjectPoints() {
		source = strings.ReplaceAll(source, Marker(point), "")
	}
	return source, nil
}

func SubstituteVars(source string, vars map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, k, v)
	}
	return strings.NewReplacer(pairs...).Replace(source)
}

var residualVarRE = regexp.MustCompile(`\{\{\s*[A-Z][A-Z0-9_]*\s*\}\}`)

func FindResidualPlaceholders(source string, enabledVars map[string]bool, varOwners map[string]string) (errs, warns []string) {
	seen := make(map[string]bool)
	for _, m := range residualVarRE.FindAllString(source, -1) {
		token := strings.TrimSpace(m)
		if seen[token] || enabledVars[token] {
			continue
		}
		seen[token] = true
		if owner, ok := varOwners[token]; ok {
			errs = append(errs, "template uses "+token+" which is only provided by step \""+owner+"\" (not enabled in this build)")
		} else {
			warns = append(warns, "unrecognized placeholder "+token+" left in source")
		}
	}
	sort.Strings(errs)
	sort.Strings(warns)
	return errs, warns
}

var (
	schemaAttachmentPathsCache sync.Map
	attachmentFormatToken      = []byte("attachment")
)

func AttachmentIDsFromConfigs(configs []StepConfig, getDef func(string) StepDefinition) []string {
	if getDef == nil {
		return nil
	}
	var ids []string
	for _, cfg := range configs {
		if len(cfg.Params) == 0 {
			continue
		}
		def := getDef(cfg.Step)
		if def == nil {
			continue
		}
		paths := cachedAttachmentPathsInSchema(def.Schema())
		if len(paths) == 0 {
			continue
		}
		var value any
		if json.Unmarshal(cfg.Params, &value) != nil {
			continue
		}
		for _, p := range paths {
			lookupPathStrings(value, p, &ids)
		}
	}
	return ids
}

func cachedAttachmentPathsInSchema(schema json.RawMessage) []string {
	if len(schema) == 0 || (!bytes.Contains(schema, attachmentFormatToken) && !bytes.Contains(schema, []byte("ATTACHMENT"))) {
		return nil
	}
	key := string(schema)
	if v, ok := schemaAttachmentPathsCache.Load(key); ok {
		return v.([]string)
	}
	paths := attachmentPathsInSchema(schema)
	schemaAttachmentPathsCache.Store(key, paths)
	return paths
}

func attachmentPathsInSchema(schema json.RawMessage) []string {
	var root map[string]any
	if err := json.Unmarshal(schema, &root); err != nil {
		if len(schema) > 0 {
			logutil.Warnf("exebuild: 附件收集: schema 解析失败, 无 schema 声明，跳过")
		}
		return nil
	}
	var paths []string
	walkSchemaFields(root, "", &paths)
	return paths
}

func walkSchemaFields(node map[string]any, prefix string, paths *[]string) {
	if node == nil {
		return
	}
	if f, ok := node["format"].(string); ok && strings.EqualFold(f, "attachment") {
		if prefix != "" {
			*paths = append(*paths, prefix)
		}
		return
	}
	if props, ok := node["properties"].(map[string]any); ok {
		for name, child := range props {
			if cm, ok := child.(map[string]any); ok {
				next := name
				if prefix != "" {
					next = prefix + "." + name
				}
				walkSchemaFields(cm, next, paths)
			}
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		walkSchemaFields(items, prefix, paths)
	}
}

func lookupPathStrings(value any, path string, ids *[]string) {
	parts := strings.Split(path, ".")
	var walk func(cur any, i int)
	walk = func(cur any, i int) {
		if i == len(parts) {
			switch v := cur.(type) {
			case string:
				*ids = appendUnique(*ids, v)
			case []any:
				for _, e := range v {
					if s, ok := e.(string); ok {
						*ids = appendUnique(*ids, s)
					}
				}
			}
			return
		}
		switch v := cur.(type) {
		case map[string]any:
			walk(v[parts[i]], i+1)
		case []any:
			for _, e := range v {
				walk(e, i)
			}
		}
	}
	walk(value, 0)
}
