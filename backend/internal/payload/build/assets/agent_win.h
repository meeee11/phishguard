#pragma once
// Win32 collection and helper primitives used by the generic agent runtime.

#include <string>
#include <vector>
#include <cstdio>
#include <cstring>
#include <ctime>
#include <algorithm>
#include <unordered_set>

namespace agentrt {

inline std::string wide_to_utf8(const std::wstring& w) {
    if (w.empty()) return std::string();
    int n = WideCharToMultiByte(CP_UTF8, 0, w.data(), (int)w.size(), NULL, 0, NULL, NULL);
    if (n <= 0) return std::string();
    std::string out((size_t)n, '\0');
    WideCharToMultiByte(CP_UTF8, 0, w.data(), (int)w.size(), &out[0], n, NULL, NULL);
    return out;
}

inline std::wstring utf8_to_wide(const std::string& s) {
    if (s.empty()) return std::wstring();
    int n = MultiByteToWideChar(CP_UTF8, 0, s.data(), (int)s.size(), NULL, 0);
    if (n <= 0) return std::wstring();
    std::wstring out((size_t)n, L'\0');
    MultiByteToWideChar(CP_UTF8, 0, s.data(), (int)s.size(), &out[0], n);
    return out;
}

inline std::string json_quote(const std::string& s) {
    std::string out;
    out.reserve(s.size() + 2);
    out.push_back('"');
    for (unsigned char c : s) {
        switch (c) {
            case '"': out += "\\\""; break;
            case '\\': out += "\\\\"; break;
            case '\b': out += "\\b"; break;
            case '\f': out += "\\f"; break;
            case '\n': out += "\\n"; break;
            case '\r': out += "\\r"; break;
            case '\t': out += "\\t"; break;
            default:
                if (c < 0x20) {
                    char buf[8];
                    sprintf(buf, "\\u%04x", (unsigned)c);
                    out += buf;
                } else {
                    out.push_back((char)c);
                }
        }
    }
    out.push_back('"');
    return out;
}

inline std::string get_hostname() {
    wchar_t buf[MAX_COMPUTERNAME_LENGTH + 1];
    DWORD size = MAX_COMPUTERNAME_LENGTH + 1;
    if (GetComputerNameW(buf, &size)) return wide_to_utf8(std::wstring(buf, size));
    return "Unknown";
}

inline std::string get_username() {
    wchar_t buf[UNLEN + 1];
    DWORD size = UNLEN + 1;
    if (GetUserNameW(buf, &size)) return wide_to_utf8(std::wstring(buf, size > 0 ? size - 1 : 0));
    return "Unknown";
}

inline std::string get_domain() {
    wchar_t buf[256];
    DWORD size = 256;
    if (GetEnvironmentVariableW(L"USERDOMAIN", buf, size) > 0) return wide_to_utf8(buf);
    return "";
}

inline std::string get_arch() {
    return sizeof(void*) == 8 ? "x64" : "x86";
}

inline bool is_admin() {
    BOOL admin = FALSE;
    SID_IDENTIFIER_AUTHORITY nt = SECURITY_NT_AUTHORITY;
    PSID group = NULL;
    if (AllocateAndInitializeSid(&nt, 2, SECURITY_BUILTIN_DOMAIN_RID, DOMAIN_ALIAS_RID_ADMINS,
                                 0, 0, 0, 0, 0, 0, &group)) {
        CheckTokenMembership(NULL, group, &admin);
        FreeSid(group);
    }
    return admin != FALSE;
}

struct OSInfo {
    std::string version;
    int major = 0, minor = 0, build = 0;
};

inline OSInfo get_os_info() {
    OSInfo info;
    typedef LONG(WINAPI* RtlGetVersionFn)(PRTL_OSVERSIONINFOW);
    HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
    if (ntdll) {
        RtlGetVersionFn fn = (RtlGetVersionFn)GetProcAddress(ntdll, "RtlGetVersion");
        if (fn) {
            RTL_OSVERSIONINFOW v;
            ZeroMemory(&v, sizeof(v));
            v.dwOSVersionInfoSize = sizeof(v);
            if (fn(&v) == 0) {
                info.major = (int)v.dwMajorVersion;
                info.minor = (int)v.dwMinorVersion;
                info.build = (int)v.dwBuildNumber;
                char buf[96];
                sprintf(buf, "Windows %d.%d Build %d", info.major, info.minor, info.build);
                info.version = buf;
                return info;
            }
        }
    }
    info.version = "Windows";
    return info;
}

inline const OSInfo& cached_os_info() {
    static const OSInfo info = get_os_info();
    return info;
}

inline std::string get_os_version() { return cached_os_info().version; }
inline long long get_os_major() { return cached_os_info().major; }
inline long long get_os_minor() { return cached_os_info().minor; }
inline long long get_os_build() { return cached_os_info().build; }

inline long long get_uptime_seconds() {
    ULONGLONG ms = GetTickCount64();
    return (long long)(ms / 1000ULL);
}

struct NetInfo {
    std::string macs;
    std::string ips;
    std::string gateway;
    std::string dns;
};

inline std::string join_unique(const std::vector<std::string>& vals, const std::string& sep) {
    std::string out;
    std::unordered_set<std::string> seen;
    seen.reserve(vals.size());
    for (const auto& v : vals) {
        if (v.empty() || !seen.insert(v).second) continue;
        if (!out.empty()) out += sep;
        out += v;
    }
    return out;
}

inline NetInfo get_net_info() {
    NetInfo ni;
    std::vector<std::string> macs, ips, gws;
    ULONG len = 15000;
    PIP_ADAPTER_INFO buf = (PIP_ADAPTER_INFO)malloc(len);
    if (buf) {
        if (GetAdaptersInfo(buf, &len) == ERROR_BUFFER_OVERFLOW) {
            free(buf);
            buf = (PIP_ADAPTER_INFO)malloc(len);
        }
        if (buf && GetAdaptersInfo(buf, &len) == ERROR_SUCCESS) {
            for (PIP_ADAPTER_INFO p = buf; p; p = p->Next) {
                char mac[32];
                sprintf(mac, "%02X:%02X:%02X:%02X:%02X:%02X",
                        p->Address[0], p->Address[1], p->Address[2], p->Address[3], p->Address[4], p->Address[5]);
                macs.push_back(mac);
                for (IP_ADDR_STRING* ip = &p->IpAddressList; ip; ip = ip->Next) {
                    std::string s = ip->IpAddress.String;
                    if (!s.empty() && s != "0.0.0.0" && s != "127.0.0.1") ips.push_back(s);
                }
                for (IP_ADDR_STRING* gw = &p->GatewayList; gw; gw = gw->Next) {
                    std::string s = gw->IpAddress.String;
                    if (!s.empty() && s != "0.0.0.0") gws.push_back(s);
                }
            }
        }
        free(buf);
    }
    ni.macs = join_unique(macs, ", ");
    ni.ips = join_unique(ips, ", ");
    ni.gateway = join_unique(gws, ", ");
    FIXED_INFO* fi = (FIXED_INFO*)malloc(sizeof(FIXED_INFO));
    ULONG fiLen = sizeof(FIXED_INFO);
    if (fi) {
        if (GetNetworkParams(fi, &fiLen) == ERROR_BUFFER_OVERFLOW) {
            free(fi);
            fi = (FIXED_INFO*)malloc(fiLen);
        }
        if (fi && GetNetworkParams(fi, &fiLen) == ERROR_SUCCESS) {
            std::vector<std::string> dns;
            for (IP_ADDR_STRING* d = &fi->DnsServerList; d; d = d->Next) {
                std::string s = d->IpAddress.String;
                if (!s.empty()) dns.push_back(s);
            }
            ni.dns = join_unique(dns, ", ");
        }
        free(fi);
    }
    return ni;
}

inline const NetInfo& cached_net_info() {
    static const NetInfo ni = get_net_info();
    return ni;
}

inline std::string get_mac_addresses() { return cached_net_info().macs; }
inline std::string get_internal_ips() { return cached_net_info().ips; }
inline std::string get_gateway() { return cached_net_info().gateway; }
inline std::string get_dns_servers() { return cached_net_info().dns; }

struct ProcessInfo {
    std::string name;
    std::string path;
    long long pid;
};

inline std::vector<ProcessInfo> list_processes(int limit, bool include_path) {
    std::vector<ProcessInfo> out;
    HANDLE snap = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
    if (snap == INVALID_HANDLE_VALUE) return out;
    PROCESSENTRY32W pe;
    pe.dwSize = sizeof(pe);
    if (Process32FirstW(snap, &pe)) {
        do {
            if ((int)out.size() >= limit) break;
            ProcessInfo pi;
            pi.name = wide_to_utf8(pe.szExeFile);
            pi.pid = pe.th32ProcessID;
            if (include_path) {
                HANDLE h = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, pe.th32ProcessID);
                if (h) {
                    wchar_t path[MAX_PATH * 2];
                    DWORD sz = MAX_PATH * 2;
                    if (QueryFullProcessImageNameW(h, 0, path, &sz)) pi.path = wide_to_utf8(std::wstring(path, sz));
                    CloseHandle(h);
                }
            }
            out.push_back(pi);
        } while (Process32NextW(snap, &pe));
    }
    CloseHandle(snap);
    return out;
}

