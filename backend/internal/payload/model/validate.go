package model

import (
	"fmt"
	"regexp"
	"strings"
)

// NormalizeTransportProfile fills documented defaults without mutating
// user-specified values.
func NormalizeTransportProfile(tp *TransportProfile) {
	if tp.SchemaVersion == 0 {
		tp.SchemaVersion = SchemaVersion
	}
	if strings.TrimSpace(tp.Transport) == "" {
		tp.Transport = "https_post"
	}
	if strings.TrimSpace(tp.Method) == "" {
		tp.Method = "POST"
	}
	if strings.TrimSpace(tp.Path) == "" {
		tp.Path = "/api/v1/telemetry"
	}
	if !strings.HasPrefix(tp.Path, "/") {
		tp.Path = "/" + tp.Path
	}
	if strings.TrimSpace(tp.Codec) == "" {
		tp.Codec = "raw"
	}
	if tp.Response.MaxRetries == 0 && tp.Response.BaseBackoffMs == 0 && tp.Response.MaxBackoffMs == 0 {
		tp.Response = ResponsePolicy{MaxRetries: 3, BaseBackoffMs: 1000, MaxBackoffMs: 30000, Jitter: true}
	}
}

func NormalizeBehaviorProfile(p *BehaviorProfile) {
	if p.SchemaVersion == 0 {
		p.SchemaVersion = SchemaVersion
	}
	if p.SourceMode == "" {
		p.SourceMode = "declarative"
	}
	if p.Modules == nil {
		p.Modules = []ModuleInstance{}
	}
	if p.Actions == nil {
		p.Actions = []ActionStep{}
	}
}

func NormalizePackagingProfile(p *PackagingProfile) {
	if p.SchemaVersion == 0 {
		p.SchemaVersion = SchemaVersion
	}
	if p.Delivery.SchemaVersion == 0 {
		p.Delivery.SchemaVersion = SchemaVersion
	}
	if p.Delivery.Nodes == nil {
		p.Delivery.Nodes = []DeliveryNode{}
	}
}

func NormalizeRecipe(r *BuildRecipe) {
	if r.Arch == "" {
		r.Arch = ArchX64
	}
	if strings.TrimSpace(r.OutputName) == "" {
		r.OutputName = "agent.exe"
	}
	normalizeRef := func(ref *ResourceRef) {
		if ref.Pin == "" {
			ref.Pin = "pinned"
		}
	}
	normalizeRef(&r.Refs.Behavior)
	normalizeRef(&r.Refs.Packaging)
	if r.Refs.Transport == nil {
		r.Refs.Transport = &ResourceRef{ID: BuiltinTransportDefaultID(), Revision: 1, Pin: "pinned"}
	} else {
		normalizeRef(r.Refs.Transport)
	}
}

func ValidateBehaviorProfile(c *Catalog, cfg *BehaviorProfile) error {
	if cfg == nil {
		return fmt.Errorf("behavior profile is required")
	}
	if cfg.SchemaVersion != 0 && cfg.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported behavior schema_version %d", cfg.SchemaVersion)
	}
	if c == nil {
		c = NewCatalog()
	}
	mode := strings.TrimSpace(cfg.SourceMode)
	if mode == "" {
		mode = "declarative"
	}
	if mode != "declarative" && mode != "custom" {
		return fmt.Errorf("unsupported source_mode %q", mode)
	}
	if cfg.Runtime.SandboxSleepSec < 0 || cfg.Runtime.SandboxSleepSec > 3600 {
		return fmt.Errorf("runtime.sandbox_sleep_sec must be in [0,3600]")
	}
	if cfg.Runtime.ExecutionTimeoutSec < 0 || cfg.Runtime.ExecutionTimeoutSec > 86400 {
		return fmt.Errorf("runtime.execution_timeout_sec must be in [0,86400]")
	}
	if mode == "custom" {
		if strings.TrimSpace(cfg.CustomSource) == "" {
			return fmt.Errorf("custom source is empty")
		}
		if len(cfg.CustomSource) > 8<<20 {
			return fmt.Errorf("custom source exceeds 8 MiB")
		}
		return nil
	}
	if strings.TrimSpace(cfg.CustomSource) != "" {
		return fmt.Errorf("custom_source is only allowed when source_mode=custom")
	}
	seen := map[string]bool{}
	instances := map[string]ModuleInstance{}
	resolved := map[string]map[string]FieldSpec{}
	for _, mi := range cfg.Modules {
		if mi.ID == "" {
			return fmt.Errorf("module instance requires id")
		}
		if seen[mi.ID] {
			return fmt.Errorf("duplicate module instance id %q", mi.ID)
		}
		seen[mi.ID] = true
		instances[mi.ID] = mi
		if err := c.validateInstance(mi); err != nil {
			return err
		}
		fields, err := c.ResolveFields(mi)
		if err != nil {
			return err
		}
		if len(fields) == 0 {
			return fmt.Errorf("module instance %s has no selected fields", mi.ID)
		}
		m := make(map[string]FieldSpec, len(fields))
		for _, f := range fields {
			m[f.Key] = f
		}
		resolved[mi.ID] = m
	}
	if len(cfg.Actions) == 0 {
		return fmt.Errorf("at least one action is required")
	}
	for i, act := range cfg.Actions {
		def, ok := c.Action(act.Type)
		if !ok {
			return fmt.Errorf("action[%d] unknown type %q", i, act.Type)
		}
		if err := def.Validate(act.Params, cfg); err != nil {
			return fmt.Errorf("action[%d] %s: %w", i, act.Type, err)
		}
		if act.OnError != "" && act.OnError != "abort" && act.OnError != "continue" {
			return fmt.Errorf("action[%d] on_error must be abort or continue", i)
		}
		if act.When != nil {
			if err := ValidateConditionNode(act.When, instances, resolved); err != nil {
				return fmt.Errorf("action[%d] when: %w", i, err)
			}
		}
	}
	return nil
}

