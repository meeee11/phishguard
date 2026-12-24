package model

import (
	"fmt"
	"net"
	"strings"
	"time"
)

func RenderNameTemplate(s string, vars map[string]string) string {
	out := s
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
}

func SanitizeSegment(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 32 || r == 127:
			continue
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimRight(b.String(), ". ")
	if out == "" || out == "." || out == ".." {
		return ""
	}
	if len([]rune(out)) > 180 {
		out = string([]rune(out)[:180])
	}
	return out
}

func SanitizeDirectory(dir string) (string, error) {
	dir = strings.TrimSpace(strings.ReplaceAll(dir, "\\", "/"))
	dir = strings.Trim(dir, "/")
	if dir == "" {
		return "", nil
	}
	parts := strings.Split(dir, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", fmt.Errorf("delivery directory may not contain '..'")
		}
		clean := SanitizeSegment(part)
		if clean == "" {
			return "", fmt.Errorf("invalid delivery directory segment %q", part)
		}
		out = append(out, clean)
	}
	return strings.Join(out, "/"), nil
}

func ApplyNameTransform(filename, transform string) (string, error) {
	transform = strings.TrimSpace(transform)
	if transform == "" || transform == "plain" || transform == "none" {
		return filename, nil
	}
	if transform == "rlo" || strings.HasPrefix(transform, "rlo:") {
		ext := "pdf"
		if idx := strings.IndexByte(transform, ':'); idx >= 0 {
			ext = strings.TrimSpace(transform[idx+1:])
		}
		ext = strings.TrimPrefix(ext, ".")
		if ext == "" {
			ext = "pdf"
		}
		for _, r := range ext {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
				return "", fmt.Errorf("invalid RLO display extension %q", ext)
			}
		}
		base := filename
		if idx := strings.LastIndexByte(base, '.'); idx > 0 {
			base = base[:idx]
		}
		runes := []rune(ext)
		for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
			runes[i], runes[j] = runes[j], runes[i]
		}
		return base + "\u202e" + string(runes) + ".exe", nil
	}
	return "", fmt.Errorf("unknown name_transform %q", transform)
}

func TemplateVars(payloadID, targetLabel, password string, now time.Time) map[string]string {
	return map[string]string{
		"payload_id":   payloadID,
		"target_label": targetLabel,
		"password":     password,
		"timestamp":    fmt.Sprintf("%d", now.Unix()),
		"date":         now.Format("2006-01-02"),
	}
}

func ValidateDeliveryProfile(cfg DeliveryProfileConfig) error {
	if cfg.SchemaVersion != 0 && cfg.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported delivery schema_version %d", cfg.SchemaVersion)
	}
	if len(cfg.Nodes) == 0 {
		return fmt.Errorf("delivery profile requires at least one node")
	}
	ids := map[string]DeliveryNode{}
	exeCount := 0
	for i, n := range cfg.Nodes {
		if n.ID == "" {
			return fmt.Errorf("node[%d] requires id", i)
		}
		if _, dup := ids[n.ID]; dup {
			return fmt.Errorf("duplicate delivery node id %q", n.ID)
		}
		ids[n.ID] = n
		switch n.Type {
		case "executable":
			exeCount++
			if n.Source != "" && n.Source != "runtime" {
				return fmt.Errorf("executable node %s has unsupported source %q", n.ID, n.Source)
			}
		case "document":
			if strings.TrimSpace(n.AssetID) == "" {
				return fmt.Errorf("document node %s requires asset_id", n.ID)
			}
		case "text":
		case "shortcut":
			if strings.TrimSpace(n.Target) == "" {
				return fmt.Errorf("shortcut node %s requires target", n.ID)
			}
		default:
			return fmt.Errorf("node %s has unknown type %q", n.ID, n.Type)
		}
		if n.NameTransform != "" {
			if _, err := ApplyNameTransform("probe.exe", n.NameTransform); err != nil {
				return fmt.Errorf("node %s: %w", n.ID, err)
			}
		}
		if n.Directory != "" {
			if _, err := SanitizeDirectory(n.Directory); err != nil {
				return fmt.Errorf("node %s: %w", n.ID, err)
			}
		}
		if n.Filename != "" && SanitizeSegment(n.Filename) == "" {
			return fmt.Errorf("node %s has invalid filename", n.ID)
		}
	}
	if exeCount > 1 {
		return fmt.Errorf("delivery profile may contain at most one executable node (got %d)", exeCount)
	}
	if cfg.Entry != "" {
		if _, ok := ids[cfg.Entry]; !ok {
			return fmt.Errorf("delivery entry %q does not reference a node", cfg.Entry)
		}
	}
	for _, n := range cfg.Nodes {
		if n.Type != "shortcut" {
			continue
		}
		t, ok := ids[n.Target]
		if !ok || t.ID == n.ID {
			return fmt.Errorf("shortcut node %s references unknown target %q", n.ID, n.Target)
		}
		if t.Type != "executable" && t.Type != "document" {
			return fmt.Errorf("shortcut node %s target must be executable or document", n.ID)
		}
	}
	containerType := "none"
	if cfg.Container != nil && cfg.Container.Type != "" {
		containerType = cfg.Container.Type
	}
	if containerType != "none" && containerType != "zip" {
		return fmt.Errorf("unsupported container type %q", containerType)
	}
	if containerType == "none" && len(cfg.Nodes) != 1 {
		return fmt.Errorf("multiple delivery nodes require a zip container")
	}
	if cfg.Container != nil && containerType == "zip" {
		c := cfg.Container
		comp := strings.TrimSpace(c.Compression)
		if comp != "" && comp != "deflate" && comp != "store" {
			return fmt.Errorf("unsupported zip compression %q (supported: deflate, store)", comp)
		}
		enc := strings.TrimSpace(c.Encryption)
		if enc == "" {
			enc = "none"
		}
		if enc != "none" && enc != "aes256" {
			return fmt.Errorf("unsupported zip encryption %q", enc)
		}
		pm := strings.TrimSpace(c.PasswordMode)
		if pm == "" {
			pm = "none"
		}
		switch pm {
		case "none":
			if enc != "none" {
				return fmt.Errorf("zip encryption %s requires password_mode fixed or per_target", enc)
			}
		case "fixed":
			if enc == "none" {
				return fmt.Errorf("zip password_mode fixed requires encryption != none")
			}
			if strings.TrimSpace(c.Password) == "" {
				return fmt.Errorf("fixed password mode requires password")
			}
			if len(c.Password) > 256 {
				return fmt.Errorf("zip password is too long")
			}
		case "per_target":
			if enc == "none" {
				return fmt.Errorf("password_mode per_target requires encryption != none")
			}
		default:
			return fmt.Errorf("unknown password_mode %q", pm)
		}
	}
	return nil
}

func ValidateCallbackHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil
	}
	if strings.ContainsAny(host, "/\\ \t\r\n") {
		return fmt.Errorf("invalid callback host %q", host)
	}
	if net.ParseIP(host) == nil && !strings.Contains(host, ".") && !strings.EqualFold(host, "localhost") {
		return fmt.Errorf("callback host %q must be an IP or FQDN", host)
	}
	return nil
}
