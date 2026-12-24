#pragma once
// v4 protocol cryptography and encoding helpers: ECDH P-256, HKDF-SHA256,
// AES-256-GCM, base64url, hex, CRC32.

#include <winsock2.h>
#include <windows.h>
#include <bcrypt.h>
#include <vector>
#include <string>
#include <cstring>
#include <cstdint>

namespace agentrt {

inline bool rand_bytes(void* buf, unsigned long len) {
    if (!buf || len == 0) return true;
    return BCryptGenRandom(NULL, (PUCHAR)buf, len, BCRYPT_USE_SYSTEM_PREFERRED_RNG) >= 0;
}

inline std::string random_hex(size_t bytes) {
    static const char* digits = "0123456789abcdef";
    std::vector<unsigned char> buf(bytes);
    if (bytes > 0 && !rand_bytes(buf.data(), (unsigned long)bytes)) buf.assign(bytes, 0);
    std::string out;
    out.reserve(bytes * 2);
    for (size_t i = 0; i < bytes; ++i) {
        out.push_back(digits[buf[i] >> 4]);
        out.push_back(digits[buf[i] & 0x0F]);
    }
    return out;
}

inline int hex_nibble(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

inline bool hex_decode(const std::string& in, std::vector<uint8_t>& out) {
    if (in.size() % 2 != 0) return false;
    out.clear();
    out.reserve(in.size() / 2);
    for (size_t i = 0; i < in.size(); i += 2) {
        int hi = hex_nibble(in[i]), lo = hex_nibble(in[i + 1]);
        if (hi < 0 || lo < 0) return false;
        out.push_back((uint8_t)((hi << 4) | lo));
    }
    return true;
}

inline std::string base64url_encode(const uint8_t* data, size_t len) {
    static const char* tbl = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
    std::string out;
    out.reserve(((len + 2) / 3) * 4);
    size_t i = 0;
    while (i + 3 <= len) {
        uint32_t v = ((uint32_t)data[i] << 16) | ((uint32_t)data[i + 1] << 8) | data[i + 2];
        out.push_back(tbl[(v >> 18) & 63]);
        out.push_back(tbl[(v >> 12) & 63]);
        out.push_back(tbl[(v >> 6) & 63]);
        out.push_back(tbl[v & 63]);
        i += 3;
    }
    if (i + 1 == len) {
        uint32_t v = (uint32_t)data[i] << 16;
        out.push_back(tbl[(v >> 18) & 63]);
        out.push_back(tbl[(v >> 12) & 63]);
    } else if (i + 2 == len) {
        uint32_t v = ((uint32_t)data[i] << 16) | ((uint32_t)data[i + 1] << 8);
        out.push_back(tbl[(v >> 18) & 63]);
        out.push_back(tbl[(v >> 12) & 63]);
        out.push_back(tbl[(v >> 6) & 63]);
    }
    return out;
}

inline int b64_val(char c) {
    if (c >= 'A' && c <= 'Z') return c - 'A';
    if (c >= 'a' && c <= 'z') return c - 'a' + 26;
    if (c >= '0' && c <= '9') return c - '0' + 52;
    if (c == '+' || c == '-') return 62;
    if (c == '/' || c == '_') return 63;
    return -1;
}

inline bool base64_decode_any(const std::string& in, std::vector<uint8_t>& out) {
    out.clear();
    uint32_t acc = 0;
    int bits = 0;
    for (char c : in) {
        if (c == '=' || c == '\r' || c == '\n' || c == ' ' || c == '\t') continue;
        int v = b64_val(c);
        if (v < 0) return false;
        acc = (acc << 6) | (uint32_t)v;
        bits += 6;
        if (bits >= 8) {
            bits -= 8;
            out.push_back((uint8_t)((acc >> bits) & 0xFF));
        }
    }
    return true;
}

inline uint32_t crc32_ieee(const uint8_t* data, size_t len) {
    uint32_t crc = 0xFFFFFFFFu;
    for (size_t i = 0; i < len; ++i) {
        crc ^= data[i];
        for (int j = 0; j < 8; ++j) {
            crc = (crc >> 1) ^ (0xEDB88320u & (uint32_t)(-(int32_t)(crc & 1)));
        }
    }
    return ~crc;
}

inline void append_u16_be(std::string& s, uint16_t v) {
    s.push_back((char)((v >> 8) & 0xFF));
    s.push_back((char)(v & 0xFF));
}
inline void append_u32_be(std::string& s, uint32_t v) {
    s.push_back((char)((v >> 24) & 0xFF));
    s.push_back((char)((v >> 16) & 0xFF));
    s.push_back((char)((v >> 8) & 0xFF));
    s.push_back((char)(v & 0xFF));
}

inline bool sha256_bytes(const uint8_t* data, size_t len, uint8_t out[32]) {
    BCRYPT_ALG_HANDLE hAlg = NULL;
    if (BCryptOpenAlgorithmProvider(&hAlg, BCRYPT_SHA256_ALGORITHM, NULL, 0) < 0) return false;
    DWORD objLen = 0, cb = 0;
    if (BCryptGetProperty(hAlg, BCRYPT_OBJECT_LENGTH, (PUCHAR)&objLen, sizeof(objLen), &cb, 0) < 0) {
        BCryptCloseAlgorithmProvider(hAlg, 0);
        return false;
    }
    std::vector<uint8_t> obj(objLen);
    BCRYPT_HASH_HANDLE hHash = NULL;
    NTSTATUS st = BCryptCreateHash(hAlg, &hHash, obj.data(), objLen, NULL, 0, 0);
    if (st >= 0) st = BCryptHashData(hHash, (PUCHAR)data, (ULONG)len, 0);
    if (st >= 0) st = BCryptFinishHash(hHash, out, 32, 0);
    if (hHash) BCryptDestroyHash(hHash);
    BCryptCloseAlgorithmProvider(hAlg, 0);
    return st >= 0;
}

inline bool hmac_sha256(const uint8_t* key, size_t keyLen, const uint8_t* data, size_t dataLen, uint8_t out[32]) {
    BCRYPT_ALG_HANDLE hAlg = NULL;
    if (BCryptOpenAlgorithmProvider(&hAlg, BCRYPT_SHA256_ALGORITHM, NULL, BCRYPT_ALG_HANDLE_HMAC_FLAG) < 0) return false;
    DWORD objLen = 0, cb = 0;
    if (BCryptGetProperty(hAlg, BCRYPT_OBJECT_LENGTH, (PUCHAR)&objLen, sizeof(objLen), &cb, 0) < 0) {
        BCryptCloseAlgorithmProvider(hAlg, 0);
        return false;
    }
    std::vector<uint8_t> obj(objLen);
    BCRYPT_HASH_HANDLE hHash = NULL;
    NTSTATUS st = BCryptCreateHash(hAlg, &hHash, obj.data(), objLen, (PUCHAR)key, (ULONG)keyLen, 0);
    if (st >= 0) st = BCryptHashData(hHash, (PUCHAR)data, (ULONG)dataLen, 0);
    if (st >= 0) st = BCryptFinishHash(hHash, out, 32, 0);
    if (hHash) BCryptDestroyHash(hHash);
    BCryptCloseAlgorithmProvider(hAlg, 0);
    return st >= 0;
}

inline bool hkdf_sha256(const uint8_t* ikm, size_t ikmLen, const uint8_t* salt, size_t saltLen,
                        const uint8_t* info, size_t infoLen, uint8_t out[32]) {
    uint8_t zeroSalt[32] = {0};
    const uint8_t* s = (salt && saltLen) ? salt : zeroSalt;
    size_t slen = (salt && saltLen) ? saltLen : 32;
    uint8_t prk[32];
    if (!hmac_sha256(s, slen, ikm, ikmLen, prk)) return false;
    std::vector<uint8_t> msg;
    msg.reserve(infoLen + 1);
    if (info && infoLen) msg.insert(msg.end(), info, info + infoLen);
    msg.push_back(0x01);
    return hmac_sha256(prk, 32, msg.data(), msg.size(), out);
}

inline bool ec_key_blob_from_uncompressed(const uint8_t pub[65], std::vector<uint8_t>& blob) {
    if (pub[0] != 0x04) return false;
    blob.assign(8 + 64, 0);
    uint32_t magic = BCRYPT_ECDH_PUBLIC_P256_MAGIC;
    uint32_t cbKey = 32;
    memcpy(blob.data(), &magic, 4);
    memcpy(blob.data() + 4, &cbKey, 4);
    memcpy(blob.data() + 8, pub + 1, 64);
    return true;
}

// ecdh_p256_shared_private reproduces the shared secret for a fixed client
// private scalar and uncompressed ephemeral public point.
inline bool ecdh_p256_shared_private(const uint8_t serverPub[65], const uint8_t ephPriv[32],
                                     const uint8_t ephPub[65], uint8_t shared[32]) {
    if (!serverPub || !ephPriv || !ephPub || serverPub[0] != 0x04 || ephPub[0] != 0x04) return false;
    BCRYPT_ALG_HANDLE hAlg = NULL;
    if (BCryptOpenAlgorithmProvider(&hAlg, BCRYPT_ECDH_P256_ALGORITHM, NULL, 0) < 0) return false;
    BCRYPT_KEY_HANDLE hEph = NULL, hServer = NULL;
    BCRYPT_SECRET_HANDLE hSecret = NULL;
    bool ok = false;
    do {
        std::vector<uint8_t> privBlob(8 + 96, 0);
        uint32_t magic = BCRYPT_ECDH_PRIVATE_P256_MAGIC;
        uint32_t cbKey = 32;
        memcpy(privBlob.data(), &magic, 4);
        memcpy(privBlob.data() + 4, &cbKey, 4);
        memcpy(privBlob.data() + 8, ephPub + 1, 64);
        memcpy(privBlob.data() + 72, ephPriv, 32);
        if (BCryptImportKeyPair(hAlg, NULL, BCRYPT_ECCPRIVATE_BLOB, &hEph, privBlob.data(), (ULONG)privBlob.size(), 0) < 0) {
            std::vector<uint8_t> reversed(ephPriv, ephPriv + 32);
            for (int i = 0; i < 16; ++i) {
                uint8_t t = reversed[i];
                reversed[i] = reversed[31 - i];
                reversed[31 - i] = t;
            }
            memcpy(privBlob.data() + 72, reversed.data(), 32);
            if (BCryptImportKeyPair(hAlg, NULL, BCRYPT_ECCPRIVATE_BLOB, &hEph, privBlob.data(), (ULONG)privBlob.size(), 0) < 0) break;
        }
        std::vector<uint8_t> srvBlob;
        if (!ec_key_blob_from_uncompressed(serverPub, srvBlob)) break;
        if (BCryptImportKeyPair(hAlg, NULL, BCRYPT_ECCPUBLIC_BLOB, &hServer, srvBlob.data(), (ULONG)srvBlob.size(), 0) < 0) break;
        if (BCryptSecretAgreement(hEph, hServer, &hSecret, 0) < 0) break;
        ULONG cbSecret = 0;
        if (BCryptDeriveKey(hSecret, L"TRUNCATE", NULL, shared, 32, &cbSecret, 0) < 0 || cbSecret != 32) break;
        for (int i = 0; i < 16; ++i) {
            uint8_t t = shared[i];
            shared[i] = shared[31 - i];
            shared[31 - i] = t;
        }
        ok = true;
    } while (false);
    if (hSecret) BCryptDestroySecret(hSecret);
    if (hEph) BCryptDestroyKey(hEph);
    if (hServer) BCryptDestroyKey(hServer);
    BCryptCloseAlgorithmProvider(hAlg, 0);
    return ok;
}

// ecdh_p256_shared generates an ephemeral P-256 keypair, returns its
// uncompressed public point and the shared secret (big-endian X, matching
// Go crypto/ecdh).
inline bool ecdh_p256_shared(const uint8_t serverPub[65], uint8_t ephPub[65], uint8_t shared[32]) {
    BCRYPT_ALG_HANDLE hAlg = NULL;
    if (BCryptOpenAlgorithmProvider(&hAlg, BCRYPT_ECDH_P256_ALGORITHM, NULL, 0) < 0) return false;
    BCRYPT_KEY_HANDLE hEph = NULL, hServer = NULL;
    BCRYPT_SECRET_HANDLE hSecret = NULL;
    bool ok = false;
    do {
        if (BCryptGenerateKeyPair(hAlg, &hEph, 256, 0) < 0) break;
        if (BCryptFinalizeKeyPair(hEph, 0) < 0) break;
        ULONG pubLen = 0;
        if (BCryptExportKey(hEph, NULL, BCRYPT_ECCPUBLIC_BLOB, NULL, 0, &pubLen, 0) < 0) break;
        std::vector<uint8_t> pubBlob(pubLen);
        if (BCryptExportKey(hEph, NULL, BCRYPT_ECCPUBLIC_BLOB, pubBlob.data(), pubLen, &pubLen, 0) < 0) break;
        if (pubLen < 72) break;
        ephPub[0] = 0x04;
        memcpy(ephPub + 1, pubBlob.data() + 8, 64);
        std::vector<uint8_t> srvBlob;
        if (!ec_key_blob_from_uncompressed(serverPub, srvBlob)) break;
        if (BCryptImportKeyPair(hAlg, NULL, BCRYPT_ECCPUBLIC_BLOB, &hServer, srvBlob.data(), (ULONG)srvBlob.size(), 0) < 0) break;
        if (BCryptSecretAgreement(hEph, hServer, &hSecret, 0) < 0) break;
        ULONG cbSecret = 0;
        if (BCryptDeriveKey(hSecret, L"TRUNCATE", NULL, shared, 32, &cbSecret, 0) < 0 || cbSecret != 32) break;
        // CNG returns the raw secret little-endian; normalize to big-endian (Go crypto/ecdh).
        for (int i = 0; i < 16; ++i) {
            uint8_t t = shared[i];
            shared[i] = shared[31 - i];
            shared[31 - i] = t;
        }
        ok = true;
    } while (false);
    if (hSecret) BCryptDestroySecret(hSecret);
    if (hEph) BCryptDestroyKey(hEph);
    if (hServer) BCryptDestroyKey(hServer);
    BCryptCloseAlgorithmProvider(hAlg, 0);
    return ok;
}

inline bool aes_gcm_encrypt(const uint8_t key[32], const uint8_t nonce[12],
                            const uint8_t* plaintext, size_t len,
                            const uint8_t* aad, size_t aadLen,
                            std::vector<uint8_t>& outCT, uint8_t tag[16]) {
    outCT.clear();
    memset(tag, 0, 16);
    BCRYPT_ALG_HANDLE hAlg = NULL;
    if (BCryptOpenAlgorithmProvider(&hAlg, BCRYPT_AES_ALGORITHM, NULL, 0) < 0) return false;
    if (BCryptSetProperty(hAlg, BCRYPT_CHAINING_MODE, (PUCHAR)BCRYPT_CHAIN_MODE_GCM,
                          (ULONG)sizeof(BCRYPT_CHAIN_MODE_GCM), 0) < 0) {
        BCryptCloseAlgorithmProvider(hAlg, 0);
        return false;
    }
    BCRYPT_KEY_HANDLE hKey = NULL;
    if (BCryptGenerateSymmetricKey(hAlg, &hKey, NULL, 0, (PUCHAR)key, 32, 0) < 0) {
        BCryptCloseAlgorithmProvider(hAlg, 0);
        return false;
    }
    BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO ai;
    ZeroMemory(&ai, sizeof(ai));
    ai.cbSize = sizeof(ai);
    ai.dwInfoVersion = BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO_VERSION;
    ai.pbNonce = (PUCHAR)nonce;
    ai.cbNonce = 12;
    ai.pbTag = tag;
    ai.cbTag = 16;
    uint8_t zeroAad = 0;
    ai.pbAuthData = aad && aadLen ? (PUCHAR)aad : &zeroAad;
    ai.cbAuthData = (ULONG)aadLen;
    std::vector<uint8_t> ct(len > 0 ? len : 1);
    ULONG cbCipher = 0;
    NTSTATUS st = BCryptEncrypt(hKey, (PUCHAR)(len ? plaintext : &zeroAad), (ULONG)len, &ai, NULL, 0,
                                ct.data(), (ULONG)len, &cbCipher, 0);
    BCryptDestroyKey(hKey);
    BCryptCloseAlgorithmProvider(hAlg, 0);
    if (st < 0) return false;
    outCT.assign(ct.begin(), ct.begin() + cbCipher);
    return true;
}

} // namespace agentrt