func validateConditionField(field string, instances map[string]ModuleInstance, resolved map[string]map[string]FieldSpec) error {
	switch field {
	case "env.has_desktop", "env.is_admin":
		return nil
	case "os.major", "os.minor", "os.build", "os.uptime":
		return nil
	}
	idx := strings.IndexByte(field, '.')
	if idx <= 0 || idx == len(field)-1 {
		return fmt.Errorf("invalid field reference %q", field)
	}
	inst, key := field[:idx], field[idx+1:]
	if _, ok := instances[inst]; !ok {
		return fmt.Errorf("unknown module instance %q", inst)
	}
	if _, ok := resolved[inst][key]; !ok {
		return fmt.Errorf("unknown field %s", field)
	}
	return nil
}

func ValidateConditionNode(node *ConditionNode, instances map[string]ModuleInstance, resolved map[string]map[string]FieldSpec) error {
	return validateConditionNode(node, instances, resolved, 1)
}

func validateConditionNode(node *ConditionNode, instances map[string]ModuleInstance, resolved map[string]map[string]FieldSpec, depth int) error {
	if node == nil {
		return fmt.Errorf("condition node is nil")
	}
	if depth > 16 {
		return fmt.Errorf("condition nesting depth exceeds 16")
	}
	switch node.Op {
	case "and", "or":
		if len(node.Nodes) < 1 {
			return fmt.Errorf("%s requires at least one child node", node.Op)
		}
		for i := range node.Nodes {
			if err := validateConditionNode(&node.Nodes[i], instances, resolved, depth+1); err != nil {
				return err
			}
		}
		return nil
	case "not":
		if len(node.Nodes) != 1 {
			return fmt.Errorf("not requires exactly one child node")
		}
		return validateConditionNode(&node.Nodes[0], instances, resolved, depth+1)
	case "exists":
		if node.LHS == nil || node.LHS.Field == "" {
			return fmt.Errorf("exists requires lhs.field")
		}
		return validateConditionField(node.LHS.Field, instances, resolved)
	case "eq", "neq", "contains", "regex", "gt", "gte", "lt", "lte":
		if node.LHS == nil {
			return fmt.Errorf("%s requires lhs", node.Op)
		}
		if node.LHS.Field != "" {
			if err := validateConditionField(node.LHS.Field, instances, resolved); err != nil {
				return err
			}
		} else if node.LHS.Literal == nil {
			return fmt.Errorf("%s lhs must reference a field or literal", node.Op)
		}
		if node.RHS == nil {
			return fmt.Errorf("%s requires rhs", node.Op)
		}
		if m, ok := node.RHS.(map[string]any); ok {
			if f, ok := m["field"].(string); ok && len(m) == 1 {
				if err := validateConditionField(f, instances, resolved); err != nil {
					return err
				}
			}
		}
		if node.Op == "regex" {
			if s, ok := node.RHS.(string); ok {
				if _, err := regexp.Compile(s); err != nil {
					return fmt.Errorf("invalid regex %q: %w", s, err)
				}
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported condition op %q", node.Op)
	}
}

func ValidateTransportProfile(cfg *TransportProfile) error {
	if cfg == nil {
		return fmt.Errorf("transport profile is required")
	}
	if cfg.SchemaVersion != 0 && cfg.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported transport schema_version %d", cfg.SchemaVersion)
	}
	if cfg.Transport != "" && cfg.Transport != "https_post" {
		return fmt.Errorf("unsupported wire transport %q", cfg.Transport)
	}
	if cfg.Method != "" && !strings.EqualFold(cfg.Method, "POST") && !strings.EqualFold(cfg.Method, "PUT") {
		return fmt.Errorf("transport method must be POST or PUT")
	}
	if strings.ContainsAny(cfg.Path, "\r\n") {
		return fmt.Errorf("transport path contains invalid characters")
	}
	if !strings.HasPrefix(cfg.Path, "/") {
		return fmt.Errorf("transport path must start with /")
	}
	switch cfg.Codec {
	case "raw", "json_b64", "form_b64":
	default:
		return fmt.Errorf("unsupported transport codec %q", cfg.Codec)
	}
	if strings.ContainsAny(cfg.UserAgent, "\r\n") {
		return fmt.Errorf("transport user_agent contains invalid characters")
	}
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, ":\r\n \t") {
			return fmt.Errorf("transport header name %q is invalid", k)
		}
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("transport header %q contains invalid characters", k)
		}
	}
	if cfg.Response.MaxRetries < 0 || cfg.Response.MaxRetries > 20 {
		return fmt.Errorf("response.max_retries must be in [0,20]")
	}
	if cfg.Response.BaseBackoffMs < 0 || cfg.Response.MaxBackoffMs < 0 {
		return fmt.Errorf("response backoff must be non-negative")
	}
	if cfg.Response.MaxBackoffMs < cfg.Response.BaseBackoffMs {
		return fmt.Errorf("response.max_backoff_ms must be >= base_backoff_ms")
	}
	return nil
}

