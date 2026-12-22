package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/guard"
	"fishtool/internal/secret"
	"fishtool/internal/util"
)

const (
	configFileName  = "config.toml"
	defaultTimezone = "Asia/Shanghai"
)

type Config struct {
	AdminPath, CreatedAt, Timezone string
	GuardMaxBuckets                int
}

var adminPathPattern = regexp.MustCompile(`^/[A-Za-z0-9._~-]{1,64}$`)

func ValidateAdminPath(path string) error {
	if path == "/" || path == "/." || path == "/.." {
		return fmt.Errorf("config admin_path is %q: prefix must be a concrete non-dot segment (e.g. /manage-x9f2)", path)
	}
	if !adminPathPattern.MatchString(path) {
		return fmt.Errorf("config admin_path %q is not usable: it must match %s", path, adminPathPattern)
	}
	return nil
}

func LoadOrCreate(dataDir string) (Config, error) {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return Config{}, err
	}
	cfgPath := filepath.Join(dataDir, configFileName)
	data, err := os.ReadFile(cfgPath)
	if err == nil {
		cfg := parseTOML(string(data))
		if cfg.AdminPath == "" {
			return Config{}, fmt.Errorf("config admin_path is empty")
		}
		if !strings.HasPrefix(cfg.AdminPath, "/") {
			cfg.AdminPath = "/" + cfg.AdminPath
		}
		if err := ValidateAdminPath(cfg.AdminPath); err != nil {
			return Config{}, err
		}
		if cfg.Timezone == "" {
			cfg.Timezone = defaultTimezone
		}
		if err := ensureKnobs(cfgPath, string(data), cfg); err != nil {
			return Config{}, fmt.Errorf("append config knobs: %w", err)
		}
		return cfg, nil
	}
	if !os.IsNotExist(err) {
		return Config{}, err
	}
	token, err := secret.Token(128)
	if err != nil {
		return Config{}, err
	}
	cfg := Config{AdminPath: "/manage-" + token, CreatedAt: util.Now().Format(time.RFC3339), Timezone: defaultTimezone}
	return cfg, writeTOML(cfgPath, cfg)
}

func parseTOML(raw string) Config {
	var cfg Config
	for _, line := range strings.Split(raw, "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		val := strings.ReplaceAll(strings.ReplaceAll(strings.Trim(strings.TrimSpace(v), "\""), `\"`, `"`), `\\`, `\`)
		switch strings.TrimSpace(k) {
		case "admin_path":
			cfg.AdminPath = val
		case "created_at":
			cfg.CreatedAt = val
		case "timezone":
			cfg.Timezone = val
		case "guard_max_buckets":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				cfg.GuardMaxBuckets = n
			}
		}
	}
	return cfg
}

func effectiveGuardBuckets(cfg Config) int {
	if cfg.GuardMaxBuckets > 0 {
		return cfg.GuardMaxBuckets
	}
	return guard.DefaultMaxBuckets
}

func ensureKnobs(cfgPath, raw string, cfg Config) error {
	if strings.Contains(raw, "guard_max_buckets") {
		return nil
	}
	f, err := os.OpenFile(cfgPath, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "\n# 访问防护限流表容量上限（留空或非数字时用默认值 %d）\nguard_max_buckets = \"%d\"\n",
		guard.DefaultMaxBuckets, effectiveGuardBuckets(cfg))
	return err
}

func writeTOML(path string, cfg Config) error {
	tz := cfg.Timezone
	if tz == "" {
		tz = defaultTimezone
	}
	esc := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) }
	content := fmt.Sprintf("# Fishtool configuration\n# Edit admin_path, timezone (IANA name), or guard_max_buckets, then restart.\n\nadmin_path = \"%s\"\ncreated_at = \"%s\"\ntimezone = \"%s\"\n\n# 访问防护（ingress protection）限流表容量上限（留空或非数字时用默认值 4096）\nguard_max_buckets = \"%d\"\n",
		esc(cfg.AdminPath), esc(cfg.CreatedAt), esc(tz), effectiveGuardBuckets(cfg))
	return os.WriteFile(path, []byte(content), 0600)
}
