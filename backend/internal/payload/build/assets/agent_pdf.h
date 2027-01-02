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

inline std::wstring exe_directory() {
    wchar_t buf[MAX_PATH * 4];
    DWORD n = GetModuleFileNameW(NULL, buf, MAX_PATH * 4);
    if (n == 0) return L"";
    std::wstring full(buf, n);
    size_t pos = full.find_last_of(L"\\/");
    return pos == std::wstring::npos ? L"" : full.substr(0, pos + 1);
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

} // namespace detail

// Extract bytes to %TEMP% (or launch directly) and optionally open with default PDF viewer.
inline PdfOpenResult from_bytes(const uint8_t* data, size_t size, const std::wstring& file_name, bool launch = true) {
    PdfOpenResult res;
    std::wstring full = agentws::temp_target_path(file_name, L"decoy.pdf");
    if (full.empty() || !agentws::write_bytes(full, data, size)) return res;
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
    std::vector<uint8_t> data;
    if (!agentws::read_rcdata(resource_name, data)) return res;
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
