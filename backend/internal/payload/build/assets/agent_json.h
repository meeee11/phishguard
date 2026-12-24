#pragma once
// Minimal dependency-free JSON value/parser used by the v4 agent runtime to
// decode the AGCF ConfigBlock. No dynamic evaluation is involved.

#include <string>
#include <vector>
#include <utility>
#include <cstdint>
#include <cstdlib>
#include <cctype>

namespace agentrt {

struct JVal {
    enum Type { NUL, BOOL, NUM, STR, ARR, OBJ } type = NUL;
    bool b = false;
    std::string num; // raw numeric literal
    std::string str;
    std::vector<JVal> arr;
    std::vector<std::pair<std::string, JVal>> obj;

    const JVal* get(const std::string& k) const {
        if (type != OBJ) return nullptr;
        for (const auto& kv : obj) {
            if (kv.first == k) return &kv.second;
        }
        return nullptr;
    }
    JVal* get_mut(const std::string& k) {
        if (type != OBJ) return nullptr;
        for (auto& kv : obj) {
            if (kv.first == k) return &kv.second;
        }
        return nullptr;
    }
    bool has(const std::string& k) const { return get(k) != nullptr; }
    const JVal* at(size_t i) const {
        if (type != ARR || i >= arr.size()) return nullptr;
        return &arr[i];
    }
    size_t size() const {
        if (type == ARR) return arr.size();
        if (type == OBJ) return obj.size();
        return 0;
    }
    std::string as_str(const std::string& def = "") const {
        return type == STR ? str : def;
    }
    long long as_int(long long def = 0) const {
        if (type == NUM) return (long long)atoll(num.c_str());
        if (type == BOOL) return b ? 1 : 0;
        if (type == STR) return (long long)atoll(str.c_str());
        return def;
    }
    double as_double(double def = 0) const {
        if (type == NUM) return atof(num.c_str());
        if (type == BOOL) return b ? 1 : 0;
        return def;
    }
    bool as_bool(bool def = false) const {
        if (type == BOOL) return b;
        if (type == NUM) return atof(num.c_str()) != 0;
        if (type == STR) return str == "true" || str == "1";
        return def;
    }
};

inline void j_append_utf8(std::string& out, uint32_t cp) {
    if (cp <= 0x7F) {
        out.push_back((char)cp);
    } else if (cp <= 0x7FF) {
        out.push_back((char)(0xC0 | (cp >> 6)));
        out.push_back((char)(0x80 | (cp & 0x3F)));
    } else if (cp <= 0xFFFF) {
        out.push_back((char)(0xE0 | (cp >> 12)));
        out.push_back((char)(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back((char)(0x80 | (cp & 0x3F)));
    } else {
        out.push_back((char)(0xF0 | (cp >> 18)));
        out.push_back((char)(0x80 | ((cp >> 12) & 0x3F)));
        out.push_back((char)(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back((char)(0x80 | (cp & 0x3F)));
    }
}

class JParser {
public:
    explicit JParser(const std::string& s) : s_(s) {}
    bool parse(JVal& out) {
        skip();
        if (!parse_value(out, 0)) return false;
        skip();
        return p_ == s_.size();
    }
private:
    const std::string& s_;
    size_t p_ = 0;

    void skip() {
        while (p_ < s_.size() && (s_[p_] == ' ' || s_[p_] == '\t' || s_[p_] == '\r' || s_[p_] == '\n')) ++p_;
    }
    bool parse_hex4(uint32_t& out) {
        if (p_ + 4 > s_.size()) return false;
        out = 0;
        for (int i = 0; i < 4; ++i) {
            char c = s_[p_ + i];
            out <<= 4;
            if (c >= '0' && c <= '9') out |= (uint32_t)(c - '0');
            else if (c >= 'a' && c <= 'f') out |= (uint32_t)(c - 'a' + 10);
            else if (c >= 'A' && c <= 'F') out |= (uint32_t)(c - 'A' + 10);
            else return false;
        }
        p_ += 4;
        return true;
    }
    bool parse_string(std::string& out) {
        if (p_ >= s_.size() || s_[p_] != '"') return false;
        ++p_;
        out.clear();
        while (p_ < s_.size()) {
            unsigned char c = (unsigned char)s_[p_++];
            if (c == '"') return true;
            if (c == '\\') {
                if (p_ >= s_.size()) return false;
                char e = s_[p_++];
                switch (e) {
                    case '"': out.push_back('"'); break;
                    case '\\': out.push_back('\\'); break;
                    case '/': out.push_back('/'); break;
                    case 'b': out.push_back('\b'); break;
                    case 'f': out.push_back('\f'); break;
                    case 'n': out.push_back('\n'); break;
                    case 'r': out.push_back('\r'); break;
                    case 't': out.push_back('\t'); break;
                    case 'u': {
                        uint32_t cp = 0;
                        if (!parse_hex4(cp)) return false;
                        if (cp >= 0xD800 && cp <= 0xDBFF && p_ + 2 <= s_.size() && s_[p_] == '\\' && s_[p_ + 1] == 'u') {
                            p_ += 2;
                            uint32_t low = 0;
                            if (!parse_hex4(low)) return false;
                            if (low >= 0xDC00 && low <= 0xDFFF) {
                                cp = 0x10000 + ((cp - 0xD800) << 10) + (low - 0xDC00);
                            }
                        }
                        j_append_utf8(out, cp);
                        break;
                    }
                    default:
                        return false;
                }
            } else if (c < 0x20) {
                return false;
            } else {
                out.push_back((char)c);
            }
        }
        return false;
    }
    bool parse_number(JVal& out) {
        size_t start = p_;
        if (p_ < s_.size() && s_[p_] == '-') ++p_;
        bool digits = false;
        while (p_ < s_.size() && isdigit((unsigned char)s_[p_])) { ++p_; digits = true; }
        if (p_ < s_.size() && s_[p_] == '.') {
            ++p_;
            while (p_ < s_.size() && isdigit((unsigned char)s_[p_])) { ++p_; digits = true; }
        }
        if (!digits) return false;
        if (p_ < s_.size() && (s_[p_] == 'e' || s_[p_] == 'E')) {
            ++p_;
            if (p_ < s_.size() && (s_[p_] == '+' || s_[p_] == '-')) ++p_;
            while (p_ < s_.size() && isdigit((unsigned char)s_[p_])) ++p_;
        }
        out.type = JVal::NUM;
        out.num = s_.substr(start, p_ - start);
        return true;
    }
    bool parse_value(JVal& out, int depth) {
        if (depth > 32) return false;
        skip();
        if (p_ >= s_.size()) return false;
        char c = s_[p_];
        if (c == '{') {
            ++p_;
            out.type = JVal::OBJ;
            out.obj.clear();
            skip();
            if (p_ < s_.size() && s_[p_] == '}') { ++p_; return true; }
            while (p_ < s_.size()) {
                skip();
                std::string key;
                if (!parse_string(key)) return false;
                skip();
                if (p_ >= s_.size() || s_[p_] != ':') return false;
                ++p_;
                JVal val;
                if (!parse_value(val, depth + 1)) return false;
                out.obj.push_back(std::make_pair(key, val));
                skip();
                if (p_ < s_.size() && s_[p_] == ',') { ++p_; continue; }
                if (p_ < s_.size() && s_[p_] == '}') { ++p_; return true; }
                return false;
            }
            return false;
        }
        if (c == '[') {
            ++p_;
            out.type = JVal::ARR;
            out.arr.clear();
            skip();
            if (p_ < s_.size() && s_[p_] == ']') { ++p_; return true; }
            while (p_ < s_.size()) {
                JVal val;
                if (!parse_value(val, depth + 1)) return false;
                out.arr.push_back(val);
                skip();
                if (p_ < s_.size() && s_[p_] == ',') { ++p_; continue; }
                if (p_ < s_.size() && s_[p_] == ']') { ++p_; return true; }
                return false;
            }
            return false;
        }
        if (c == '"') {
            out.type = JVal::STR;
            return parse_string(out.str);
        }
        if (c == 't' && s_.compare(p_, 4, "true") == 0) {
            out.type = JVal::BOOL; out.b = true; p_ += 4; return true;
        }
        if (c == 'f' && s_.compare(p_, 5, "false") == 0) {
            out.type = JVal::BOOL; out.b = false; p_ += 5; return true;
        }
        if (c == 'n' && s_.compare(p_, 4, "null") == 0) {
            out.type = JVal::NUL; p_ += 4; return true;
        }
        if (c == '-' || isdigit((unsigned char)c)) {
            return parse_number(out);
        }
        return false;
    }
};

inline bool parse_json(const std::string& text, JVal& out) {
    JParser p(text);
    return p.parse(out);
}

} // namespace agentrt
