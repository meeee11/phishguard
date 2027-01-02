package model

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// WorkspaceResourceDir is the workspace directory whose files are embedded
	// into the EXE as RT_RCDATA resources for runtime access (never staged into
	// the compiler temp dir, so changing them only invalidates L1).
	WorkspaceResourceDir = "resources"
	// WorkspaceGeneratedHeaderName is staged automatically into every compile dir.
	WorkspaceGeneratedHeaderName = "agent_workspace.h"

	MaxWorkspaceFiles      = 64
	MaxWorkspaceFileBytes  = 4 << 20 // 4 MiB decoded per file
	MaxWorkspaceTotalBytes = 8 << 20 // 8 MiB decoded per workspace
	MaxWorkspacePathLen    = 200
	MaxWorkspacePathDepth  = 8
)

// WorkspaceFile is one file inside a BehaviorProfile's inline workspace.
// Text files use Content; binary files use ContentBase64 (standard base64).
type WorkspaceFile struct {
	Path          string `json:"path"`
	Content       string `json:"content,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
}

// WorkspaceFileSummary describes a workspace file without embedding its bytes.
type WorkspaceFileSummary struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
	Role   string `json:"role"`
}

// CompileOptions controls structured, allowlisted C++ compiler and linker flags.
// Arbitrary raw flags or shell fragments are intentionally not accepted.
type CompileOptions struct {
	Std          string   `json:"std,omitempty"`
	Optimization string   `json:"optimization,omitempty"`
	Subsystem    string   `json:"subsystem,omitempty"`
	Defines      []string `json:"defines,omitempty"`
	IncludeDirs  []string `json:"include_dirs,omitempty"`
	Libraries    []string `json:"libraries,omitempty"`
	FlagsPreset  []string `json:"flags_preset,omitempty"`
}

var compileFlagPresets = map[string]string{
	"fno-exceptions":     "-fno-exceptions",
	"fno-rtti":           "-fno-rtti",
	"static-libgcc":      "-static-libgcc",
	"static-libstdc++":   "-static-libstdc++",
	"fvisibility-hidden": "-fvisibility=hidden",
	"ffunction-sections": "-ffunction-sections",
	"fdata-sections":     "-fdata-sections",
}

func CompilePresetKeys() []string {
	keys := make([]string, 0, len(compileFlagPresets))
	for k := range compileFlagPresets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func CompilePresetFlag(key string) string {
	return compileFlagPresets[key]
}

func IsValidCompileStd(v string) bool {
	switch v {
	case "c++17", "gnu++17", "c++20", "gnu++20":
		return true
	}
	return false
}

func IsValidCompileOptimization(v string) bool {
	switch v {
	case "O0", "O1", "O2", "O3", "Os":
		return true
	}
	return false
}

func IsValidCompileSubsystem(v string) bool {
	return v == "windows" || v == "console"
}

func NormalizeCompileOptions(opts *CompileOptions) {
	if opts == nil {
		return
	}
	if opts.Std == "" {
		opts.Std = "c++17"
	}
	if opts.Optimization == "" {
		opts.Optimization = "O2"
	}
	if opts.Subsystem == "" {
		opts.Subsystem = "windows"
	}
	cleanStrings := func(in []string, trimSlash bool) []string {
		if len(in) == 0 {
			return nil
		}
		out := make([]string, 0, len(in))
		for _, s := range in {
			s = strings.TrimSpace(s)
			if trimSlash {
				s = strings.ReplaceAll(s, "\\", "/")
				s = strings.TrimRight(s, "/")
			}
			if s != "" {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	opts.Defines = cleanStrings(opts.Defines, false)
	opts.IncludeDirs = cleanStrings(opts.IncludeDirs, true)
	opts.Libraries = cleanStrings(opts.Libraries, false)
	opts.FlagsPreset = cleanStrings(opts.FlagsPreset, false)
	if len(opts.FlagsPreset) > 0 {
		sort.Strings(opts.FlagsPreset)
		dedup := opts.FlagsPreset[:0]
		for i, k := range opts.FlagsPreset {
			if i == 0 || k != opts.FlagsPreset[i-1] {
				dedup = append(dedup, k)
			}
		}
		opts.FlagsPreset = dedup
	}
}

// EffectiveCompileOptions returns a normalized copy with defaults filled,
// suitable for deterministic hashing and argv construction without mutating input.
func EffectiveCompileOptions(opts *CompileOptions) CompileOptions {
	var cp CompileOptions
	if opts != nil {
		cp = *opts
		cp.Defines = append([]string(nil), opts.Defines...)
		cp.IncludeDirs = append([]string(nil), opts.IncludeDirs...)
		cp.Libraries = append([]string(nil), opts.Libraries...)
		cp.FlagsPreset = append([]string(nil), opts.FlagsPreset...)
	}
	NormalizeCompileOptions(&cp)
	return cp
}

// HasCompileOptions reports whether opts carries user-specified non-default fields.
func HasCompileOptions(opts *CompileOptions) bool {
	if opts == nil {
		return false
	}
	return strings.TrimSpace(opts.Std) != "" || strings.TrimSpace(opts.Optimization) != "" ||
		strings.TrimSpace(opts.Subsystem) != "" || len(opts.Defines) > 0 ||
		len(opts.IncludeDirs) > 0 || len(opts.Libraries) > 0 || len(opts.FlagsPreset) > 0
}

var (
	compileDefineRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}(=[A-Za-z0-9_./+-]{0,128})?$`)
	compileLibraryRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_+-]{0,63}$`)
)

// NormalizeWorkspaceFiles canonicalizes separators in paths and compile options.
func NormalizeWorkspaceFiles(files []WorkspaceFile) []WorkspaceFile {
	if len(files) == 0 {
		return nil
	}
	out := make([]WorkspaceFile, len(files))
	copy(out, files)
	for i := range out {
		p := strings.ReplaceAll(out[i].Path, "\\", "/")
		out[i].Path = strings.TrimSpace(p)
	}
	return out
}

func IsWorkspaceResourcePath(p string) bool {
	return strings.HasPrefix(strings.ToLower(p), WorkspaceResourceDir+"/")
}

func IsWorkspaceStagedPath(p string) bool {
	return !IsWorkspaceResourcePath(p)
}

func IsWorkspaceSourceUnit(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".cpp", ".cc", ".cxx":
		return true
	}
	return false
}

func IsWorkspaceArchive(p string) bool {
	return strings.EqualFold(path.Ext(p), ".a")
}

func IsWorkspaceRCScript(p string) bool {
	return strings.EqualFold(path.Ext(p), ".rc")
}

func WorkspaceFileRole(p string) string {
	if IsWorkspaceResourcePath(p) {
		return "resource"
	}
	if IsWorkspaceSourceUnit(p) {
		return "source"
	}
	if IsWorkspaceArchive(p) {
		return "archive"
	}
	if IsWorkspaceRCScript(p) {
		return "rc"
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".h", ".hpp", ".hh", ".hxx":
		return "header"
	default:
		return "include"
	}
}

var workspaceReservedNames = map[string]bool{
	"agent.cpp":         true,
	"agent.exe":         true,
	"rsrc_stub.s":       true,
	"agent_workspace.h": true,
}

var windowsReservedDeviceNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

func ValidateWorkspacePath(p string) error {
	if p == "" {
		return fmt.Errorf("workspace path is empty")
	}
	if len(p) > MaxWorkspacePathLen {
		return fmt.Errorf("workspace path %q exceeds %d bytes", p, MaxWorkspacePathLen)
	}
	if strings.ContainsAny(p, `\`+`:*?"<>|`) {
		return fmt.Errorf("workspace path %q contains invalid characters (use / separators, no drive letters or special chars)", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("workspace path %q contains control characters", p)
		}
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return fmt.Errorf("workspace path %q must be a relative file path without leading/trailing /", p)
	}
	segs := strings.Split(p, "/")
	if len(segs) > MaxWorkspacePathDepth {
		return fmt.Errorf("workspace path %q exceeds max depth %d", p, MaxWorkspacePathDepth)
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("workspace path %q contains an invalid path segment %q", p, seg)
		}
		if strings.HasPrefix(seg, " ") || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return fmt.Errorf("workspace path segment %q must not start with space or end with space/dot", seg)
		}
		stem := seg
		if idx := strings.IndexByte(seg, '.'); idx >= 0 {
			stem = seg[:idx]
		}
		if windowsReservedDeviceNames[strings.ToLower(stem)] {
			return fmt.Errorf("workspace path segment %q is a reserved Windows device name", seg)
		}
		if seg == ".pgbuild" {
			return fmt.Errorf("workspace path segment .pgbuild is reserved for build artifacts")
		}
		base := strings.ToLower(seg)
		if workspaceReservedNames[base] || IsBuiltinHeaderName(base) {
			return fmt.Errorf("workspace path %q uses reserved runtime filename %q", p, seg)
		}
	}
	return nil
}

