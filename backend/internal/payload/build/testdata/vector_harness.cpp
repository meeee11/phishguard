// Shared-vector conformance harness for the Windows client runtime.
// Compiled with MinGW-w64 by TestCppClientSharedVectorConformance and run
// against the same JSON vectors that the Go implementation validates.

#include <fstream>
#include <iostream>
#include <map>
#include <sstream>
#include <string>
#include <vector>

#include "agent_runtime.h"
#include "agent_json.h"

using namespace agentrt;

// Test-only fixed-scalar ECDH P-256 helper (moved out of production agent_crypto.h).
static bool ecdh_p256_shared_private(const uint8_t serverPub[65], const uint8_t ephPriv[32],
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

static bool read_file(const std::string& path, std::string& out) {
    std::ifstream f(path, std::ios::binary);
    if (!f) return false;
    std::ostringstream ss;
    ss << f.rdbuf();
    out = ss.str();
    return true;
}

static bool hex_bytes(const std::string& hex, std::vector<uint8_t>& out) {
    return hex_decode(hex, out);
}

static std::string bytes_hex(const std::vector<uint8_t>& data) {
    static const char* d = "0123456789abcdef";
    std::string out;
    out.reserve(data.size() * 2);
    for (uint8_t b : data) {
        out.push_back(d[b >> 4]);
        out.push_back(d[b & 0x0F]);
    }
    return out;
}

static std::string bytes_str(const std::vector<uint8_t>& v) {
    return std::string((const char*)v.data(), v.size());
}

static int fail(const std::string& msg) {
    std::cerr << "FAIL: " << msg << std::endl;
    return 1;
}

static int check_envelopes(const std::string& path) {
    std::string text;
    if (!read_file(path, text)) return fail("cannot read " + path);
    JVal doc;
    if (!parse_json(text, doc) || doc.type != JVal::OBJ) return fail("vectors JSON parse failed");
    const JVal* arr = doc.get("vectors");
    if (!arr || arr->type != JVal::ARR || arr->arr.size() < 2) return fail("vectors array missing");
    for (const auto& v : arr->arr) {
        const JVal* namev = v.get("name");
        std::string name = namev ? namev->as_str() : "?";
        auto field = [&](const char* k) -> const std::string* {
            const JVal* j = v.get(k);
            return (j && j->type == JVal::STR) ? &j->str : nullptr;
        };
        const std::string* serverPubHex = field("server_pub_hex");
        const std::string* ephPrivHex = field("eph_priv_hex");
        const std::string* ephPubHex = field("eph_pub_hex");
        const std::string* saltHex = field("salt_hex");
        const std::string* nonceHex = field("nonce_hex");
        const std::string* plainHex = field("plaintext_hex");
        const std::string* sharedHex = field("shared_hex");
        const std::string* keyHex = field("session_key_hex");
        const std::string* headerHex = field("header_hex");
        const std::string* envHex = field("envelope_hex");
        if (!serverPubHex || !ephPrivHex || !ephPubHex || !saltHex || !nonceHex || !plainHex ||
            !sharedHex || !keyHex || !headerHex || !envHex) {
            return fail(name + ": missing vector field");
        }
        std::vector<uint8_t> serverPub, ephPriv, ephPub, salt, nonce, plain, wantShared, wantKey, wantHeader, wantEnv;
        if (!hex_bytes(*serverPubHex, serverPub) || serverPub.size() != 65) return fail(name + ": bad server_pub");
        if (!hex_bytes(*ephPrivHex, ephPriv) || ephPriv.size() != 32) return fail(name + ": bad eph_priv");
        if (!hex_bytes(*ephPubHex, ephPub) || ephPub.size() != 65) return fail(name + ": bad eph_pub");
        if (!hex_bytes(*saltHex, salt) || salt.size() != 16) return fail(name + ": bad salt");
        if (!hex_bytes(*nonceHex, nonce) || nonce.size() != 12) return fail(name + ": bad nonce");
        if (!hex_bytes(*plainHex, plain)) return fail(name + ": bad plaintext");
        if (!hex_bytes(*sharedHex, wantShared) || wantShared.size() != 32) return fail(name + ": bad shared");
        if (!hex_bytes(*keyHex, wantKey) || wantKey.size() != 32) return fail(name + ": bad session key");
        if (!hex_bytes(*headerHex, wantHeader)) return fail(name + ": bad header");
        if (!hex_bytes(*envHex, wantEnv)) return fail(name + ": bad envelope");

        // Validate exact envelope header layout.
        if (wantHeader.size() < 3 + 1 + 16 + 65 + 12 + 4) return fail(name + ": header too short");
        if (wantHeader[0] != 0x01 || wantHeader[1] != 0x01) return fail(name + ": bad magic/suite");
        size_t K = wantHeader[2];
        if (K < 1 || K > 64 || wantHeader.size() != 100 + K) return fail(name + ": bad key id length");
        std::string keyId((const char*)&wantHeader[3], K);
        if (keyId != "key-" + name) return fail(name + ": unexpected key_id " + keyId);
        size_t off = 3 + K;
        if (!std::equal(salt.begin(), salt.end(), wantHeader.begin() + off)) return fail(name + ": header salt mismatch");
        off += 16;
        if (!std::equal(ephPub.begin(), ephPub.end(), wantHeader.begin() + off)) return fail(name + ": header eph_pub mismatch");
        off += 65;
        if (!std::equal(nonce.begin(), nonce.end(), wantHeader.begin() + off)) return fail(name + ": header nonce mismatch");
        off += 12;
        uint32_t plainLen = ((uint32_t)wantHeader[off] << 24) | ((uint32_t)wantHeader[off + 1] << 16) |
                            ((uint32_t)wantHeader[off + 2] << 8) | wantHeader[off + 3];
        if (plainLen != plain.size()) return fail(name + ": header plain_len mismatch");
        // Ciphertext length must exactly fill the envelope after the header + tag.
        if (wantEnv.size() != wantHeader.size() + plain.size() + 16) return fail(name + ": envelope length mismatch");

        uint8_t shared[32];
        if (!ecdh_p256_shared_private(serverPub.data(), ephPriv.data(), ephPub.data(), shared)) {
            return fail(name + ": cng ecdh failed");
        }
        if (!std::equal(shared, shared + 32, wantShared.begin())) return fail(name + ": shared secret mismatch");

        std::vector<uint8_t> info;
        const std::string prefix = "pg-env-v1";
        info.insert(info.end(), prefix.begin(), prefix.end());
        info.insert(info.end(), wantHeader.begin(), wantHeader.end());
        uint8_t sessionKey[32];
        if (!hkdf_sha256(shared, 32, salt.data(), salt.size(), info.data(), info.size(), sessionKey)) {
            return fail(name + ": hkdf failed");
        }
        if (!std::equal(sessionKey, sessionKey + 32, wantKey.begin())) return fail(name + ": session key mismatch");

        std::vector<uint8_t> ct;
        uint8_t tag[16];
        if (!aes_gcm_encrypt(sessionKey, nonce.data(), plain.data(), plain.size(),
                             wantHeader.data(), wantHeader.size(), ct, tag)) {
            return fail(name + ": aes-gcm failed");
        }
        std::vector<uint8_t> rebuilt = wantHeader;
        rebuilt.insert(rebuilt.end(), ct.begin(), ct.end());
        rebuilt.insert(rebuilt.end(), tag, tag + 16);
        if (rebuilt != wantEnv) return fail(name + ": encrypted envelope mismatch");
    }
    return 0;
}

static int check_codecs(const std::string& path) {
    std::string text;
    if (!read_file(path, text)) return fail("cannot read " + path);
    JVal doc;
    if (!parse_json(text, doc) || doc.type != JVal::OBJ) return fail("vectors JSON parse failed");
    const JVal* arr = doc.get("codecs");
    if (!arr || arr->type != JVal::ARR || arr->arr.empty()) return fail("codecs array missing");
    for (const auto& cv : arr->arr) {
        const JVal* idv = cv.get("id");
        const JVal* ctv = cv.get("content_type");
        const JVal* envh = cv.get("envelope_hex");
        const JVal* bodyh = cv.get("body_hex");
        if (!idv || !ctv || !envh || !bodyh) return fail("codec vector field missing");
        std::string id = idv->as_str();
        std::vector<uint8_t> env, wantBody;
        if (!hex_bytes(envh->as_str(), env) || !hex_bytes(bodyh->as_str(), wantBody)) return fail(id + ": bad codec hex");
        config_store().transport.codec = id;
        std::string ct, body;
        if (!encode_transport(bytes_str(env), ct, body)) return fail(id + ": encode_transport failed");
        if (ct != ctv->as_str()) return fail(id + ": content type mismatch " + ct);
        if (bytes_str(wantBody) != body) return fail(id + ": encoded body mismatch");
    }
    return 0;
}

static int check_program(const std::string& path) {
    std::string text;
    if (!read_file(path, text)) return fail("cannot read " + path);
    JVal doc;
    if (!parse_json(text, doc) || doc.type != JVal::OBJ) return fail("config vectors JSON parse failed");
    const JVal* blockHex = doc.get("config_block_hex");
    const JVal* tlvHex = doc.get("payload_tlv_hex");
    const JVal* payloadLen = doc.get("payload_len");
    const JVal* crc = doc.get("crc32_ieee");
    const JVal* payload = doc.get("payload");
    if (!blockHex || !tlvHex || !payloadLen || !crc || !payload) return fail("config vector fields missing");

    std::vector<uint8_t> block, tlv;
    if (!hex_bytes(blockHex->as_str(), block) || !hex_bytes(tlvHex->as_str(), tlv)) return fail("bad config vector hex");
    if (block.size() < 16 || memcmp(block.data(), "AGCF", 4) != 0) return fail("bad AGCF magic");
    uint16_t ver = (uint16_t)((block[4] << 8) | block[5]);
    if (ver != 1) return fail("bad AGCF version");
    uint32_t len = ((uint32_t)block[8] << 24) | ((uint32_t)block[9] << 16) | ((uint32_t)block[10] << 8) | block[11];
    uint32_t wantCrc = ((uint32_t)block[12] << 24) | ((uint32_t)block[13] << 16) | ((uint32_t)block[14] << 8) | block[15];
    if (len != payloadLen->as_int(-1) || block.size() != 16 + (size_t)len) return fail("AGCF payload length mismatch");
    if (block.size() - 16 != tlv.size() || !std::equal(tlv.begin(), tlv.end(), block.begin() + 16)) {
        return fail("AGCF payload bytes != payload_tlv_hex");
    }
    if (crc32_ieee(block.data() + 16, len) != wantCrc) return fail("AGCF crc mismatch");
    if ((uint32_t)crc->as_int(-1) != wantCrc) return fail("vector crc field mismatch");

    ConfigPayload cfg;
    if (!parse_config_tlv(block.data() + 16, len, cfg)) {
        return fail("C++ parse_config_tlv failed");
    }
    const JVal* wantPID = payload->get("payload_id");
    if (!wantPID || cfg.payload_id != wantPID->as_str()) return fail("decoded payload_id mismatch");
    const JVal* wantLabel = payload->get("target_label");
    if (!wantLabel || cfg.target_label != wantLabel->as_str()) return fail("decoded target_label mismatch");
    const JVal* wantExp = payload->get("expires_at");
    if (!wantExp || cfg.expires_at != wantExp->as_int()) return fail("decoded expires_at mismatch");

    const JVal* wantEP = payload->get("endpoint");
    if (!wantEP || wantEP->type != JVal::OBJ) return fail("vector endpoint missing");
    if (!wantEP->get("host") || cfg.host != wantEP->get("host")->as_str()) return fail("decoded endpoint.host mismatch");
    if (!wantEP->get("port") || cfg.port != (int)wantEP->get("port")->as_int()) return fail("decoded endpoint.port mismatch");
    if (!wantEP->get("key_id") || cfg.key_id != wantEP->get("key_id")->as_str()) return fail("decoded endpoint.key_id mismatch");
    std::string gotPubB64 = base64url_encode(cfg.server_pub.data(), cfg.server_pub.size());
    if (!wantEP->get("server_pub_b64") || gotPubB64 != wantEP->get("server_pub_b64")->as_str()) {
        return fail("decoded endpoint.server_pub_b64 mismatch");
    }

    const JVal* wantTR = payload->get("transport");
    if (!wantTR || wantTR->type != JVal::OBJ) return fail("vector transport missing");
    if (!wantTR->get("method") || cfg.transport.method != wantTR->get("method")->as_str()) return fail("decoded transport.method mismatch");
    if (!wantTR->get("path") || cfg.transport.path != wantTR->get("path")->as_str()) return fail("decoded transport.path mismatch");
    if (!wantTR->get("codec") || cfg.transport.codec != wantTR->get("codec")->as_str()) return fail("decoded transport.codec mismatch");
    if (!wantTR->get("user_agent") || cfg.transport.user_agent != wantTR->get("user_agent")->as_str()) return fail("decoded transport.user_agent mismatch");
    if (const JVal* wh = wantTR->get("headers"); wh && wh->type == JVal::OBJ) {
        if (cfg.transport.headers.size() != wh->obj.size()) return fail("decoded transport.headers size mismatch");
        for (const auto& kv : cfg.transport.headers) {
            const JVal* wv = wh->get(kv.first);
            if (!wv || wv->as_str() != kv.second) return fail("decoded transport.headers value mismatch for " + kv.first);
        }
    }
    if (const JVal* wr = wantTR->get("response"); wr && wr->type == JVal::OBJ) {
        if (wr->get("max_retries") && cfg.transport.max_retries != (int)wr->get("max_retries")->as_int()) return fail("decoded max_retries mismatch");
        if (wr->get("base_backoff_ms") && cfg.transport.base_backoff_ms != (int)wr->get("base_backoff_ms")->as_int()) return fail("decoded base_backoff_ms mismatch");
        if (wr->get("max_backoff_ms") && cfg.transport.max_backoff_ms != (int)wr->get("max_backoff_ms")->as_int()) return fail("decoded max_backoff_ms mismatch");
        if (wr->get("jitter") && cfg.transport.jitter != wr->get("jitter")->as_bool()) return fail("decoded jitter mismatch");
    }
    return 0;
}

int main(int argc, char** argv) {
    if (argc < 3) {
        std::cerr << "usage: vector_harness <vectors_v1.json> <config_vectors_v1.json>" << std::endl;
        return 2;
    }
    if (int rc = check_envelopes(argv[1])) return rc;
    if (int rc = check_codecs(argv[1])) return rc;
    if (int rc = check_program(argv[2])) return rc;
    JVal v, p;
    std::string vt, pt;
    read_file(argv[1], vt);
    read_file(argv[2], pt);
    parse_json(vt, v);
    parse_json(pt, p);
    const JVal* vs = v.get("vectors");
    const JVal* cs = v.get("codecs");
    std::cout << "CPP_VECTOR_CONFORMANCE_OK envelopes=" << (vs ? vs->arr.size() : 0)
              << " codecs=" << (cs ? cs->arr.size() : 0) << std::endl;
    return 0;
}
