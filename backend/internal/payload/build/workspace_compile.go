package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"phishguard/internal/payload/model"
	"phishguard/internal/peutil"
)

func baseSystemLibraries() []string {
	return []string{"-lws2_32", "-liphlpapi", "-lgdiplus", "-lbcrypt", "-lole32", "-lwinhttp", "-lshell32", "-ladvapi32", "-luser32", "-lgdi32"}
}

// compileFlagsFor builds the deterministic, allowlisted g++ flag slice for
// structured CompileOptions. tmpDir is only used to expand relative include_dirs.
func compileFlagsFor(tmpDir string, opts model.CompileOptions) []string {
	subsystem := "-mwindows"
	if opts.Subsystem == "console" {
		subsystem = "-mconsole"
	}
	flags := []string{
		"-std=" + opts.Std, "-" + opts.Optimization, subsystem,
		"-static", "-s",
	}
	for _, d := range opts.Defines {
		flags = append(flags, "-D"+d)
	}
	for _, dir := range opts.IncludeDirs {
		flags = append(flags, "-I"+filepath.Join(tmpDir, filepath.FromSlash(dir)))
	}
	for _, p := range opts.FlagsPreset {
		flags = append(flags, model.CompilePresetFlag(p))
	}
	for _, lib := range opts.Libraries {
		flags = append(flags, "-l"+lib)
	}
	flags = append(flags, baseSystemLibraries()...)
	return flags
}

// CompileOptionsDigest hashes the normalized compile options for L0 cache keys.
func CompileOptionsDigest(opts *model.CompileOptions) string {
	co := model.EffectiveCompileOptions(opts)
	raw, _ := json.Marshal(co)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func workspaceHeaderDigest(files []model.WorkspaceFile) string {
	hdr := model.GenerateWorkspaceHeader(files)
	sum := sha256.Sum256([]byte(hdr))
	return hex.EncodeToString(sum[:])
}

// WorkspaceCodeDigest covers staged compile-time workspace files plus the
// generated workspace header (resource path -> resource name table). Resource
// bytes themselves are excluded so editing a PDF in resources/ only busts L1.
func WorkspaceCodeDigest(files []model.WorkspaceFile) string {
	in := model.WorkspaceBuildInputDigest(files)
	hdr := workspaceHeaderDigest(files)
	if in == "" && len(hdr) == 0 {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(in))
	h.Write([]byte{0})
	h.Write([]byte(hdr))
	return hex.EncodeToString(h.Sum(nil))
}

func validateWorkspaceAgainstCustomHeaders(files []model.WorkspaceFile, customHeaders []model.RuntimeHeader) error {
	staged := make(map[string]string)
	for _, f := range files {
		if model.IsWorkspaceStagedPath(f.Path) {
			staged[strings.ToLower(f.Path)] = f.Path
		}
	}
	for _, hdr := range customHeaders {
		if orig, ok := staged[strings.ToLower(hdr.Name)]; ok {
			return fmt.Errorf("workspace file %q conflicts with global custom header %q", orig, hdr.Name)
		}
	}
	return nil
}

func writeStagedFile(tmpDir, relPath string, data []byte) error {
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if cleanRel == "." || strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
		return fmt.Errorf("invalid staged workspace path %q", relPath)
	}
	target := filepath.Join(tmpDir, cleanRel)
	relCheck, err := filepath.Rel(tmpDir, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("workspace path %q escapes build directory", relPath)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func windresCandidates(arch model.Arch, compilerPath string) []string {
	prefix := "x86_64-w64-mingw32-"
	if arch == model.ArchX86 {
		prefix = "i686-w64-mingw32-"
	}
	plain := []string{prefix + "windres"}
	if arch == model.ArchX86 {
		plain = append(plain, "x86_64-w64-mingw32-windres")
	}
	plain = append(plain, "windres")
	var out []string
	if compilerPath != "" {
		dir := filepath.Dir(compilerPath)
		for _, name := range plain {
			out = append(out, filepath.Join(dir, name), filepath.Join(dir, name+".exe"))
		}
	}
	out = append(out, plain...)
	return out
}

func (c *Compiler) resolveWindres(arch model.Arch) (string, error) {
	if !arch.Valid() {
		return "", fmt.Errorf("unsupported architecture %q", arch)
	}
	c.mu.Lock()
	if p, ok := c.windres[arch]; ok {
		c.mu.Unlock()
		return p, nil
	}
	c.mu.Unlock()

	compilerPath, _ := c.resolve(arch)
	var lastErr error
	for _, cand := range windresCandidates(arch, compilerPath) {
		resolved := ""
		if filepath.IsAbs(cand) || strings.ContainsRune(cand, os.PathSeparator) {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				resolved = cand
			}
		} else if p, err := exec.LookPath(cand); err == nil {
			resolved = p
		}
		if resolved == "" {
			continue
		}
		base := strings.ToLower(filepath.Base(resolved))
		if !strings.Contains(base, "windres") {
			lastErr = fmt.Errorf("unexpected windres binary name %s", base)
			continue
		}
		c.mu.Lock()
		c.windres[arch] = resolved
		c.mu.Unlock()
		return resolved, nil
	}
	if lastErr == nil {
		lastErr = errors.New("windres not found alongside compiler or in PATH")
	}
	return "", fmt.Errorf("MinGW windres for %s not found: %w", arch, lastErr)
}

func (c *Compiler) windresFingerprint(arch model.Arch) string {
	c.mu.Lock()
	if fp, ok := c.windresFingerprints[arch]; ok {
		c.mu.Unlock()
		return fp
	}
	c.mu.Unlock()
	p, err := c.resolveWindres(arch)
	if err != nil {
		sum := sha256.Sum256([]byte("missing-windres|" + string(arch)))
		return hex.EncodeToString(sum[:])
	}
	ver, _ := exec.Command(p, "--version").CombinedOutput()
	triple := "pe-x86-64"
	if arch == model.ArchX86 {
		triple = "pe-i386"
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(string(ver)) + "|" + triple + "|-O coff"))
	fp := hex.EncodeToString(sum[:])
	c.mu.Lock()
	c.windresFingerprints[arch] = fp
	c.mu.Unlock()
	return fp
}

