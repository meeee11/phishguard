package beacon

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	templates "fishtool/internal/service/postprocess/templates"
)

type TargetArch string

const (
	ArchX64 TargetArch = "x64"
	ArchX86 TargetArch = "x86"
)

var (
	compilerCandidates = map[TargetArch][]string{
		ArchX64: {"x86_64-w64-mingw32-g++", "x86_64-w64-mingw32-g++-posix", "x86_64-w64-mingw32-g++-win32"},
		ArchX86: {"i686-w64-mingw32-g++", "i686-w64-mingw32-g++-posix", "i686-w64-mingw32-g++-win32"},
	}
	compilerEnvVars = map[TargetArch][]string{
		ArchX64: {"FISHTOOL_MINGW_X64", "MINGW_X64_CXX"},
		ArchX86: {"FISHTOOL_MINGW_X86", "MINGW_X86_CXX"},
	}
	compileSem         = make(chan struct{}, 2)
	unsafeIncludeRe    = regexp.MustCompile(`(?m)^\s*(?:#|%:)[\t ]*(?:include|include_next|import|embed)\b(.*)$`)
	literalIncludeRe   = regexp.MustCompile(`^\s*["<]([^">]+)[">]`)
	blockCommentRe     = regexp.MustCompile(`(?s)/\*.*?\*/`)
	lineCommentRe      = regexp.MustCompile(`(?m)//[^\n]*`)
	inlineFileIncAsmRe = regexp.MustCompile(`(?i)\.incbin\b`)
)

//go:embed rsrc_stub.asm
var rsrcStub []byte

type compiledArchPair struct {
	path string
	arch TargetArch
}

type EXEGenerator struct {
	mu         sync.Mutex
	compiled   map[TargetArch]string
	configured map[TargetArch]string
	beaconPubN string
	beaconPubE string
}

func NewEXEGenerator() *EXEGenerator {
	return &EXEGenerator{compiled: make(map[TargetArch]string), configured: make(map[TargetArch]string)}
}

func (g *EXEGenerator) Configure(x64Path, x86Path string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.configured = map[TargetArch]string{ArchX64: strings.TrimSpace(x64Path), ArchX86: strings.TrimSpace(x86Path)}
	g.compiled = make(map[TargetArch]string)
}

func (g *EXEGenerator) SetBeaconPublicKey(nHex, eHex string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beaconPubN, g.beaconPubE = nHex, eHex
}

func (g *EXEGenerator) CheckMinGW() error {
	if _, err := g.resolveCompiler(ArchX64); err == nil {
		return nil
	}
	_, err := g.resolveCompiler(ArchX86)
	return err
}