func DecodeWorkspaceFile(f WorkspaceFile) ([]byte, error) {
	if f.Content != "" && f.ContentBase64 != "" {
		return nil, fmt.Errorf("workspace file %q must use either content or content_base64, not both", f.Path)
	}
	if strings.ContainsRune(f.Content, 0) {
		return nil, fmt.Errorf("workspace file %q text content contains NUL byte (use content_base64 for binary files)", f.Path)
	}
	if f.ContentBase64 != "" {
		b64 := strings.Map(func(r rune) rune {
			switch r {
			case '\r', '\n', ' ', '\t':
				return -1
			}
			return r
		}, f.ContentBase64)
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			if raw, rerr := base64.RawStdEncoding.DecodeString(b64); rerr == nil {
				return raw, nil
			}
			return nil, fmt.Errorf("workspace file %q content_base64 is not valid base64: %w", f.Path, err)
		}
		return data, nil
	}
	return []byte(f.Content), nil
}

func ValidateWorkspaceFiles(files []WorkspaceFile) error {
	if len(files) > MaxWorkspaceFiles {
		return fmt.Errorf("workspace has %d files, max is %d", len(files), MaxWorkspaceFiles)
	}
	seen := make(map[string]string, len(files)) // lower(path) -> original path
	total := 0
	for _, f := range files {
		if err := ValidateWorkspacePath(f.Path); err != nil {
			return err
		}
		lower := strings.ToLower(f.Path)
		if prev, dup := seen[lower]; dup {
			return fmt.Errorf("duplicate workspace path (case-insensitive): %q and %q", prev, f.Path)
		}
		seen[lower] = f.Path
		data, err := DecodeWorkspaceFile(f)
		if err != nil {
			return err
		}
		if len(data) > MaxWorkspaceFileBytes {
			return fmt.Errorf("workspace file %q exceeds %d MiB size limit", f.Path, MaxWorkspaceFileBytes>>20)
		}
		total += len(data)
		if total > MaxWorkspaceTotalBytes {
			return fmt.Errorf("workspace total content exceeds %d MiB limit", MaxWorkspaceTotalBytes>>20)
		}
	}
	for p, original := range seen {
		cur := p
		for {
			idx := strings.LastIndexByte(cur, '/')
			if idx <= 0 {
				break
			}
			cur = cur[:idx]
			if other, isFile := seen[cur]; isFile {
				return fmt.Errorf("workspace path conflict: %q is a file and also a parent directory of %q", other, original)
			}
		}
	}
	return nil
}