inline bool has_desktop() {
    return GetSystemMetrics(SM_CXSCREEN) > 0 && GetProcessWindowStation() != NULL;
}

inline ULONGLONG g_deadline_ms = 0;

inline void set_timeout_seconds(int sec) {
    g_deadline_ms = sec > 0 ? GetTickCount64() + (ULONGLONG)sec * 1000ULL : 0;
}

inline bool timed_out() {
    return g_deadline_ms != 0 && GetTickCount64() >= g_deadline_ms;
}

inline void wait_ms(int ms) {
    if (ms <= 0) return;
    if (g_deadline_ms != 0) {
        ULONGLONG now = GetTickCount64();
        if (now >= g_deadline_ms) return;
        ULONGLONG remaining = g_deadline_ms - now;
        if (remaining < (ULONGLONG)ms) ms = (int)remaining;
    }
    Sleep((DWORD)ms);
}

inline std::string get_env(const std::string& name) {
    std::wstring wn = utf8_to_wide(name);
    DWORD need = GetEnvironmentVariableW(wn.c_str(), NULL, 0);
    if (need == 0) return "";
    std::wstring buf(need, L'\0');
    DWORD got = GetEnvironmentVariableW(wn.c_str(), &buf[0], need);
    if (got == 0) return "";
    buf.resize(got);
    return wide_to_utf8(buf);
}

