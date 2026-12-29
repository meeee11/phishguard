package build

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"phishguard/internal/payload/model"
)

//go:embed assets/*
var assetsFS embed.FS

var (
	assetsDigestOnce sync.Once
	assetsDigestHex  string
)

// AssetsDigest returns a deterministic SHA-256 hex digest covering every
// embedded runtime asset so L0 cache keys invalidate whenever runtime headers change.
func AssetsDigest() string {
	assetsDigestOnce.Do(func() {
		entries, err := fs.ReadDir(assetsFS, "assets")
		if err != nil {
			assetsDigestHex = "err"
			return
		}
		names := make([]string, 0, len(entries))
		for _, ent := range entries {
			if !ent.IsDir() {
				names = append(names, ent.Name())
			}
		}
		sort.Strings(names)
		h := sha256.New()
		for _, name := range names {
			data, rerr := assetsFS.ReadFile("assets/" + name)
			if rerr != nil {
				continue
			}
			h.Write([]byte(name))
			h.Write([]byte{0})
			h.Write(data)
			h.Write([]byte{0})
		}
		assetsDigestHex = hex.EncodeToString(h.Sum(nil))
	})
	return assetsDigestHex
}

var builtinHeaderDescriptions = map[string]string{
	"agent_runtime.h": "Entry header, AGCF config loader, telemetry Sink/Record helpers, and v4 encrypted transport",
	"agent_win.h":     "Windows host info, network/process queries, screenshot helper, timers, and local utilities",
	"agent_crypto.h":  "CNG/BCrypt RNG, SHA-256, HMAC, HKDF, ECDH P-256, AES-256-GCM, hex, base64url, and CRC32",
	"agent_json.h":    "Dependency-free JSON value DOM (JVal) and recursive-descent parser (parse_json)",
	"agent_pdf.h":     "Decoy PDF drop & open helpers (workspace resources, PE RCDATA resource names, or relative paths with no-association fallback)",
}

// BuiltinHeaders returns the embedded read-only C++ runtime headers in display order.
func BuiltinHeaders() []model.RuntimeHeader {
	out := make([]model.RuntimeHeader, 0, len(model.BuiltinHeaderNames))
	for _, name := range model.BuiltinHeaderNames {
		data, err := assetsFS.ReadFile("assets/" + name)
		if err != nil {
			continue
		}
		out = append(out, model.RuntimeHeader{
			Name:        name,
			Description: builtinHeaderDescriptions[name],
			Content:     string(data),
			Builtin:     true,
		})
	}
	return out
}

// CustomHeadersDigest returns a deterministic SHA-256 hex digest covering all
// user-defined runtime headers (or empty string when none exist).
func CustomHeadersDigest(headers []model.RuntimeHeader) string {
	if len(headers) == 0 {
		return ""
	}
	cp := append([]model.RuntimeHeader(nil), headers...)
	sort.Slice(cp, func(i, j int) bool {
		li, lj := strings.ToLower(cp[i].Name), strings.ToLower(cp[j].Name)
		if li != lj {
			return li < lj
		}
		return cp[i].Name < cp[j].Name
	})
	h := sha256.New()
	for _, item := range cp {
		h.Write([]byte(item.Name))
		h.Write([]byte{0})
		h.Write([]byte(item.Content))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

type ToolchainStatus struct {
	OK       bool   `json:"ok"`
	Compiler string `json:"compiler"`
	Error    string `json:"error,omitempty"`
}

type Compiler struct {
	mu                  sync.Mutex
	configured          map[model.Arch]string
	resolved            map[model.Arch]string
	fingerprints        map[model.Arch]string
	windres             map[model.Arch]string
	windresFingerprints map[model.Arch]string
	sem                 chan struct{}
}

func NewCompiler() *Compiler {
	return &Compiler{
		configured:          map[model.Arch]string{},
		resolved:            map[model.Arch]string{},
		fingerprints:        map[model.Arch]string{},
		windres:             map[model.Arch]string{},
		windresFingerprints: map[model.Arch]string{},
		sem:                 make(chan struct{}, 2),
	}
}

func (c *Compiler) Configure(x64, x86 string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.configured = map[model.Arch]string{
		model.ArchX64: strings.TrimSpace(x64),
		model.ArchX86: strings.TrimSpace(x86),
	}
	c.resolved = map[model.Arch]string{}
	c.fingerprints = map[model.Arch]string{}
	c.windres = map[model.Arch]string{}
	c.windresFingerprints = map[model.Arch]string{}
}

func compilerCandidates(arch model.Arch) []string {
	if arch == model.ArchX86 {
		return []string{"i686-w64-mingw32-g++", "i686-w64-mingw32-g++-posix", "i686-w64-mingw32-g++-win32", "i686-w64-mingw32-clang++"}
	}
	return []string{"x86_64-w64-mingw32-g++", "x86_64-w64-mingw32-g++-posix", "x86_64-w64-mingw32-g++-win32", "x86_64-w64-mingw32-clang++"}
}

func compilerEnv(arch model.Arch) []string {
	if arch == model.ArchX86 {
		return []string{"PHISHGUARD_MINGW_X86", "MINGW_X86_CXX"}
	}
	return []string{"PHISHGUARD_MINGW_X64", "MINGW_X64_CXX"}
}

func isAllowedCompilerName(path string) bool {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(strings.TrimSpace(path))), ".exe")
	if !strings.Contains(base, "mingw") {
		return false
	}
	for _, suf := range []string{"g++", "g++-posix", "g++-win32", "clang++"} {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	return false
}

func resolveConfiguredCompiler(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("empty compiler path")
	}
	if !isAllowedCompilerName(value) {
		return "", fmt.Errorf("compiler binary name must be a MinGW C++ compiler (g++/clang++): %s", filepath.Base(value))
	}
	if path, err := exec.LookPath(value); err == nil {
		return path, nil
	}
	if filepath.IsAbs(value) {
		if info, err := os.Stat(value); err == nil && !info.IsDir() {
			return value, nil
		}
	}
	return "", fmt.Errorf("compiler not found: %s", value)
}

