package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"phishguard/internal/guard"
	"phishguard/internal/secret"
)

const (
	configFileName  = "config.toml"
	defaultTimezone = "Asia/Shanghai"
)

type Config struct {
	AdminPath, Timezone string
	GuardMaxBuckets     int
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
		if err := ValidateAdminPath(cfg.AdminPath); err != nil {
			return Config{}, err
		}
		if cfg.Timezone == "" {
			cfg.Timezone = defaultTimezone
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
	cfg := Config{AdminPath: "/manage-" + token, Timezone: defaultTimezone}
	return cfg, writeTOML(cfgPath, cfg)
}

func parseTOMLValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
				continue
			}
			if s[i] == '"' {
				return b.String()
			}
			b.WriteByte(s[i])
		}
		return b.String()
	}
	if i := strings.IndexByte(s, '#'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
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
		val := parseTOMLValue(v)
		switch strings.TrimSpace(k) {
		case "admin_path":
			cfg.AdminPath = val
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

func writeTOML(path string, cfg Config) error {
	tz := cfg.Timezone
	if tz == "" {
		tz = defaultTimezone
	}
	esc := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) }
	content := fmt.Sprintf("# PhishGuard configuration\n# Edit admin_path, timezone (IANA name), or guard_max_buckets, then restart.\n\nadmin_path = \"%s\"\ntimezone = \"%s\"\n\n# 访问防护（ingress protection）限流表容量上限（默认 4096）\nguard_max_buckets = %d\n",
		esc(cfg.AdminPath), esc(tz), effectiveGuardBuckets(cfg))
	return os.WriteFile(path, []byte(content), 0600)
}
