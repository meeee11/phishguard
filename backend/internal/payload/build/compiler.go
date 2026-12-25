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
	"regexp"
	"strings"
	"sync"

	"fishtool/internal/payload/model"
	"fishtool/internal/peutil"
)

//go:embed assets/*
var assetsFS embed.FS

const genericAgentSource = "#include \"agent_runtime.h\"\nint main() { return agentrt::run(); }\n"

type ToolchainStatus struct {
	OK       bool   `json:"ok"`
	Compiler string `json:"compiler"`
	Error    string `json:"error,omitempty"`
}

type Compiler struct {
	mu           sync.Mutex
	configured   map[model.Arch]string
	resolved     map[model.Arch]string
	fingerprints map[model.Arch]string
	sem          chan struct{}
}

func NewCompiler() *Compiler {
	return &Compiler{
		configured:   map[model.Arch]string{},
		resolved:     map[model.Arch]string{},
		fingerprints: map[model.Arch]string{},
		sem:          make(chan struct{}, 2),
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
}

func compilerCandidates(arch model.Arch) []string {
	if arch == model.ArchX86 {
		return []string{"i686-w64-mingw32-g++", "i686-w64-mingw32-g++-posix", "i686-w64-mingw32-g++-win32", "i686-w64-mingw32-clang++"}
	}
	return []string{"x86_64-w64-mingw32-g++", "x86_64-w64-mingw32-g++-posix", "x86_64-w64-mingw32-g++-win32", "x86_64-w64-mingw32-clang++"}
}

func compilerEnv(arch model.Arch) []string {
	if arch == model.ArchX86 {
		return []string{"FISHTOOL_MINGW_X86", "MINGW_X86_CXX"}
	}
	return []string{"FISHTOOL_MINGW_X64", "MINGW_X64_CXX"}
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
	if !arch.Valid() {
		return nil, fmt.Errorf("unsupported architecture %q", arch)
	}
	if err := ValidateSafeIncludes(source); err != nil {
		return nil, err
	}
	compilerPath, err := c.resolve(arch)
	if err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp("", "fishtool-agentbuild-*")
	if err != nil {
		return nil, fmt.Errorf("create build temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	srcPath := filepath.Join(tmpDir, "agent.cpp")
	rsrcPath := filepath.Join(tmpDir, "rsrc_stub.s")
	exePath := filepath.Join(tmpDir, "agent.exe")
	entries, err := fs.ReadDir(assetsFS, "assets")
	if err != nil {
		return nil, err
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		data, rerr := assetsFS.ReadFile("assets/" + ent.Name())
		if rerr != nil {
			return nil, rerr
		}
		target := filepath.Join(tmpDir, ent.Name())
		if ent.Name() == "rsrc_stub.asm" {
			target = rsrcPath
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(srcPath, []byte(source), 0o644); err != nil {
		return nil, err
	}
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("compile cancelled: %w", ctx.Err())
	}
	args := buildCompileArgs(tmpDir, srcPath, rsrcPath, exePath)
	cmd := exec.CommandContext(ctx, compilerPath, args...)
	cmd.Dir = tmpDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("compile failed: %w\n%s", err, sanitizeCompilerOutput(string(output), tmpDir))
	}
	exe, err := os.ReadFile(exePath)
	if err != nil {
		return nil, err
	}
	if exe, err = peutil.FixResourceDataDir(exe); err != nil {
		return nil, fmt.Errorf("fix resource data dir: %w", err)
	}
	return peutil.FixPETimeStamp(exe), nil
}

// ValidateSafeIncludes is a lexical scanner that rejects host-file reads via
// preprocessor/assembler directives while allowing standard and local headers
// without traversal.
func ValidateSafeIncludes(source string) error {
	if len(source) > 8<<20 {
		return fmt.Errorf("template source exceeds 8 MiB")
	}
	norm := strings.ReplaceAll(source, "\\\r\n", "")
	norm = strings.ReplaceAll(norm, "\\\n", "")
	noComments, noStrings, err := scanCppViews(norm)
	if err != nil {
		return err
	}
	if regexp.MustCompile(`(?i)\.(incbin|include)\b`).MatchString(noComments) {
		return fmt.Errorf("disallowed assembler file inclusion directive in template")
	}
	includeLineRE := regexp.MustCompile(`^\s*(?:#|%:)\s*(include_next|include|import|embed)\b(.*)$`)
	literalRE := regexp.MustCompile(`^\s*(?:"([^"\r\n]+)"|<([^>\r\n]+)>)\s*$`)
	codeLines := strings.Split(noStrings, "\n")
	rawLines := strings.Split(noComments, "\n")
	for i, codeLine := range codeLines {
		if !includeLineRE.MatchString(codeLine) {
			continue
		}
		m := includeLineRE.FindStringSubmatch(rawLines[i])
		if len(m) < 3 {
			return fmt.Errorf("disallowed include directive in template")
		}
		rest := strings.TrimSpace(m[2])
		lm := literalRE.FindStringSubmatch(rest)
		if len(lm) < 3 {
			return fmt.Errorf("disallowed dynamic/macro include directive in template")
		}
		target := strings.TrimSpace(lm[1])
		if target == "" {
			target = strings.TrimSpace(lm[2])
		}
		if target == "" {
			return fmt.Errorf("disallowed empty include path in template")
		}
		normalized := strings.ReplaceAll(target, "\\", "/")
		if strings.HasPrefix(normalized, "/") || strings.HasPrefix(normalized, "~") ||
			strings.Contains(normalized, "..") || (len(normalized) >= 2 && normalized[1] == ':') {
			return fmt.Errorf("disallowed include path in template: %q", target)
		}
	}
	return nil
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func rawStringPrefixStart(src string, i int) bool {
	if i == 0 {
		return true
	}
	prev := src[i-1]
	if !isIdentChar(prev) {
		return true
	}
	switch {
	case (prev == 'L' || prev == 'u' || prev == 'U') && (i == 1 || !isIdentChar(src[i-2])):
		return true
	case prev == '8' && i >= 2 && src[i-2] == 'u' && (i == 2 || !isIdentChar(src[i-3])):
		return true
	}
	return false
}

func scanCppViews(src string) (noComments string, noStrings string, err error) {
	var outNC, outNS strings.Builder
	outNC.Grow(len(src))
	outNS.Grow(len(src))
	const (
		stNormal = iota
		stLineComment
		stBlockComment
		stString
		stChar
	)
	state := stNormal
	escaped := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		var next byte
		if i+1 < len(src) {
			next = src[i+1]
		}
		switch state {
		case stLineComment:
			if c == '\n' {
				state = stNormal
				outNC.WriteByte('\n')
				outNS.WriteByte('\n')
			} else {
				outNC.WriteByte(' ')
				outNS.WriteByte(' ')
			}
		case stBlockComment:
			if c == '*' && next == '/' {
				state = stNormal
				outNC.WriteString("  ")
				outNS.WriteString("  ")
				i++
			} else if c == '\n' {
				outNC.WriteByte('\n')
				outNS.WriteByte('\n')
			} else {
				outNC.WriteByte(' ')
				outNS.WriteByte(' ')
			}
		case stString:
			if escaped {
				escaped = false
				outNC.WriteByte(c)
				outNS.WriteByte(' ')
			} else if c == '\\' {
				escaped = true
				outNC.WriteByte(c)
				outNS.WriteByte(' ')
			} else if c == '"' {
				state = stNormal
				outNC.WriteByte('"')
				outNS.WriteByte('"')
			} else if c == '\n' {
				return "", "", fmt.Errorf("unterminated string literal in template")
			} else {
				outNC.WriteByte(c)
				outNS.WriteByte(' ')
			}
		case stChar:
			if escaped {
				escaped = false
				outNC.WriteByte(c)
				outNS.WriteByte(' ')
			} else if c == '\\' {
				escaped = true
				outNC.WriteByte(c)
				outNS.WriteByte(' ')
			} else if c == '\'' {
				state = stNormal
				outNC.WriteByte('\'')
				outNS.WriteByte('\'')
			} else if c == '\n' {
				return "", "", fmt.Errorf("unterminated character literal in template")
			} else {
				outNC.WriteByte(c)
				outNS.WriteByte(' ')
			}
		default:
			if c == '/' && next == '/' {
				state = stLineComment
				outNC.WriteString("  ")
				outNS.WriteString("  ")
				i++
			} else if c == '/' && next == '*' {
				state = stBlockComment
				outNC.WriteString("  ")
				outNS.WriteString("  ")
				i++
			} else if c == 'R' && next == '"' && rawStringPrefixStart(src, i) {
				parenIdx := strings.IndexByte(src[i+2:], '(')
				if parenIdx < 0 || parenIdx > 16 {
					return "", "", fmt.Errorf("unterminated raw string literal in template")
				}
				delim := src[i+2 : i+2+parenIdx]
				if strings.ContainsAny(delim, " \t\r\n\\()") {
					return "", "", fmt.Errorf("invalid raw string delimiter in template")
				}
				bodyStart := i + 2 + parenIdx + 1
				closeSeq := ")" + delim + `"`
				closeRel := strings.Index(src[bodyStart:], closeSeq)
				if closeRel < 0 {
					return "", "", fmt.Errorf("unterminated raw string literal in template")
				}
				endIdx := bodyStart + closeRel + len(closeSeq)
				rawTok := src[i:endIdx]
				outNC.WriteString(rawTok)
				outNS.WriteString(`"`)
				for k := 1; k < len(rawTok)-1; k++ {
					if rawTok[k] == '\n' {
						outNS.WriteByte('\n')
					} else {
						outNS.WriteByte(' ')
					}
				}
				outNS.WriteString(`"`)
				i = endIdx - 1
			} else if c == '"' {
				state = stString
				outNC.WriteByte('"')
				outNS.WriteByte('"')
			} else if c == '\'' {
				state = stChar
				outNC.WriteByte('\'')
				outNS.WriteByte('\'')
			} else {
				outNC.WriteByte(c)
				outNS.WriteByte(c)
			}
		}
	}
	if state == stBlockComment || state == stString || state == stChar {
		return "", "", fmt.Errorf("unterminated comment or literal in template")
	}
	return outNC.String(), outNS.String(), nil
}

func sanitizeCompilerOutput(raw, tmpDir string) string {
	clean := strings.ReplaceAll(strings.ReplaceAll(raw, tmpDir+string(os.PathSeparator), ""), tmpDir, "")
	lines := strings.Split(clean, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "/data/") || strings.HasPrefix(trimmed, "/etc/") || strings.HasPrefix(trimmed, "/proc/") {
			continue
		}
		kept = append(kept, line)
	}
	out := strings.Join(kept, "\n")
	if len(out) > 4096 {
		return out[:4096] + "\n... (truncated)"
	}
	return out
}
