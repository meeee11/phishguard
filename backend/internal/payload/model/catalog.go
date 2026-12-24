package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ModuleDef couples declarative metadata (fields + params schema) with
// validation/field-resolution logic. Runtime implementations live in the
// embedded C++ runtime and are keyed by Spec.ID.
type ModuleDef struct {
	Spec          ModuleSpec
	ResolveFields func(inst ModuleInstance) ([]FieldSpec, error)
	Validate      func(inst ModuleInstance) error
}

type ActionDef struct {
	Type            string                                                       `json:"type"`
	Label           string                                                       `json:"label"`
	Description     string                                                       `json:"description"`
	ParamsSchema    json.RawMessage                                              `json:"params_schema,omitempty"`
	RequiresDesktop bool                                                         `json:"requires_desktop,omitempty"`
	Validate        func(params json.RawMessage, profile *BehaviorProfile) error `json:"-"`
}

type Catalog struct {
	modules map[string]*ModuleDef
	actions map[string]*ActionDef
}

var instanceIDRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var fieldKeyRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)

func NewCatalog() *Catalog {
	c := &Catalog{modules: map[string]*ModuleDef{}, actions: map[string]*ActionDef{}}
	c.registerSystemIdentity()
	c.registerSystemOS()
	c.registerSystemNetwork()
	c.registerProcessList()
	c.registerScreenCapture()
	c.registerEnvGet()
	c.registerFSStat()
	c.registerRegistryGet()
	c.registerCustomFields()
	c.registerActions()
	return c
}

func (c *Catalog) register(m *ModuleDef)  { c.modules[m.Spec.ID] = m }
func (c *Catalog) registerA(a *ActionDef) { c.actions[a.Type] = a }

func (c *Catalog) Module(id string) (*ModuleDef, bool) {
	m, ok := c.modules[id]
	return m, ok
}

func (c *Catalog) StaticModules() []ModuleSpec {
	out := make([]ModuleSpec, 0, len(c.modules))
	for _, m := range c.modules {
		out = append(out, m.Spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (c *Catalog) Actions() []ActionDef {
	out := make([]ActionDef, 0, len(c.actions))
	for _, a := range c.actions {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

func (c *Catalog) Action(typ string) (*ActionDef, bool) {
	a, ok := c.actions[typ]
	return a, ok
}

func (c *Catalog) ResolveFields(inst ModuleInstance) ([]FieldSpec, error) {
	def, ok := c.modules[inst.Type]
	if !ok {
		return nil, fmt.Errorf("unknown module type %q", inst.Type)
	}
	all := def.Spec.Fields
	var err error
	if def.ResolveFields != nil {
		all, err = def.ResolveFields(inst)
		if err != nil {
			return nil, err
		}
	}
	if len(inst.Fields) == 0 {
		return all, nil
	}
	byKey := make(map[string]FieldSpec, len(all))
	for _, f := range all {
		byKey[f.Key] = f
	}
	out := make([]FieldSpec, 0, len(inst.Fields))
	seen := map[string]bool{}
	for _, key := range inst.Fields {
		if seen[key] {
			continue
		}
		seen[key] = true
		f, ok := byKey[key]
		if !ok {
			return nil, fmt.Errorf("module %s instance %s has no field %q", inst.Type, inst.ID, key)
		}
		out = append(out, f)
	}
	return out, nil
}

func (c *Catalog) validateInstance(inst ModuleInstance) error {
	if !instanceIDRE.MatchString(inst.ID) {
		return fmt.Errorf("invalid module instance id %q: must be a C++ identifier", inst.ID)
	}
	def, ok := c.modules[inst.Type]
	if !ok {
		return fmt.Errorf("module instance %s: unknown module type %q", inst.ID, inst.Type)
	}
	if def.Validate != nil {
		if err := def.Validate(inst); err != nil {
			return fmt.Errorf("module instance %s: %w", inst.ID, err)
		}
	}
	if _, err := c.ResolveFields(inst); err != nil {
		return err
	}
	return nil
}

func parseParamsMap(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]any{}, nil
	}
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("params must be a JSON object: %w", err)
	}
	return m, nil
}

func paramString(m map[string]any, key, def string) (string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return def, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("param %q must be a string", key)
	}
	return s, nil
}

func paramInt(m map[string]any, key string, def int) (int, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return def, nil
	}
	switch x := v.(type) {
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			return 0, fmt.Errorf("param %q must be an integer", key)
		}
		return int(n), nil
	case float64:
		return int(x), nil
	}
	return 0, fmt.Errorf("param %q must be an integer", key)
}