func ValidateCompilerPath(value string) error {
	_, err := resolveConfiguredCompiler(value)
	return err
}

func (c *Compiler) ValidateCompilerPath(value string) error {
	_, err := resolveConfiguredCompiler(value)
	return err
}

func (c *Compiler) resolve(arch model.Arch) (string, error) {
	if !arch.Valid() {
		return "", fmt.Errorf("unsupported architecture %q", arch)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.resolved[arch]; ok {
		return p, nil
	}
	var candidates []string
	if p := c.configured[arch]; p != "" {
		candidates = append(candidates, p)
	}
	for _, env := range compilerEnv(arch) {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			candidates = append(candidates, p)
		}
	}
	candidates = append(candidates, compilerCandidates(arch)...)
	var firstErr error
	for _, cand := range candidates {
		p, err := resolveConfiguredCompiler(cand)
		if err == nil {
			c.resolved[arch] = p
			return p, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("no MinGW-w64 compiler configured")
	}
	return "", fmt.Errorf("MinGW-w64 %s compiler not found: %w", arch, firstErr)
}

func (c *Compiler) CheckToolchain() map[string]ToolchainStatus {
	out := map[string]ToolchainStatus{}
	for _, arch := range []model.Arch{model.ArchX64, model.ArchX86} {
		p, err := c.resolve(arch)
		if err != nil {
			out[string(arch)] = ToolchainStatus{OK: false, Error: err.Error()}
		} else {
			out[string(arch)] = ToolchainStatus{OK: true, Compiler: p}
		}
	}
	return out
}

func compilerFlags() []string {
	return []string{
		"-std=c++17", "-static",
		"-lws2_32", "-liphlpapi", "-lgdiplus", "-lbcrypt", "-lole32", "-lwinhttp",
		"-lshell32", "-ladvapi32", "-luser32", "-lgdi32",
		"-mwindows", "-O2", "-s",
	}
}

// Fingerprint returns sha256(compiler --version output | target triple | normalized flags)
// as required for reproducible L0 cache keys. Results are cached per arch until
// Configure invalidates them so precheck requests do not spawn g++ --version repeatedly.
func (c *Compiler) Fingerprint(arch model.Arch) string {
	c.mu.Lock()
	if fp, ok := c.fingerprints[arch]; ok {
		c.mu.Unlock()
		return fp
	}
	c.mu.Unlock()

	p, err := c.resolve(arch)
	if err != nil {
		sum := sha256.Sum256([]byte("missing|" + string(arch)))
		return hex.EncodeToString(sum[:])
	}
	ver, _ := exec.Command(p, "--version").CombinedOutput()
	triple := "x86_64-w64-mingw32"
	if arch == model.ArchX86 {
		triple = "i686-w64-mingw32"
	}
	flags := "-ffile-prefix-map=<tmp>=. " + strings.Join(compilerFlags(), " ")
	sum := sha256.Sum256([]byte(strings.TrimSpace(string(ver)) + "|" + triple + "|" + flags))
	fp := hex.EncodeToString(sum[:])

	c.mu.Lock()
	// Re-check resolved path matches before caching in case Configure raced.
	if c.resolved[arch] == p {
		c.fingerprints[arch] = fp
	}
	c.mu.Unlock()
	return fp
}

func buildCompileArgs(tmpDir, srcPath, rsrcPath, exePath string) []string {
	args := []string{srcPath, rsrcPath, "-o", exePath, "-ffile-prefix-map=" + tmpDir + "=."}
	if slash := filepath.ToSlash(tmpDir); slash != tmpDir {
		args = append(args, "-ffile-prefix-map="+slash+"=.")
	}
	return append(args, compilerFlags()...)
}

func (c *Compiler) Compile(ctx context.Context, arch model.Arch, source string) ([]byte, error) {
	return c.CompileWithHeaders(ctx, arch, source, nil)
}

func (c *Compiler) CompileWithHeaders(ctx context.Context, arch model.Arch, source string, customHeaders []model.RuntimeHeader) ([]byte, error) {
	return c.CompileWorkspace(ctx, arch, source, customHeaders, nil, nil)
}

func sanitizeCompilerOutput(raw, tmpDir string) string {
	out := strings.ReplaceAll(strings.ReplaceAll(raw, tmpDir+string(os.PathSeparator), ""), tmpDir, "")
	if len(out) > 4096 {
		return out[:4096] + "\n... (truncated)"
	}
	return out
}