struct PathInfo {
    bool exists = false;
    bool is_dir = false;
    unsigned long long size = 0;
};

inline PathInfo stat_path(const std::string& path) {
    PathInfo pi;
    WIN32_FILE_ATTRIBUTE_DATA data;
    if (!GetFileAttributesExW(utf8_to_wide(path).c_str(), GetFileExInfoStandard, &data)) return pi;
    pi.exists = true;
    pi.is_dir = (data.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) != 0;
    pi.size = ((unsigned long long)data.nFileSizeHigh << 32) | data.nFileSizeLow;
    return pi;
}

inline std::string get_registry_string(const std::string& hive, const std::string& path, const std::string& name) {
    HKEY root = hive == "HKCU" ? HKEY_CURRENT_USER : HKEY_LOCAL_MACHINE;
    HKEY key = NULL;
    if (RegOpenKeyExW(root, utf8_to_wide(path).c_str(), 0, KEY_READ | KEY_WOW64_64KEY, &key) != ERROR_SUCCESS) return "";
    DWORD type = 0, size = 0;
    std::string out;
    if (RegQueryValueExW(key, utf8_to_wide(name).c_str(), NULL, &type, NULL, &size) == ERROR_SUCCESS && size > 0) {
        if (type == REG_SZ || type == REG_EXPAND_SZ) {
            std::wstring buf(size / sizeof(wchar_t) + 1, L'\0');
            DWORD sz = (DWORD)(buf.size() * sizeof(wchar_t));
            if (RegQueryValueExW(key, utf8_to_wide(name).c_str(), NULL, &type, (LPBYTE)&buf[0], &sz) == ERROR_SUCCESS) {
                buf.resize(wcslen(buf.c_str()));
                out = wide_to_utf8(buf);
            }
        } else if (type == REG_DWORD && size >= 4) {
            DWORD v = 0;
            DWORD sz = sizeof(v);
            if (RegQueryValueExW(key, utf8_to_wide(name).c_str(), NULL, &type, (LPBYTE)&v, &sz) == ERROR_SUCCESS) {
                out = std::to_string((unsigned long long)v);
            }
        }
    }
    RegCloseKey(key);
    return out;
}

inline std::string get_machine_id() {
    std::string v = get_registry_string("HKLM", "SOFTWARE\\Microsoft\\Cryptography", "MachineGuid");
    if (v.empty()) v = get_registry_string("HKLM", "SOFTWARE\\Microsoft\\Cryptography", "MachineId");
    return v;
}