func paramBool(m map[string]any, key string, def bool) (bool, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return def, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("param %q must be a boolean", key)
	}
	return b, nil
}

func stringList(v any) ([]string, error) {
	arr, ok := v.([]any)
	if !ok {
		if ss, ok := v.([]string); ok {
			return ss, nil
		}
		return nil, fmt.Errorf("not an array")
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		s, ok := it.(string)
		if !ok {
			return nil, fmt.Errorf("array item is not a string")
		}
		out = append(out, s)
	}
	return out, nil
}

func fieldLiteral(f FieldSpec) FieldSpec {
	if f.WireName == "" {
		f.WireName = f.Key
	}
	return f
}

func fs(key, label string, typ FieldType, canonical bool) FieldSpec {
	return FieldSpec{Key: key, WireName: key, Label: label, Type: typ, Canonical: canonical}
}

func (c *Catalog) registerSystemIdentity() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "system.identity", Label: "系统身份", Description: "主机名、用户名、域、架构与权限级别",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"identity"},
			Fields: []FieldSpec{
				fieldLiteral(fs("hostname", "主机名", FieldString, true)),
				fieldLiteral(fs("username", "用户名", FieldString, true)),
				fieldLiteral(fs("domain", "域", FieldString, true)),
				fieldLiteral(fs("arch", "系统架构", FieldString, false)),
				fieldLiteral(fs("is_admin", "是否管理员", FieldBool, false)),
				fieldLiteral(fs("machine_id", "机器标识", FieldString, false)),
				fieldLiteral(fs("machine_id_hash", "机器标识哈希", FieldString, true)),
			},
			ParamsSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		},
		Validate: func(inst ModuleInstance) error {
			m, err := parseParamsMap(inst.Params)
			if err != nil {
				return err
			}
			if len(m) > 0 {
				return fmt.Errorf("system.identity has no params")
			}
			return nil
		},
	})
}

func (c *Catalog) registerSystemOS() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "system.os", Label: "系统版本", Description: "Windows 版本、Build 与运行时长",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"os"},
			Fields: []FieldSpec{
				fieldLiteral(fs("os_version", "系统版本", FieldString, true)),
				fieldLiteral(fs("os_major", "主版本", FieldInt, false)),
				fieldLiteral(fs("os_minor", "次版本", FieldInt, false)),
				fieldLiteral(fs("os_build", "Build", FieldInt, false)),
				fieldLiteral(fs("uptime_seconds", "运行时长(秒)", FieldInt, false)),
			},
			ParamsSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		},
		Validate: func(inst ModuleInstance) error {
			m, err := parseParamsMap(inst.Params)
			if err != nil || len(m) > 0 {
				return fmt.Errorf("system.os has no params")
			}
			return nil
		},
	})
}

func (c *Catalog) registerSystemNetwork() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "system.network", Label: "网络信息", Description: "MAC、内网 IP、网关与 DNS",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"network"},
			Fields: []FieldSpec{
				fieldLiteral(fs("mac_addresses", "MAC地址", FieldString, true)),
				fieldLiteral(fs("internal_ips", "内网IP", FieldString, true)),
				fieldLiteral(fs("gateway", "网关", FieldString, false)),
				fieldLiteral(fs("dns_servers", "DNS", FieldString, false)),
			},
			ParamsSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		},
		Validate: func(inst ModuleInstance) error {
			m, err := parseParamsMap(inst.Params)
			if err != nil || len(m) > 0 {
				return fmt.Errorf("system.network has no params")
			}
			return nil
		},
	})
}

func (c *Catalog) registerProcessList() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "process.list", Label: "进程列表", Description: "枚举当前系统进程（可选路径）",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"process_list"},
			Fields: []FieldSpec{
				fieldLiteral(fs("name", "进程名", FieldString, false)),
				fieldLiteral(fs("pid", "PID", FieldInt, false)),
				fieldLiteral(fs("exe_path", "可执行路径", FieldString, false)),
			},
			ParamsSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer","minimum":1,"maximum":1000,"default":200},"include_path":{"type":"boolean","default":false}}}`),
		},
		Validate: func(inst ModuleInstance) error {
			m, err := parseParamsMap(inst.Params)
			if err != nil {
				return err
			}
			limit, err := paramInt(m, "limit", 200)
			if err != nil {
				return err
			}
			if limit < 1 || limit > 1000 {
				return fmt.Errorf("process.list limit must be in [1,1000]")
			}
			if _, err := paramBool(m, "include_path", false); err != nil {
				return err
			}
			return nil
		},
	})
}

