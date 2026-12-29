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
	} else {
		tp.Method = strings.ToUpper(strings.TrimSpace(tp.Method))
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
	p.Files = NormalizeWorkspaceFiles(p.Files)
	if !HasCompileOptions(p.Compile) {
		p.Compile = nil
	} else {
		NormalizeCompileOptions(p.Compile)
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
			ref.Pin = "latest"
		}
	}
	normalizeRef(&r.Refs.Behavior)
	normalizeRef(&r.Refs.Packaging)
	if r.Refs.Transport == nil {
		r.Refs.Transport = &ResourceRef{ID: BuiltinTransportDefaultID(), Revision: 0, Pin: "latest"}
	} else {
		normalizeRef(r.Refs.Transport)
	}
}

func ValidateBehaviorProfile(cfg *BehaviorProfile) error {
	if cfg == nil {
		return fmt.Errorf("behavior profile is required")
	}
	if cfg.SchemaVersion != 0 && cfg.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported behavior schema_version %d", cfg.SchemaVersion)
	}
	if strings.TrimSpace(cfg.CustomSource) == "" {
		return fmt.Errorf("custom_source is required")
	}
	if len(cfg.CustomSource) > 8<<20 {
		return fmt.Errorf("custom_source exceeds 8 MiB")
	}
	files := NormalizeWorkspaceFiles(cfg.Files)
	if err := ValidateWorkspaceFiles(files); err != nil {
		return err
	}
	if err := ValidateCompileOptions(cfg.Compile); err != nil {
		return err
	}
	if cfg.Compile != nil {
		staged := make(map[string]bool, len(files))
		for _, f := range files {
			if IsWorkspaceStagedPath(f.Path) {
				staged[strings.ToLower(f.Path)] = true
			}
		}
		for _, dir := range cfg.Compile.IncludeDirs {
			clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(dir), "\\", "/"), "/")
			if clean == "" {
				return fmt.Errorf("compile.include_dirs must not be empty")
			}
			if staged[strings.ToLower(clean)] {
				return fmt.Errorf("compile.include_dirs entry %q is a workspace file, not a directory", dir)
			}
		}
	}
	return nil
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
	if strings.ContainsAny(cfg.Path, "\r\n?# \t") {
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
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "content-type", "content-length", "host", "transfer-encoding":
			return fmt.Errorf("transport header %q is reserved", k)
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

const MaxCustomHeaderBytes = 1 << 20 // 1 MiB per custom header

var customHeaderNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}\.(?:[Hh]|[Hh][Pp][Pp])$`)

// BuiltinHeaderNames lists the embedded read-only C++ runtime headers in
// display order.
var BuiltinHeaderNames = []string{
	"agent_runtime.h",
	"agent_win.h",
	"agent_crypto.h",
	"agent_json.h",
	"agent_pdf.h",
}

// IsBuiltinHeaderName reports whether name collides (case-insensitively) with
// one of the embedded runtime headers.
func IsBuiltinHeaderName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, b := range BuiltinHeaderNames {
		if lower == b {
			return true
		}
	}
	return false
}

// ValidateCustomHeaderName ensures a user-defined header uses a safe single
// filename ending in .h/.hpp and does not collide with built-in headers.
func ValidateCustomHeaderName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return fmt.Errorf("header name is required")
	}
	if trimmed != name || strings.Contains(trimmed, "..") || !customHeaderNameRe.MatchString(trimmed) {
		return fmt.Errorf("header name must be a safe filename ending in .h or .hpp (letters, digits, '.', '_', '-')")
	}
	if IsBuiltinHeaderName(trimmed) {
		return fmt.Errorf("built-in runtime header %q is read-only", trimmed)
	}
	if strings.EqualFold(trimmed, WorkspaceGeneratedHeaderName) {
		return fmt.Errorf("header name %q is reserved for the auto-generated workspace header", trimmed)
	}
	return nil
}

// ValidateCustomHeader validates both filename and content bounds for a custom
// runtime header.
func ValidateCustomHeader(h *RuntimeHeader) error {
	if h == nil {
		return fmt.Errorf("header is required")
	}
	if err := ValidateCustomHeaderName(h.Name); err != nil {
		return err
	}
	if len(h.Description) > 512 {
		return fmt.Errorf("header description exceeds 512 bytes")
	}
	if len(h.Content) > MaxCustomHeaderBytes {
		return fmt.Errorf("header content exceeds 1 MiB")
	}
	if strings.ContainsRune(h.Content, 0) {
		return fmt.Errorf("header content contains NUL byte")
	}
	return nil
}
