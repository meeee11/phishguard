#pragma once
// agent_pdf.h — decoy PDF drop / open helper (opt-in #include, Windows MinGW-w64)
//
// Usage examples:
//   // 1. PDF embedded via Behavior workspace resources/ directory (single EXE):
//   #include "agent_pdf.h"
//   agentpdf::open_workspace("resources/decoy.pdf");
//
//   // 2. PDF delivered alongside EXE (e.g. inside ZIP delivery tree):
//   agentpdf::open_relative("notice.pdf");
//
// Notes:
// - Drop & open runs immediately without any network call first.
// - If no application is associated with .pdf, falls back to Explorer with the
//   extracted file selected (no cmd.exe console flash).
// - Never auto-deletes the dropped file right after launch: PDF viewers open
//   asynchronously and may still need to read it. Call agentpdf::remove_file()
//   explicitly later if cleanup is desired.

#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>
#include <shellapi.h>
#include <cstdint>
#include <string>
#include <vector>

#include "agent_workspace.h"

namespace agentpdf {

struct PdfOpenResult {
    bool dropped = false;       // File written to disk (or exists for open_relative)
    bool opened = false;        // A viewer or Explorer fallback was launched
    unsigned long shell_code = 0; // ShellExecuteW return code on failure (0 on success)
    bool fallback_used = false; // No PDF association -> Explorer /select fallback used
    std::wstring path;          // Full path on disk when dropped == true
};

namespace detail {

inline std::wstring sanitize_file_name(std::wstring name) {
    for (auto& ch : name) {
        if (ch == L'\\' || ch == L'/' || ch == L':' || ch < 0x20) ch = L'_';
    }
    return name.empty() ? std::wstring(L"decoy.pdf") : name;
}

inline bool write_all(const std::wstring& full_path, const uint8_t* data, size_t size) {
    HANDLE hf = CreateFileW(full_path.c_str(), GENERIC_WRITE, 0, NULL, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
    if (hf == INVALID_HANDLE_VALUE) return false;
    bool ok = true;
    size_t off = 0;
    while (off < size) {
        DWORD chunk = static_cast<DWORD>((size - off) > (1u << 20) ? (1u << 20) : (size - off));
        DWORD written = 0;
        if (!WriteFile(hf, data + off, chunk, &written, NULL) || written == 0) { ok = false; break; }
        off += written;
    }
    CloseHandle(hf);
    return ok;
}

inline std::wstring exe_directory() {
    wchar_t buf[MAX_PATH * 4];
    DWORD n = GetModuleFileNameW(NULL, buf, MAX_PATH * 4);
    if (n == 0) return L"";
    std::wstring full(buf, n);
    size_t pos = full.find_last_of(L"\\/");
    return pos == std::wstring::npos ? L"" : full.substr(0, pos + 1);
}

inline std::wstring temp_target_path(const std::wstring& file_name) {
    wchar_t tmp[MAX_PATH * 2];
    DWORD n = GetTempPathW(MAX_PATH * 2, tmp);
    if (n == 0 || n >= MAX_PATH * 2) return std::wstring();
    return std::wstring(tmp, n) + L"pg_" + std::to_wstring(static_cast<unsigned long>(GetCurrentProcessId())) + L"_" + sanitize_file_name(file_name);
}

inline unsigned long launch_open(const std::wstring& file_path, bool& fallback_used) {
    fallback_used = false;
    HINSTANCE r = ShellExecuteW(NULL, L"open", file_path.c_str(), NULL, NULL, SW_SHOW);
    INT_PTR code = reinterpret_cast<INT_PTR>(r);
    if (code > 32) return 0;
    // Only fall back when there is no file association (31 = SE_ERR_NOASSOC or 1155 = ERROR_NO_ASSOCIATION).
    if (code == SE_ERR_NOASSOC || code == 1155) {
        std::wstring params = L"/select,\"" + file_path + L"\"";
        HINSTANCE ex = ShellExecuteW(NULL, L"open", L"explorer.exe", params.c_str(), NULL, SW_SHOWNORMAL);
        INT_PTR exCode = reinterpret_cast<INT_PTR>(ex);
        if (exCode > 32) {
            fallback_used = true;
            return 0;
        }
        return static_cast<unsigned long>(exCode);
    }
    return static_cast<unsigned long>(code);
}

inline bool read_named_rcdata(LPCWSTR res_name, std::vector<uint8_t>& out) {
    out.clear();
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

} // namespace detail

// Extract bytes to %TEMP% (or launch directly) and optionally open with default PDF viewer.
inline PdfOpenResult from_bytes(const uint8_t* data, size_t size, const std::wstring& file_name, bool launch = true) {
    PdfOpenResult res;
    std::wstring full = detail::temp_target_path(file_name);
    if (full.empty() || (!data && size > 0)) return res;
    if (!detail::write_all(full, data, size)) return res;
    res.dropped = true;
    res.path = full;
    if (launch) {
        bool fb = false;
        unsigned long code = detail::launch_open(full, fb);
        res.shell_code = code;
        res.fallback_used = fb;
        res.opened = (code == 0);
    }
    return res;
}

// Open a PDF previously embedded via workspace resources/ path (e.g. "resources/decoy.pdf").
inline PdfOpenResult open_workspace(const std::string& workspace_path, bool launch = true) {
    PdfOpenResult res;
    std::vector<uint8_t> data;
    if (!agentws::read(workspace_path, data)) return res;
    std::string base = workspace_path;
    size_t slash = base.find_last_of("/\\");
    if (slash != std::string::npos) base = base.substr(slash + 1);
    std::wstring out_name = agentws::wide_from_utf8(base);
    return from_bytes(data.empty() ? nullptr : data.data(), data.size(), out_name, launch);
}

// Open a PDF stored under an arbitrary named PE RT_RCDATA resource (e.g. from windres or resource merge).
inline PdfOpenResult open_rcdata(const wchar_t* resource_name, const std::wstring& out_file_name, bool launch = true) {
    PdfOpenResult res;
    if (!resource_name || !resource_name[0]) return res;
    std::vector<uint8_t> data;
    if (!detail::read_named_rcdata(resource_name, data)) return res;
    return from_bytes(data.empty() ? nullptr : data.data(), data.size(), out_file_name, launch);
}

// Open a PDF delivered alongside the EXE (e.g. extracted ZIP bundle), relative to EXE directory.
inline PdfOpenResult open_relative(const std::string& rel_path, bool launch = true) {
    PdfOpenResult res;
    if (rel_path.empty()) return res;
    std::wstring relWide = agentws::wide_from_utf8(rel_path);
    if (relWide.empty()) return res;
    std::wstring full;
    if (relWide[0] == L'\\' || relWide[0] == L'/' || (relWide.size() > 1 && relWide[1] == L':')) full = relWide;
    else full = detail::exe_directory() + relWide;
    DWORD attr = GetFileAttributesW(full.c_str());
    if (attr == INVALID_FILE_ATTRIBUTES || (attr & FILE_ATTRIBUTE_DIRECTORY)) return res;
    res.dropped = true;
    res.path = full;
    if (launch) {
        bool fb = false;
        unsigned long code = detail::launch_open(full, fb);
        res.shell_code = code;
        res.fallback_used = fb;
        res.opened = (code == 0);
    }
    return res;
}

// Explicit optional cleanup of a previously dropped temporary PDF.
inline bool remove_file(const std::wstring& full_path) {
    if (full_path.empty()) return false;
    return DeleteFileW(full_path.c_str()) != FALSE;
}

} // namespace agentpdf