func (c *Catalog) registerScreenCapture() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "screen.capture", Label: "屏幕截图", Description: "内存捕获屏幕并作为证据文件上传",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"screen_capture"},
			Fields: []FieldSpec{
				fieldLiteral(fs("format", "格式", FieldString, false)),
				fieldLiteral(fs("bytes", "字节数", FieldInt, false)),
				fieldLiteral(fs("monitors", "显示器", FieldString, false)),
			},
			ParamsSchema: json.RawMessage(`{"type":"object","properties":{"format":{"type":"string","enum":["jpeg"],"default":"jpeg"},"quality":{"type":"integer","minimum":10,"maximum":100,"default":75},"monitors":{"type":"string","enum":["all","primary"],"default":"all"}}}`),
		},
		Validate: func(inst ModuleInstance) error {
			m, err := parseParamsMap(inst.Params)
			if err != nil {
				return err
			}
			format, err := paramString(m, "format", "jpeg")
			if err != nil {
				return err
			}
			if format != "jpeg" {
				return fmt.Errorf("screen.capture format %q is not supported", format)
			}
			quality, err := paramInt(m, "quality", 75)
			if err != nil {
				return err
			}
			if quality < 10 || quality > 100 {
				return fmt.Errorf("screen.capture quality must be in [10,100]")
			}
			monitors, err := paramString(m, "monitors", "all")
			if err != nil {
				return err
			}
			if monitors != "all" && monitors != "primary" {
				return fmt.Errorf("screen.capture monitors must be all or primary")
			}
			return nil
		},
	})
}

type dynField struct {
	Key string
	Arg string
}

func parseDynamicFields(m map[string]any, listKey, keyParam, valueParam string) ([]dynField, error) {
	raw, ok := m[listKey]
	if !ok || raw == nil {
		return nil, fmt.Errorf("missing %s", listKey)
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an array", listKey)
	}
	var out []dynField
	for i, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			if s, ok := item.(string); ok {
				s = strings.TrimSpace(s)
				if s == "" {
					return nil, fmt.Errorf("%s[%d] is empty", listKey, i)
				}
				out = append(out, dynField{Key: s, Arg: s})
				continue
			}
			return nil, fmt.Errorf("%s[%d] must be an object or string", listKey, i)
		}
		key, _ := obj[keyParam].(string)
		val, _ := obj[valueParam].(string)
		if strings.TrimSpace(key) == "" || strings.TrimSpace(val) == "" {
			return nil, fmt.Errorf("%s[%d] requires %s and %s", listKey, i, keyParam, valueParam)
		}
		if !fieldKeyRE.MatchString(key) && !validFieldKey(key) {
			return nil, fmt.Errorf("%s[%d] invalid field key %q", listKey, i, key)
		}
		out = append(out, dynField{Key: key, Arg: val})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s must not be empty", listKey)
	}
	return out, nil
}

func validFieldKey(k string) bool { return fieldKeyRE.MatchString(k) }

func dynamicFieldSpecs(items []dynField, label string) []FieldSpec {
	out := make([]FieldSpec, 0, len(items))
	for _, it := range items {
		out = append(out, FieldSpec{Key: it.Key, WireName: it.Key, Label: label + ":" + it.Key, Type: FieldString})
	}
	return out
}

func (c *Catalog) registerEnvGet() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "env.get", Label: "环境变量", Description: "按配置读取一个或多个环境变量作为自定义字段",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"env_read"},
			ParamsSchema: json.RawMessage(`{"type":"object","required":["variables"],"properties":{"variables":{"type":"array","items":{"type":"object","required":["key","env"],"properties":{"key":{"type":"string"},"env":{"type":"string"}}}}}}`),
		},
		ResolveFields: func(inst ModuleInstance) ([]FieldSpec, error) {
			m, err := parseParamsMap(inst.Params)
			if err != nil {
				return nil, err
			}
			items, err := parseDynamicFields(m, "variables", "key", "env")
			if err != nil {
				return nil, err
			}
			return dynamicFieldSpecs(items, "环境变量"), nil
		},
	})
}