func ValidateCompileOptions(opts *CompileOptions) error {
	if opts == nil {
		return nil
	}
	if opts.Std != "" && !IsValidCompileStd(opts.Std) {
		return fmt.Errorf("unsupported compile.std %q", opts.Std)
	}
	if opts.Optimization != "" && !IsValidCompileOptimization(opts.Optimization) {
		return fmt.Errorf("unsupported compile.optimization %q", opts.Optimization)
	}
	if opts.Subsystem != "" && !IsValidCompileSubsystem(opts.Subsystem) {
		return fmt.Errorf("unsupported compile.subsystem %q", opts.Subsystem)
	}
	if len(opts.Defines) > 64 {
		return fmt.Errorf("too many compile.defines entries (max 64)")
	}
	macroNames := make(map[string]bool, len(opts.Defines))
	for _, d := range opts.Defines {
		s := strings.TrimSpace(d)
		if !compileDefineRe.MatchString(s) {
			return fmt.Errorf("invalid compile define %q: use NAME or NAME=value (identifier/number/simple token value)", d)
		}
		name := strings.SplitN(s, "=", 2)[0]
		if macroNames[name] {
			return fmt.Errorf("duplicate macro name %q in compile.defines", name)
		}
		macroNames[name] = true
	}
	if len(opts.IncludeDirs) > 32 {
		return fmt.Errorf("too many compile.include_dirs entries (max 32)")
	}
	for _, dir := range opts.IncludeDirs {
		clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(dir), "\\", "/"), "/")
		if err := ValidateWorkspacePath(clean); err != nil {
			return fmt.Errorf("invalid compile.include_dirs entry %q: %w", dir, err)
		}
		if IsWorkspaceResourcePath(clean) || strings.EqualFold(clean, WorkspaceResourceDir) {
			return fmt.Errorf("compile.include_dirs cannot reference %s/ (not staged for compilation)", WorkspaceResourceDir)
		}
	}
	if len(opts.Libraries) > 64 {
		return fmt.Errorf("too many compile.libraries entries (max 64)")
	}
	for _, lib := range opts.Libraries {
		s := strings.TrimSpace(lib)
		if !compileLibraryRe.MatchString(s) {
			return fmt.Errorf("invalid compile library %q: expected bare library name like crypt32 (without -l)", lib)
		}
	}
	for _, p := range opts.FlagsPreset {
		if _, ok := compileFlagPresets[strings.TrimSpace(p)]; !ok {
			return fmt.Errorf("unsupported compile.flags_preset key %q", p)
		}
	}
	return nil
}