func (g *EXEGenerator) resolveCompiler(pref TargetArch) (compiledArchPair, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p, ok := g.compiled[pref]; ok {
		return compiledArchPair{path: p, arch: pref}, nil
	}
	alt := ArchX86
	if pref == ArchX86 {
		alt = ArchX64
	}
	for _, arch := range []TargetArch{pref, alt} {
		if p, ok := g.compiled[arch]; ok {
			return compiledArchPair{path: p, arch: arch}, nil
		}
		if p, err := resolveConfiguredCompiler(g.configured[arch]); err == nil {
			g.compiled[arch] = p
			return compiledArchPair{path: p, arch: arch}, nil
		}
		for _, envName := range compilerEnvVars[arch] {
			if p, err := resolveConfiguredCompiler(os.Getenv(envName)); err == nil {
				g.compiled[arch] = p
				return compiledArchPair{path: p, arch: arch}, nil
			}
		}
		for _, name := range compilerCandidates[arch] {
			if p, err := exec.LookPath(name); err == nil {
				g.compiled[arch] = p
				return compiledArchPair{path: p, arch: arch}, nil
			}
		}
	}
	return compiledArchPair{}, fmt.Errorf("MinGW-w64 cross-compiler not found. Install it:\n  Debian/Ubuntu: apt-get install g++-mingw-w64-x86-64\n  Arch: pacman -S mingw-w64-gcc\n  macOS: brew install mingw-w64\n  Windows: download from https://www.mingw-w64.org/\n  Custom path: set FISHTOOL_MINGW_X64 or FISHTOOL_MINGW_X86")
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

func (g *EXEGenerator) CompilerPath() string {
	pair, _ := g.resolveCompiler(ArchX64)
	return pair.path
}

func (g *EXEGenerator) Compile(ctx context.Context, source string) ([]byte, error) {
	if !strings.Contains(source, "beacon::") {
		return nil, fmt.Errorf("template does not use the beacon:: encryption API. Call beacon::encrypt_payload / beacon::send_json / beacon::send_file — see docs/custom-cpp-template.md")
	}
	if err := validateSafeIncludes(source); err != nil {
		return nil, err
	}
	pair, err := g.resolveCompiler(ArchX64)
	if err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp("", "fishtool-beacon-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	source, err = g.injectBeaconLibrary(tmpDir, source)
	if err != nil {
		return nil, err
	}
	srcPath, rsrcPath, exePath := filepath.Join(tmpDir, "beacon.cpp"), filepath.Join(tmpDir, "rsrc_stub.s"), filepath.Join(tmpDir, "beacon.exe")
	if err := os.WriteFile(srcPath, []byte(source), 0o644); err != nil {
		return nil, fmt.Errorf("write source: %w", err)
	}
	if err := os.WriteFile(rsrcPath, rsrcStub, 0o644); err != nil {
		return nil, fmt.Errorf("write rsrc stub: %w", err)
	}

	select {
	case compileSem <- struct{}{}:
		defer func() { <-compileSem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("compile beacon: %w", ctx.Err())
	}
	cmd := exec.CommandContext(ctx, pair.path, srcPath, rsrcPath, "-o", exePath,
		"-static", "-lws2_32", "-liphlpapi", "-lgdiplus", "-lbcrypt", "-lole32", "-lwinhttp", "-mwindows", "-O2", "-s")
	cmd.Dir = tmpDir
	if output, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("compile failed: %w\n%s", err, sanitizeCompilerOutput(string(output), tmpDir))
	}
	exe, err := os.ReadFile(exePath)
	if err != nil {
		return nil, err
	}
	if exe, err = fixResourceDataDir(exe); err != nil {
		return nil, fmt.Errorf("fix resource data dir: %w", err)
	}
	return fixPETimeStamp(exe), nil
}

func validateSafeIncludes(source string) error {
	// Normalize line continuations and comments before checking preprocessor/assembler file reads.
	norm := strings.ReplaceAll(source, "\\\r\n", "")
	norm = strings.ReplaceAll(norm, "\\\n", "")
	norm = blockCommentRe.ReplaceAllString(norm, " ")
	norm = lineCommentRe.ReplaceAllString(norm, "")
	if inlineFileIncAsmRe.MatchString(norm) {
		return fmt.Errorf("disallowed assembler file inclusion directive in template")
	}
	for _, m := range unsafeIncludeRe.FindAllStringSubmatch(norm, -1) {
		rest := strings.TrimSpace(m[1])
		lm := literalIncludeRe.FindStringSubmatch(rest)
		if len(lm) < 2 {
			return fmt.Errorf("disallowed dynamic/macro include directive in template")
		}
		target := strings.TrimSpace(lm[1])
		cleaned := strings.ReplaceAll(target, "\\", "/")
		if strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "~") || strings.Contains(cleaned, "..") || (len(cleaned) >= 2 && cleaned[1] == ':') {
			return fmt.Errorf("disallowed include path in template: %q", target)
		}
	}
	return nil
}

func sanitizeCompilerOutput(raw, tmpDir string) string {
	clean := strings.ReplaceAll(strings.ReplaceAll(raw, tmpDir+string(os.PathSeparator), ""), tmpDir, "")
	lines := strings.Split(clean, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if (strings.Contains(line, " | ") && !strings.Contains(line, "error:") && !strings.Contains(line, "warning:")) ||
			strings.HasPrefix(trimmed, "/data/") || strings.HasPrefix(trimmed, "/etc/") || strings.HasPrefix(trimmed, "/proc/") {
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

func (g *EXEGenerator) injectBeaconLibrary(tmpDir, source string) (string, error) {
	g.mu.Lock()
	pubN, pubE := g.beaconPubN, g.beaconPubE
	g.mu.Unlock()
	if pubN == "" || pubE == "" {
		return "", fmt.Errorf("beacon public key not configured on server")
	}
	mid := len(pubN) / 2
	header := strings.NewReplacer(
		"{{BEACON_PUBKEY_N_A}}", pubN[:mid],
		"{{BEACON_PUBKEY_N_B}}", pubN[mid:],
		"{{BEACON_PUBKEY_E}}", pubE,
	).Replace(templates.BeaconCryptoHeader)
	if strings.Contains(header, "{{BEACON_PUBKEY") {
		return "", fmt.Errorf("beacon crypto library placeholder not substituted")
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "beacon_crypto.h"), []byte(header), 0o644); err != nil {
		return "", fmt.Errorf("write beacon crypto header: %w", err)
	}
	if !strings.Contains(source, "beacon_crypto.h") {
		source = "#include \"beacon_crypto.h\"\n" + source
	}
	return source, nil
}

func fixPETimeStamp(data []byte) []byte {
	if len(data) < 0x40 {
		return data
	}
	tsOff := int64(binary.LittleEndian.Uint32(data[0x3C:])) + 8
	if tsOff+4 > int64(len(data)) || binary.LittleEndian.Uint32(data[tsOff:]) != 0 {
		return data
	}
	out := bytes.Clone(data)
	binary.LittleEndian.PutUint32(out[tsOff:], uint32(time.Now().Unix()))
	return out
}

func fixResourceDataDir(data []byte) ([]byte, error) {
	if len(data) < 0x40 {
		return nil, fmt.Errorf("file too small for DOS header")
	}
	eLfanew := int(binary.LittleEndian.Uint32(data[0x3C:]))
	if eLfanew < 0x40 || eLfanew+24 > len(data) {
		return nil, fmt.Errorf("PE header out of bounds")
	}
	if string(data[eLfanew:eLfanew+4]) != "PE\x00\x00" {
		return nil, fmt.Errorf("not a valid PE file")
	}
	coff := eLfanew + 4
	numSections := int(binary.LittleEndian.Uint16(data[coff+2:]))
	optSize := int(binary.LittleEndian.Uint16(data[coff+16:]))
	opt := coff + 20
	if opt+2 > len(data) {
		return nil, fmt.Errorf("PE optional header out of bounds")
	}
	var dirBase int
	switch magic := binary.LittleEndian.Uint16(data[opt:]); magic {
	case 0x10B:
		dirBase = opt + 96
	case 0x20B:
		dirBase = opt + 112
	default:
		return nil, fmt.Errorf("unknown PE magic 0x%X", magic)
	}
	resDirOff := dirBase + 16
	if resDirOff+8 > len(data) {
		return nil, fmt.Errorf("PE resource data directory out of bounds")
	}
	sectOff := opt + optSize
	if sectOff < opt || sectOff+numSections*40 > len(data) {
		return nil, fmt.Errorf("PE section headers out of bounds")
	}
	for i := 0; i < numSections; i++ {
		off := sectOff + i*40
		if bytes.Equal(data[off:off+6], []byte{'.', 'r', 's', 'r', 'c', 0}) {
			rsrcVSize := max(binary.LittleEndian.Uint32(data[off+8:]), binary.LittleEndian.Uint32(data[off+16:]))
			rsrcVA := binary.LittleEndian.Uint32(data[off+12:])
			out := bytes.Clone(data)
			binary.LittleEndian.PutUint32(out[resDirOff:], rsrcVA)
			binary.LittleEndian.PutUint32(out[resDirOff+4:], rsrcVSize)
			return out, nil
		}
	}
	return data, nil
}