func (c *Catalog) registerFSStat() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "fs.stat", Label: "文件探测", Description: "检查路径是否存在并读取大小/目录属性",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"file_read"},
			ParamsSchema: json.RawMessage(`{"type":"object","required":["paths"],"properties":{"paths":{"type":"array","items":{"type":"object","required":["key","path"],"properties":{"key":{"type":"string"},"path":{"type":"string"}}}}}}`),
		},
		ResolveFields: func(inst ModuleInstance) ([]FieldSpec, error) {
			m, err := parseParamsMap(inst.Params)
			if err != nil {
				return nil, err
			}
			items, err := parseDynamicFields(m, "paths", "key", "path")
			if err != nil {
				return nil, err
			}
			out := dynamicFieldSpecs(items, "路径")
			for i := range out {
				out[i].Type = FieldBool
			}
			return out, nil
		},
	})
}

func (c *Catalog) registerRegistryGet() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "registry.get", Label: "注册表读取", Description: "读取 Windows 注册表字符串值",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"registry_read"},
			ParamsSchema: json.RawMessage(`{"type":"object","required":["values"],"properties":{"values":{"type":"array","items":{"type":"object","required":["key","hive","path","name"],"properties":{"key":{"type":"string"},"hive":{"type":"string","enum":["HKLM","HKCU"]},"path":{"type":"string"},"name":{"type":"string"}}}}}}`),
		},
		ResolveFields: func(inst ModuleInstance) ([]FieldSpec, error) {
			m, err := parseParamsMap(inst.Params)
			if err != nil {
				return nil, err
			}
			raw, _ := m["values"].([]any)
			var out []FieldSpec
			for i, item := range raw {
				obj, ok := item.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("values[%d] must be an object", i)
				}
				key, _ := obj["key"].(string)
				if !validFieldKey(key) {
					return nil, fmt.Errorf("values[%d] invalid key %q", i, key)
				}
				hive, _ := obj["hive"].(string)
				path, _ := obj["path"].(string)
				name, _ := obj["name"].(string)
				if hive != "HKLM" && hive != "HKCU" {
					return nil, fmt.Errorf("values[%d] hive must be HKLM or HKCU", i)
				}
				if name == "" || path == "" {
					return nil, fmt.Errorf("values[%d] requires path and name", i)
				}
				out = append(out, FieldSpec{Key: key, WireName: key, Label: "注册表:" + key, Type: FieldString})
			}
			if len(out) == 0 {
				return nil, fmt.Errorf("values must not be empty")
			}
			return out, nil
		},
	})
}

func (c *Catalog) registerCustomFields() {
	c.register(&ModuleDef{
		Spec: ModuleSpec{
			ID: "custom.fields", Label: "自定义字段", Description: "写入固定的自定义 key-value 字段",
			Version: 1, SDKVersion: 1, Platforms: []string{"windows"},
			Capabilities: []string{"custom_fields"},
			ParamsSchema: json.RawMessage(`{"type":"object","required":["fields"],"properties":{"fields":{"type":"object","additionalProperties":{"type":"string"}}}}`),
		},
		ResolveFields: func(inst ModuleInstance) ([]FieldSpec, error) {
			m, err := parseParamsMap(inst.Params)
			if err != nil {
				return nil, err
			}
			fm, ok := m["fields"].(map[string]any)
			if !ok || len(fm) == 0 {
				return nil, fmt.Errorf("custom.fields requires non-empty fields object")
			}
			var keys []string
			for k := range fm {
				if !validFieldKey(k) {
					return nil, fmt.Errorf("invalid custom field key %q", k)
				}
				keys = append(keys, k)
			}
			sort.Strings(keys)
			out := make([]FieldSpec, 0, len(keys))
			for _, k := range keys {
				out = append(out, FieldSpec{Key: k, WireName: k, Label: "自定义:" + k, Type: FieldString})
			}
			return out, nil
		},
	})
}