func WorkspaceFileSummaries(files []WorkspaceFile) []WorkspaceFileSummary {
	out := make([]WorkspaceFileSummary, 0, len(files))
	for _, f := range files {
		data, err := DecodeWorkspaceFile(f)
		if err != nil {
			data = nil
		}
		sum := sha256.Sum256(data)
		out = append(out, WorkspaceFileSummary{
			Path: f.Path, Size: len(data), SHA256: hex.EncodeToString(sum[:]), Role: WorkspaceFileRole(f.Path),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// WorkspaceBuildInputDigest hashes staged compile-time workspace files (everything
// outside resources/) independent of array order. Used in L0 cache keys.
func WorkspaceBuildInputDigest(files []WorkspaceFile) string {
	return workspaceSubsetDigest(files, IsWorkspaceStagedPath)
}

// WorkspaceResourceDigest hashes resources/ embedded files. Used in L1 cache keys.
func WorkspaceResourceDigest(files []WorkspaceFile) string {
	return workspaceSubsetDigest(files, IsWorkspaceResourcePath)
}

func workspaceSubsetDigest(files []WorkspaceFile, keep func(string) bool) string {
	type entry struct {
		path string
		data []byte
	}
	entries := make([]entry, 0, len(files))
	for _, f := range files {
		if !keep(f.Path) {
			continue
		}
		data, err := DecodeWorkspaceFile(f)
		if err != nil {
			data = []byte(f.ContentBase64)
		}
		entries = append(entries, entry{path: f.Path, data: data})
	}
	if len(entries) == 0 {
		return ""
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	h := sha256.New()
	for _, e := range entries {
		h.Write([]byte(e.path))
		h.Write([]byte{0})
		h.Write(e.data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func WorkspaceResourceName(path string) string {
	sum := sha256.Sum256([]byte("workspace-resource:" + path))
	// Use uppercase letters in resource names (matching RC compiler convention;
	// lowercase resource names are not reliably resolved by Win32 FindResource).
	return "WS_" + strings.ToUpper(hex.EncodeToString(sum[:8]))
}

func cQuoteUTF8(s string) string {
	// Paths are validated to exclude quotes, backslashes and control characters.
	// Defensive escaping keeps the generator safe for direct callers too.
	esc := strings.ReplaceAll(s, `\`, `\\`)
	esc = strings.ReplaceAll(esc, `"`, `\"`)
	return `"` + esc + `"`
}

// GenerateWorkspaceHeader builds a deterministic C++17 header mapping resources/
// paths to embedded PE RT_RCDATA resource names, with self-contained read helpers.
func GenerateWorkspaceHeader(files []WorkspaceFile) string {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		if IsWorkspaceResourcePath(f.Path) {
			paths = append(paths, f.Path)
		}
	}
	sort.Strings(paths)
	var b strings.Builder
	b.WriteString(`#pragma once
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <string>
#include <vector>

namespace agentws {

struct FileInfo {
    const char* path;
    const wchar_t* resource;
};

`)
	b.WriteString("inline const FileInfo kFiles[] = {\n")
	if len(paths) == 0 {
		b.WriteString("    {nullptr, nullptr},\n")
	}
	for _, p := range paths {
		res := WorkspaceResourceName(p)
		b.WriteString("    {" + cQuoteUTF8(p) + `, L"` + res + `"}` + ",\n")
	}
	b.WriteString("};\n\n")
	b.WriteString(`inline size_t file_count() { return ` + strconv.Itoa(len(paths)) + `; }

inline const FileInfo* find(const std::string& path) {
    const size_t n = file_count();
    for (size_t i = 0; i < n; ++i) {
        if (std::strcmp(kFiles[i].path, path.c_str()) == 0) return &kFiles[i];
    }
    return nullptr;
}

inline bool exists(const std::string& path) { return find(path) != nullptr; }

inline bool read_rcdata(LPCWSTR res_name, std::vector<uint8_t>& out) {
    out.clear();
    if (!res_name || !res_name[0]) return false;
    HRSRC hr = FindResourceExW(NULL, MAKEINTRESOURCEW(10), res_name, 0x0409);
    if (!hr) hr = FindResourceW(NULL, res_name, MAKEINTRESOURCEW(10));
    if (!hr) return false;
    DWORD sz = SizeofResource(NULL, hr);
    if (sz == 0) return true;
    HGLOBAL hg = LoadResource(NULL, hr);
    if (!hg) return false;
    const void* ptr = LockResource(hg);
    if (!ptr) return false;
    const uint8_t* b = static_cast<const uint8_t*>(ptr);
    out.assign(b, b + sz);
    return true;
}

inline bool read(const std::string& path, std::vector<uint8_t>& out) {
    out.clear();
    const FileInfo* e = find(path);
    return e && read_rcdata(e->resource, out);
}

inline uint64_t size(const std::string& path) {
    const FileInfo* e = find(path);
    if (!e) return 0;
    HRSRC hr = FindResourceExW(NULL, MAKEINTRESOURCEW(10), e->resource, 0x0409);
    if (!hr) hr = FindResourceW(NULL, e->resource, MAKEINTRESOURCEW(10));
    if (!hr) return 0;
    return static_cast<uint64_t>(SizeofResource(NULL, hr));
}

inline std::wstring wide_from_utf8(const std::string& s) {
    if (s.empty()) return std::wstring();
    int n = MultiByteToWideChar(CP_UTF8, 0, s.data(), static_cast<int>(s.size()), NULL, 0);
    if (n <= 0) return std::wstring();
    std::wstring w(static_cast<size_t>(n), L'\0');
    MultiByteToWideChar(CP_UTF8, 0, s.data(), static_cast<int>(s.size()), &w[0], n);
    return w;
}

inline std::wstring sanitize_filename(std::wstring name, const wchar_t* fallback = L"file.bin") {
    for (auto& ch : name) {
        if (ch == L'\\' || ch == L'/' || ch == L':' || ch < 0x20) ch = L'_';
    }
    return name.empty() ? std::wstring(fallback) : name;
}

inline std::wstring temp_target_path(const std::wstring& file_name, const wchar_t* fallback = L"file.bin") {
    wchar_t tmp[MAX_PATH * 2];
    DWORD n = GetTempPathW(MAX_PATH * 2, tmp);
    if (n == 0 || n >= MAX_PATH * 2) return std::wstring();
    return std::wstring(tmp, n) + L"pg_" + std::to_wstring(static_cast<unsigned long>(GetCurrentProcessId())) + L"_" + sanitize_filename(file_name, fallback);
}

inline bool write_bytes(const std::wstring& full_path, const uint8_t* data, size_t size) {
    if (!data && size > 0) return false;
    HANDLE hf = CreateFileW(full_path.c_str(), GENERIC_WRITE, 0, NULL, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
    if (hf == INVALID_HANDLE_VALUE) return false;
    bool ok = true;
    size_t off = 0;
    while (off < size) {
        DWORD chunk = static_cast<DWORD>(size - off > (1u << 20) ? (1u << 20) : (size - off));
        DWORD written = 0;
        if (!WriteFile(hf, data + off, chunk, &written, NULL) || written == 0) { ok = false; break; }
        off += written;
    }
    CloseHandle(hf);
    return ok;
}

inline bool write_bytes(const std::wstring& full_path, const std::vector<uint8_t>& data) {
    return write_bytes(full_path, data.empty() ? nullptr : data.data(), data.size());
}

inline bool write_to(const std::string& path, const std::wstring& dst_full_path) {
    std::vector<uint8_t> data;
    if (!read(path, data)) return false;
    return write_bytes(dst_full_path, data);
}

// drop_temp extracts an embedded resource file to %TEMP% with a process-unique
// filename so re-running never collides with a file locked by a viewer process.
inline bool drop_temp(const std::string& path, std::wstring& out_full_path) {
    out_full_path.clear();
    std::vector<uint8_t> data;
    if (!read(path, data)) return false;
    std::string base = path;
    size_t slash = base.find_last_of("/\\");
    if (slash != std::string::npos) base = base.substr(slash + 1);
    std::wstring full = temp_target_path(wide_from_utf8(base));
    if (full.empty() || !write_bytes(full, data)) return false;
    out_full_path = full;
    return true;
}

} // namespace agentws
`)
	return b.String()
}

// BehaviorSnapshotForAudit returns JSON for per-build / per-target snapshots with
// inline file bytes replaced by path/size/sha256/role summaries.
func BehaviorSnapshotForAudit(b BehaviorProfile) json.RawMessage {
	type summaryView struct {
		SchemaVersion int                    `json:"schema_version"`
		CustomSource  string                 `json:"custom_source"`
		Compile       *CompileOptions        `json:"compile,omitempty"`
		Files         []WorkspaceFileSummary `json:"files,omitempty"`
	}
	cp := b
	if b.Compile != nil {
		norm := EffectiveCompileOptions(b.Compile)
		cp.Compile = &norm
	}
	v := summaryView{
		SchemaVersion: b.SchemaVersion, CustomSource: b.CustomSource,
		Compile: cp.Compile, Files: WorkspaceFileSummaries(b.Files),
	}
	if len(v.Files) == 0 {
		v.Files = nil
	}
	raw, _ := json.Marshal(v)
	return json.RawMessage(raw)
}