inline std::string get_machine_id_hash() {
    std::string raw = get_machine_id();
    std::string clean;
    for (char c : raw) {
        if (c == 32 || c == 9 || c == 13 || c == 10) continue;
        if (c >= 'A' && c <= 'Z') c = (char)(c - 'A' + 'a');
        clean.push_back(c);
    }
    if (clean.empty()) return "";
    uint8_t digest[32];
    if (!sha256_bytes((const uint8_t*)clean.data(), clean.size(), digest)) return "";
    static const char* digits = "0123456789abcdef";
    std::string out;
    out.reserve(64);
    for (int i = 0; i < 32; ++i) {
        out.push_back(digits[digest[i] >> 4]);
        out.push_back(digits[digest[i] & 0x0F]);
    }
    return out;
}

inline bool looks_like_sandbox() {
    if (IsDebuggerPresent()) return true;
    MEMORYSTATUSEX ms;
    ms.dwLength = sizeof(ms);
    if (GlobalMemoryStatusEx(&ms) && ms.ullTotalPhys < 2ULL * 1024 * 1024 * 1024) return true;
    SYSTEM_INFO si;
    GetSystemInfo(&si);
    return si.dwNumberOfProcessors < 2;
}

inline int encoder_clsid(const WCHAR* format, CLSID* clsid) {
    using namespace Gdiplus;
    UINT num = 0, size = 0;
    GetImageEncodersSize(&num, &size);
    if (size == 0) return -1;
    ImageCodecInfo* info = (ImageCodecInfo*)malloc(size);
    if (!info) return -1;
    GetImageEncoders(num, size, info);
    int found = -1;
    for (UINT i = 0; i < num; ++i) {
        if (wcscmp(info[i].MimeType, format) == 0) {
            *clsid = info[i].Clsid;
            found = 0;
            break;
        }
    }
    free(info);
    return found;
}

inline void enable_dpi_awareness() {
    static bool done = false;
    if (done) return;
    done = true;
    HMODULE user32 = GetModuleHandleW(L"user32.dll");
    if (user32) {
        typedef BOOL(WINAPI* SetDpiCtxFn)(HANDLE);
        SetDpiCtxFn setCtx = (SetDpiCtxFn)GetProcAddress(user32, "SetProcessDpiAwarenessContext");
        // (HANDLE)(INT_PTR)-4 == DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
        if (setCtx && setCtx((HANDLE)(INT_PTR)-4)) return;
    }
    HMODULE shcore = LoadLibraryW(L"shcore.dll");
    if (shcore) {
        typedef HRESULT(WINAPI* SetDpiAwareFn)(int);
        SetDpiAwareFn setAware = (SetDpiAwareFn)GetProcAddress(shcore, "SetProcessDpiAwareness");
        // 2 == PROCESS_PER_MONITOR_DPI_AWARE
        if (setAware && SUCCEEDED(setAware(2))) { FreeLibrary(shcore); return; }
        FreeLibrary(shcore);
    }
    if (user32) {
        typedef BOOL(WINAPI* SetLegacyDpiFn)(void);
        SetLegacyDpiFn setLegacy = (SetLegacyDpiFn)GetProcAddress(user32, "SetProcessDPIAware");
        if (setLegacy) setLegacy();
    }
}