// CompileWorkspace stages builtin assets, global custom headers, inline workspace
// build-input files, and the generated agent_workspace.h into a temp build dir,
// compiles .rc files with windres, and compiles/links agent.cpp + workspace .cpp
// units and .a archives with MinGW g++.
func (c *Compiler) CompileWorkspace(ctx context.Context, arch model.Arch, source string, customHeaders []model.RuntimeHeader, files []model.WorkspaceFile, opts *model.CompileOptions) ([]byte, error) {
	if !arch.Valid() {
		return nil, fmt.Errorf("unsupported architecture %q", arch)
	}
	if len(source) > 8<<20 {
		return nil, fmt.Errorf("template source exceeds 8 MiB")
	}
	files = model.NormalizeWorkspaceFiles(files)
	if err := model.ValidateWorkspaceFiles(files); err != nil {
		return nil, err
	}
	if err := model.ValidateCompileOptions(opts); err != nil {
		return nil, err
	}
	if err := validateWorkspaceAgainstCustomHeaders(files, customHeaders); err != nil {
		return nil, err
	}
	co := model.EffectiveCompileOptions(opts)

	compilerPath, err := c.resolve(arch)
	if err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp("", "phishguard-agentbuild-*")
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
	for _, hdr := range customHeaders {
		if err := model.ValidateCustomHeader(&hdr); err != nil {
			return nil, fmt.Errorf("invalid custom header %q: %w", hdr.Name, err)
		}
		target := filepath.Join(tmpDir, hdr.Name)
		if err := os.WriteFile(target, []byte(hdr.Content), 0o644); err != nil {
			return nil, fmt.Errorf("stage custom header %q: %w", hdr.Name, err)
		}
	}

	wsHeader := model.GenerateWorkspaceHeader(files)
	if err := os.WriteFile(filepath.Join(tmpDir, model.WorkspaceGeneratedHeaderName), []byte(wsHeader), 0o644); err != nil {
		return nil, fmt.Errorf("write generated workspace header: %w", err)
	}

	var srcUnits, archives, rcPaths []string
	for _, f := range files {
		if !model.IsWorkspaceStagedPath(f.Path) {
			continue
		}
		data, derr := model.DecodeWorkspaceFile(f)
		if derr != nil {
			return nil, derr
		}
		if err := writeStagedFile(tmpDir, f.Path, data); err != nil {
			return nil, fmt.Errorf("stage workspace file %q: %w", f.Path, err)
		}
		abs := filepath.Join(tmpDir, filepath.FromSlash(f.Path))
		role := model.WorkspaceFileRole(f.Path)
		switch role {
		case "source":
			srcUnits = append(srcUnits, abs)
		case "archive":
			archives = append(archives, abs)
		case "rc":
			rcPaths = append(rcPaths, abs)
		}
	}
	sort.Strings(srcUnits)
	sort.Strings(archives)
	sort.Strings(rcPaths)

	if err := os.WriteFile(srcPath, []byte(source), 0o644); err != nil {
		return nil, err
	}

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("compile cancelled: %w", ctx.Err())
	}

	var rcObjects []string
	if len(rcPaths) > 0 {
		wr, werr := c.resolveWindres(arch)
		if werr != nil {
			return nil, werr
		}
		objDir := filepath.Join(tmpDir, ".pgbuild")
		if err := os.MkdirAll(objDir, 0o755); err != nil {
			return nil, err
		}
		target := "pe-x86-64"
		if arch == model.ArchX86 {
			target = "pe-i386"
		}
		for i, rcPath := range rcPaths {
			objPath := filepath.Join(objDir, fmt.Sprintf("res_%d.o", i))
			wrArgs := []string{"-I", tmpDir, "-F", target, "-O", "coff", rcPath, "-o", objPath}
			wcmd := exec.CommandContext(ctx, wr, wrArgs...)
			wcmd.Dir = tmpDir
			wout, werr := wcmd.CombinedOutput()
			if werr != nil {
				return nil, fmt.Errorf("windres failed: %w\n%s", werr, sanitizeCompilerOutput(string(wout), tmpDir))
			}
			rcObjects = append(rcObjects, objPath)
		}
	}

	inputs := make([]string, 0, 1+len(srcUnits)+1+len(rcObjects)+len(archives))
	inputs = append(inputs, srcPath)
	inputs = append(inputs, srcUnits...)
	inputs = append(inputs, rsrcPath)
	inputs = append(inputs, rcObjects...)
	inputs = append(inputs, archives...)

	args := append([]string(nil), inputs...)
	args = append(args, "-o", exePath, "-ffile-prefix-map="+tmpDir+"=.")
	if slash := filepath.ToSlash(tmpDir); slash != tmpDir {
		args = append(args, "-ffile-prefix-map="+slash+"=.")
	}
	args = append(args, "-I"+tmpDir)
	args = append(args, compileFlagsFor(tmpDir, co)...)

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