func ValidatePackagingProfile(cfg *PackagingProfile) error {
	if cfg == nil {
		return fmt.Errorf("packaging profile is required")
	}
	if cfg.SchemaVersion != 0 && cfg.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported packaging schema_version %d", cfg.SchemaVersion)
	}
	meta := cfg.Metadata
	for name, id := range map[string]string{
		"icon": meta.IconAttachmentID, "resources": meta.ResourcesAttachmentID, "signature": meta.SignatureAttachmentID,
	} {
		if id != "" && (len(id) > 128 || strings.ContainsAny(id, "\r\n")) {
			return fmt.Errorf("%s attachment id is invalid", name)
		}
	}
	return ValidateDeliveryProfile(cfg.Delivery)
}

func ValidateResourceRef(ref ResourceRef, label string) error {
	if strings.TrimSpace(ref.ID) == "" {
		return fmt.Errorf("%s profile id is required", label)
	}
	switch ref.Pin {
	case "pinned":
		if ref.Revision < 1 {
			return fmt.Errorf("%s pinned reference requires revision >= 1", label)
		}
	case "latest":
		if ref.Revision < 0 {
			return fmt.Errorf("%s revision must be >= 0", label)
		}
	default:
		return fmt.Errorf("%s pin must be pinned or latest", label)
	}
	return nil
}

func ValidateRecipe(r *BuildRecipe) error {
	if r == nil {
		return fmt.Errorf("recipe is required")
	}
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("recipe name is required")
	}
	if !r.Arch.Valid() {
		return fmt.Errorf("unsupported architecture %q", r.Arch)
	}
	if err := ValidateResourceRef(r.Refs.Behavior, "behavior"); err != nil {
		return err
	}
	if err := ValidateResourceRef(r.Refs.Packaging, "packaging"); err != nil {
		return err
	}
	if r.Refs.Transport != nil {
		if err := ValidateResourceRef(*r.Refs.Transport, "transport"); err != nil {
			return err
		}
	}
	if err := ValidateCallbackHost(r.Endpoint.CallbackHost); err != nil {
		return err
	}
	if r.Endpoint.CallbackPort < 0 || r.Endpoint.CallbackPort > 65535 {
		return fmt.Errorf("callback_port must be in [0,65535]")
	}
	if strings.ContainsAny(r.OutputName, `/\`) || strings.ContainsRune(r.OutputName, 0) {
		return fmt.Errorf("output_name must be a file name without path separators")
	}
	return nil
}