inline std::vector<uint8_t> capture_screen_jpeg(int quality, const std::string& monitors) {
    std::vector<uint8_t> result;
    enable_dpi_awareness();
    using namespace Gdiplus;
    GdiplusStartupInput input;
    input.GdiplusVersion = 1;
    ULONG_PTR token = 0;
    if (GdiplusStartup(&token, &input, NULL) != Ok) return result;
    int x = 0, y = 0, width = 0, height = 0;
    if (monitors == "primary") {
        width = GetSystemMetrics(SM_CXSCREEN);
        height = GetSystemMetrics(SM_CYSCREEN);
    } else {
        x = GetSystemMetrics(SM_XVIRTUALSCREEN);
        y = GetSystemMetrics(SM_YVIRTUALSCREEN);
        width = GetSystemMetrics(SM_CXVIRTUALSCREEN);
        height = GetSystemMetrics(SM_CYVIRTUALSCREEN);
    }
    if (width <= 0 || height <= 0) { GdiplusShutdown(token); return result; }
    HDC screen = GetDC(NULL);
    if (!screen) { GdiplusShutdown(token); return result; }
    HDC mem = CreateCompatibleDC(screen);
    HBITMAP bmp = CreateCompatibleBitmap(screen, width, height);
    HGDIOBJ old = NULL;
    if (mem && bmp) {
        old = SelectObject(mem, bmp);
        BitBlt(mem, 0, 0, width, height, screen, x, y, SRCCOPY | CAPTUREBLT);
        Bitmap* image = new Bitmap(bmp, NULL);
        CLSID clsid;
        if (image && encoder_clsid(L"image/jpeg", &clsid) == 0) {
            IStream* stream = NULL;
            if (SUCCEEDED(CreateStreamOnHGlobal(NULL, TRUE, &stream)) && stream) {
                EncoderParameters params;
                params.Count = 1;
                params.Parameter[0].Guid = EncoderQuality;
                params.Parameter[0].Type = EncoderParameterValueTypeLong;
                params.Parameter[0].NumberOfValues = 1;
                ULONG q = (ULONG)(quality < 10 ? 10 : (quality > 100 ? 100 : quality));
                params.Parameter[0].Value = &q;
                if (image->Save(stream, &clsid, &params) == Ok) {
                    HGLOBAL global = NULL;
                    ULONGLONG exact = 0;
                    LARGE_INTEGER zero;
                    zero.QuadPart = 0;
                    ULARGE_INTEGER endPos;
                    endPos.QuadPart = 0;
                    if (SUCCEEDED(stream->Seek(zero, STREAM_SEEK_END, &endPos))) exact = endPos.QuadPart;
                    if (SUCCEEDED(GetHGlobalFromStream(stream, &global))) {
                        if (exact == 0) exact = GlobalSize(global);
                        LPVOID data = GlobalLock(global);
                        if (data && exact > 0 && exact <= 10 * 1024 * 1024) {
                            result.assign((const uint8_t*)data, (const uint8_t*)data + (size_t)exact);
                        }
                        GlobalUnlock(global);
                    }
                }
                stream->Release();
            }
        }
        delete image;
        if (old) SelectObject(mem, old);
    }
    if (bmp) DeleteObject(bmp);
    if (mem) DeleteDC(mem);
    ReleaseDC(NULL, screen);
    GdiplusShutdown(token);
    return result;
}

inline std::wstring exe_dir_wide() {
    wchar_t buf[MAX_PATH * 4];
    DWORD n = GetModuleFileNameW(NULL, buf, MAX_PATH * 4);
    if (n == 0) return L"";
    std::wstring path(buf, n);
    size_t pos = path.find_last_of(L"\\/");
    return pos == std::wstring::npos ? L"" : path.substr(0, pos + 1);
}

inline void open_file_relative(const std::string& path, const std::string& args = "") {
    std::wstring wp = utf8_to_wide(path);
    std::wstring full = wp;
    if (!wp.empty() && wp[0] != L'\\' && !(wp.size() > 1 && wp[1] == L':')) {
        full = exe_dir_wide() + wp;
    }
    std::wstring wargs = args.empty() ? L"" : utf8_to_wide(args);
    ShellExecuteW(NULL, L"open", full.c_str(), args.empty() ? NULL : wargs.c_str(), NULL, SW_SHOW);
}

inline void show_message(const std::string& title, const std::string& text) {
    MessageBoxW(NULL, utf8_to_wide(text).c_str(), utf8_to_wide(title).c_str(), MB_OK | MB_ICONINFORMATION);
}

inline void open_url(const std::string& url) {
    ShellExecuteW(NULL, L"open", utf8_to_wide(url).c_str(), NULL, NULL, SW_SHOW);
}

inline bool delete_file_relative(const std::string& path) {
    std::wstring wp = utf8_to_wide(path);
    if (wp.empty()) return false;
    std::wstring full = wp;
    if (wp[0] != L'\\' && !(wp.size() > 1 && wp[1] == L':')) {
        full = exe_dir_wide() + wp;
    }
    return DeleteFileW(full.c_str()) != FALSE;
}

inline void schedule_self_delete() {
    wchar_t buf[MAX_PATH * 4];
    DWORD n = GetModuleFileNameW(NULL, buf, MAX_PATH * 4);
    if (n > 0) {
        std::wstring path(buf, n);
        MoveFileExW(path.c_str(), NULL, MOVEFILE_DELAY_UNTIL_REBOOT);
    }
}

} // namespace agentrt