func (c *Catalog) registerActions() {
	c.registerA(&ActionDef{
		Type: "wait", Label: "等待", Description: "等待指定毫秒数",
		ParamsSchema: json.RawMessage(`{"type":"object","properties":{"ms":{"type":"integer","minimum":0,"maximum":3600000,"default":1000}}}`),
		Validate: func(raw json.RawMessage, _ *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			ms, err := paramInt(m, "ms", 1000)
			if err != nil {
				return err
			}
			if ms < 0 || ms > 3600000 {
				return fmt.Errorf("wait.ms must be in [0,3600000]")
			}
			return nil
		},
	})
	c.registerA(&ActionDef{
		Type: "collect", Label: "采集", Description: "运行指定的采集模块实例",
		ParamsSchema: json.RawMessage(`{"type":"object","required":["instances"],"properties":{"instances":{"type":"array","items":{"type":"string"}}}}`),
		Validate: func(raw json.RawMessage, profile *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			instances, err := stringList(m["instances"])
			if err != nil || len(instances) == 0 {
				return fmt.Errorf("collect.instances must be a non-empty string array")
			}
			known := map[string]bool{}
			for _, mi := range profile.Modules {
				known[mi.ID] = true
			}
			for _, id := range instances {
				if !known[id] {
					return fmt.Errorf("collect references unknown module instance %q", id)
				}
			}
			return nil
		},
	})
	c.registerA(&ActionDef{
		Type: "send", Label: "回传", Description: "把当前累积的事件/证据通过加密帧回传",
		ParamsSchema: json.RawMessage(`{"type":"object","properties":{"what":{"type":"string","enum":["both","events","artifacts"],"default":"both"}}}`),
		Validate: func(raw json.RawMessage, _ *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			what, err := paramString(m, "what", "both")
			if err != nil {
				return err
			}
			if what != "both" && what != "events" && what != "artifacts" {
				return fmt.Errorf("send.what must be both, events or artifacts")
			}
			return nil
		},
	})
	c.registerA(&ActionDef{
		Type: "open_file", Label: "打开文件", Description: "用系统默认程序打开相对/绝对路径文件（如诱饵文档）",
		ParamsSchema: json.RawMessage(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"},"arguments":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage, _ *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			path, err := paramString(m, "path", "")
			if err != nil || strings.TrimSpace(path) == "" {
				return fmt.Errorf("open_file.path is required")
			}
			return nil
		},
	})
	c.registerA(&ActionDef{
		Type: "show_message", Label: "弹窗", Description: "显示系统消息框",
		ParamsSchema: json.RawMessage(`{"type":"object","required":["text"],"properties":{"title":{"type":"string"},"text":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage, _ *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			text, err := paramString(m, "text", "")
			if err != nil || text == "" {
				return fmt.Errorf("show_message.text is required")
			}
			return nil
		},
	})
	c.registerA(&ActionDef{
		Type: "open_url", Label: "打开链接", Description: "用系统默认浏览器打开 URL",
		ParamsSchema: json.RawMessage(`{"type":"object","required":["url"],"properties":{"url":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage, _ *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			u, err := paramString(m, "url", "")
			if err != nil || strings.TrimSpace(u) == "" {
				return fmt.Errorf("open_url.url is required")
			}
			return nil
		},
	})
	c.registerA(&ActionDef{
		Type: "cleanup", Label: "清理", Description: "清空待发送缓冲，可删除指定相对路径或安排重启后删除自身",
		ParamsSchema: json.RawMessage(`{"type":"object","properties":{"delete_self":{"type":"boolean","default":false},"paths":{"type":"array","items":{"type":"string"},"maxItems":32}}}`),
		Validate: func(raw json.RawMessage, _ *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			if _, err := paramBool(m, "delete_self", false); err != nil {
				return err
			}
			if rawPaths, ok := m["paths"]; ok && rawPaths != nil {
				paths, err := stringList(rawPaths)
				if err != nil {
					return fmt.Errorf("cleanup.paths must be a string array")
				}
				if len(paths) > 32 {
					return fmt.Errorf("cleanup.paths supports at most 32 paths")
				}
				for _, p := range paths {
					trimmed := strings.TrimSpace(p)
					if trimmed == "" || strings.ContainsRune(trimmed, 0) {
						return fmt.Errorf("cleanup.paths contains an invalid path")
					}
					norm := strings.ReplaceAll(trimmed, "\\", "/")
					if strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
						return fmt.Errorf("cleanup.paths only allows relative paths: %q", p)
					}
					for _, seg := range strings.Split(norm, "/") {
						if seg == ".." {
							return fmt.Errorf("cleanup.paths may not contain '..': %q", p)
						}
					}
				}
			}
			return nil
		},
	})
	c.registerA(&ActionDef{
		Type: "exit", Label: "退出", Description: "结束载荷运行",
		ParamsSchema: json.RawMessage(`{"type":"object","properties":{"code":{"type":"integer","minimum":0,"maximum":255,"default":0}}}`),
		Validate: func(raw json.RawMessage, _ *BehaviorProfile) error {
			m, err := parseParamsMap(raw)
			if err != nil {
				return err
			}
			code, err := paramInt(m, "code", 0)
			if err != nil {
				return err
			}
			if code < 0 || code > 255 {
				return fmt.Errorf("exit.code must be in [0,255]")
			}
			return nil
		},
	})
}
