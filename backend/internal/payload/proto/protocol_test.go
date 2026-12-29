package proto

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"phishguard/internal/payload/model"
)

type vectorFile struct {
	Version int           `json:"version"`
	Vectors []vectorEntry `json:"vectors"`
	Codecs  []codecVector `json:"codecs"`
}

type codecVector struct {
	ID          string `json:"id"`
	ContentType string `json:"content_type"`
	EnvelopeHex string `json:"envelope_hex"`
	BodyHex     string `json:"body_hex"`
}

type vectorEntry struct {
	Name          string `json:"name"`
	KeyID         string `json:"key_id"`
	ServerPrivHex string `json:"server_priv_hex"`
	ServerPubHex  string `json:"server_pub_hex"`
	EphPrivHex    string `json:"eph_priv_hex"`
	EphPubHex     string `json:"eph_pub_hex"`
	SaltHex       string `json:"salt_hex"`
	NonceHex      string `json:"nonce_hex"`
	PlaintextHex  string `json:"plaintext_hex"`
	SharedHex     string `json:"shared_hex"`
	SessionKeyHex string `json:"session_key_hex"`
	HeaderHex     string `json:"header_hex"`
	EnvelopeHex   string `json:"envelope_hex"`
}

func makeVector(t *testing.T, name string, serverSeed, ephSeed byte, saltSeed, nonceSeed byte, plaintext []byte) vectorEntry {
	t.Helper()
	serverBytes := bytes.Repeat([]byte{serverSeed}, 32)
	serverPriv, err := ecdh.P256().NewPrivateKey(serverBytes)
	if err != nil {
		t.Fatal(err)
	}
	ephBytes := bytes.Repeat([]byte{ephSeed}, 32)
	ephPriv, err := ecdh.P256().NewPrivateKey(ephBytes)
	if err != nil {
		t.Fatal(err)
	}
	salt := bytes.Repeat([]byte{saltSeed}, SaltLen)
	nonce := bytes.Repeat([]byte{nonceSeed}, GCMNonceLen)
	shared, err := ephPriv.ECDH(serverPriv.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	env, err := Seal(ephPriv, serverPriv.PublicKey(), "key-"+name, salt, nonce, plaintext, nil)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	key, err := deriveSessionKey(shared, salt, parsed.Header)
	if err != nil {
		t.Fatal(err)
	}
	return vectorEntry{
		Name:          name,
		KeyID:         parsed.KeyID,
		ServerPrivHex: hex.EncodeToString(serverBytes),
		ServerPubHex:  hex.EncodeToString(serverPriv.PublicKey().Bytes()),
		EphPrivHex:    hex.EncodeToString(ephBytes),
		EphPubHex:     hex.EncodeToString(ephPriv.PublicKey().Bytes()),
		SaltHex:       hex.EncodeToString(salt),
		NonceHex:      hex.EncodeToString(nonce),
		PlaintextHex:  hex.EncodeToString(plaintext),
		SharedHex:     hex.EncodeToString(shared),
		SessionKeyHex: hex.EncodeToString(key),
		HeaderHex:     hex.EncodeToString(parsed.Header),
		EnvelopeHex:   hex.EncodeToString(env),
	}
}

func makeFrame(t *testing.T, seq uint64, body string) []byte {
	t.Helper()
	f := &InnerFrame{PayloadID: "0123456789abcdef0123456789abcdef", Seq: seq, MsgType: MsgTypeEvents, Body: []byte(body)}
	copy(f.Session[:], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	raw, err := EncodeInnerFrame(f)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestProtocolVectors(t *testing.T) {
	path := filepath.Join("testdata", "vectors_v4.json")
	codecEnv := []byte{0x04, 0x01, 0x02, 'k', '1', 0, 1, 2, 3, 0xff, 0xfe}
	codecVectors := make([]codecVector, 0, len(CodecIDs()))
	for _, id := range CodecIDs() {
		c, ok := CodecByID(id)
		if !ok {
			t.Fatalf("missing codec %s", id)
		}
		ct, body, err := c.Encode(codecEnv)
		if err != nil {
			t.Fatal(err)
		}
		codecVectors = append(codecVectors, codecVector{
			ID: id, ContentType: ct, EnvelopeHex: hex.EncodeToString(codecEnv), BodyHex: hex.EncodeToString(body),
		})
	}
	vf := vectorFile{Version: 4, Vectors: []vectorEntry{
		makeVector(t, "basic", 0x11, 0x22, 0x33, 0x44, makeFrame(t, 1, `{"records":[]}`)),
		makeVector(t, "utf8-body", 0x5a, 0x6b, 0x7c, 0x8d, makeFrame(t, 2, `{"records":[{"module":"id","type":"system.identity","fields":{"hostname":"主机"}}]}`)),
	}, Codecs: codecVectors}
	if os.Getenv("UPDATE_VECTORS") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		raw, err := json.MarshalIndent(vf, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var disk vectorFile
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	if disk.Version != 4 || len(disk.Vectors) < 2 || len(disk.Codecs) != len(CodecIDs()) {
		t.Fatalf("unexpected vector file: %+v", disk)
	}
	for _, cv := range disk.Codecs {
		c, ok := CodecByID(cv.ID)
		if !ok {
			t.Fatalf("unknown codec vector %q", cv.ID)
		}
		envBytes, _ := hex.DecodeString(cv.EnvelopeHex)
		body, _ := hex.DecodeString(cv.BodyHex)
		gotCT, gotBody, err := c.Encode(envBytes)
		if err != nil {
			t.Fatalf("codec vector %s encode: %v", cv.ID, err)
		}
		if gotCT != cv.ContentType || !bytes.Equal(gotBody, body) {
			t.Fatalf("codec vector %s drift: ct=%q body=%x want=%q/%x", cv.ID, gotCT, gotBody, cv.ContentType, body)
		}
		decoded, err := c.Decode(http.Header{"Content-Type": []string{cv.ContentType}}, body)
		if err != nil || !bytes.Equal(decoded, envBytes) {
			t.Fatalf("codec vector %s decode mismatch: %v", cv.ID, err)
		}
	}
	for _, v := range disk.Vectors {
		envBytes, err := hex.DecodeString(v.EnvelopeHex)
		if err != nil {
			t.Fatal(err)
		}
		serverPrivBytes, _ := hex.DecodeString(v.ServerPrivHex)
		serverPriv, err := ecdh.P256().NewPrivateKey(serverPrivBytes)
		if err != nil {
			t.Fatal(err)
		}
		env, err := ParseEnvelope(envBytes)
		if err != nil {
			t.Fatalf("%s: parse: %v", v.Name, err)
		}
		plain, err := Open(env, serverPriv)
		if err != nil {
			t.Fatalf("%s: open: %v", v.Name, err)
		}
		wantPlain, _ := hex.DecodeString(v.PlaintextHex)
		if !bytes.Equal(plain, wantPlain) {
			t.Fatalf("%s: plaintext mismatch", v.Name)
		}
		// Tampering any header byte must fail authentication.
		for _, off := range []int{0, 1, 2, 3, 3 + len(env.KeyID), 3 + len(env.KeyID) + SaltLen, 3 + len(env.KeyID) + SaltLen + EphPubLen, len(env.Header) - 2} {
			tampered := bytes.Clone(envBytes)
			tampered[off] ^= 0x01
			e2, perr := ParseEnvelope(tampered)
			if perr != nil {
				continue
			}
			if _, oerr := Open(e2, serverPriv); oerr == nil {
				t.Fatalf("%s: tampered header byte %d still decrypted", v.Name, off)
			}
		}
		// Tampering tag must fail.
		tampered := bytes.Clone(envBytes)
		tampered[len(tampered)-1] ^= 0x01
		e2, _ := ParseEnvelope(tampered)
		if e2 != nil {
			if _, err := Open(e2, serverPriv); err == nil {
				t.Fatalf("%s: tampered tag accepted", v.Name)
			}
		}
	}
}

func TestCodecRoundTrip(t *testing.T) {
	env := []byte{0x04, 0x01, 0x02, 'k', '1', 0, 1, 2, 3, 0xff, 0xfe}
	for _, id := range CodecIDs() {
		c, ok := CodecByID(id)
		if !ok {
			t.Fatalf("missing codec %s", id)
		}
		ct, body, err := c.Encode(env)
		if err != nil {
			t.Fatalf("%s encode: %v", id, err)
		}
		if ct != c.ContentType() {
			t.Fatalf("%s content type %q != %q", id, ct, c.ContentType())
		}
		h := http.Header{"Content-Type": []string{ct + "; charset=utf-8"}}
		got, err := c.Decode(h, body)
		if err != nil {
			t.Fatalf("%s decode: %v", id, err)
		}
		if !bytes.Equal(got, env) {
			t.Fatalf("%s roundtrip mismatch", id)
		}
		selected, err := SelectCodec("", h)
		if err != nil || selected.ID() != id {
			t.Fatalf("SelectCodec(%s) = %v, %v", id, selected, err)
		}
		locked, err := SelectCodec(id, h)
		if err != nil || locked.ID() != id {
			t.Fatalf("SelectCodec locked(%s) = %v, %v", id, locked, err)
		}
		// Wrong content type must be rejected.
		bad := http.Header{"Content-Type": []string{"text/plain"}}
		if _, err := SelectCodec("", bad); err == nil {
			t.Fatalf("expected text/plain to be rejected")
		}
	}
}

func TestFrameAndArtifactRoundTrip(t *testing.T) {
	pid := hex.EncodeToString(sha256.New().Sum(nil))[:32]
	pid = "0123456789abcdef0123456789abcdef"
	f := &InnerFrame{PayloadID: pid, Seq: 7, MsgType: MsgTypeEvents, Body: []byte(`{"records":[]}`)}
	copy(f.Session[:], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	raw, err := EncodeInnerFrame(f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseInnerFrame(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.PayloadID != pid || got.Seq != 7 || got.MsgType != MsgTypeEvents || !bytes.Equal(got.Body, f.Body) {
		t.Fatalf("frame mismatch: %+v", got)
	}
	if _, err := ParseInnerFrame(append(raw, 0)); err == nil {
		t.Fatal("expected trailing byte to fail")
	}
	art, err := EncodeArtifactBody("screenshots", "shot.jpg", []byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	ab, err := ParseArtifactBody(art)
	if err != nil {
		t.Fatal(err)
	}
	if ab.Category != "screenshots" || ab.Name != "shot.jpg" || !bytes.Equal(ab.Data, []byte{1, 2, 3}) {
		t.Fatalf("artifact mismatch: %+v", ab)
	}
}

func TestSeqWindow(t *testing.T) {
	var w model.SeqWindow
	var fresh, ok bool
	w, fresh, ok = w.Accept(1)
	if !ok || !fresh {
		t.Fatalf("initial accept failed: %+v %v %v", w, fresh, ok)
	}
	w, fresh, ok = w.Accept(1)
	if !ok || fresh {
		t.Fatalf("duplicate should be idempotent: %+v %v %v", w, fresh, ok)
	}
	w, fresh, ok = w.Accept(3)
	if !ok || !fresh || w.MaxSeq != 3 {
		t.Fatalf("forward sequence failed: %+v %v %v", w, fresh, ok)
	}
	w, fresh, ok = w.Accept(2)
	if !ok || !fresh {
		t.Fatalf("out-of-order within window failed: %+v %v %v", w, fresh, ok)
	}
	far := model.SeqWindow{MaxSeq: 100, Bitmap: 1}
	_, _, ok = far.Accept(100 - 64)
	if ok {
		t.Fatal("sequence outside window must be rejected")
	}
	w, fresh, ok = w.Accept(100)
	if !ok || !fresh || w.MaxSeq != 100 || w.Bitmap != 1 {
		t.Fatalf("far forward should reset window: %+v", w)
	}
	_, _, ok = w.Accept(1)
	if ok {
		t.Fatal("old sequence after reset must be rejected")
	}
	_ = sha256.New
}

func TestTransportCodecStrictDecode(t *testing.T) {
	env := []byte{0xfb, 0xff, 0xfe, 0x01}
	jsonCodec, _ := CodecByID("json_b64")
	formCodec, _ := CodecByID("form_b64")
	validURL := base64.RawURLEncoding.EncodeToString(env)
	badBodies := []string{
		`{"data":"` + base64.URLEncoding.EncodeToString(env) + `"}`,    // padded base64
		`{"data":"` + base64.RawStdEncoding.EncodeToString(env) + `"}`, // standard +/ alphabet
		`{"data":"` + validURL + `","extra":1}`,                        // unknown field
		`{"data":"` + validURL + `"} {"data":"x"}`,                     // trailing JSON
		`{"data":""}`, // empty data
	}
	for _, body := range badBodies {
		if _, err := jsonCodec.Decode(http.Header{}, []byte(body)); err == nil {
			t.Fatalf("json_b64 accepted invalid body %q", body)
		}
	}
	valid, err := jsonCodec.Decode(http.Header{}, []byte(`{"data":"`+validURL+`"}`))
	if err != nil || !bytes.Equal(valid, env) {
		t.Fatalf("json_b64 valid body failed: %v %x", err, valid)
	}
	for _, body := range []string{
		"data=" + base64.URLEncoding.EncodeToString(env),
		"data=" + base64.RawStdEncoding.EncodeToString(env),
		"data=" + validURL + "&x=1",
		"data=" + validURL + "&data=" + validURL,
		"x=1",
	} {
		if _, err := formCodec.Decode(http.Header{}, []byte(body)); err == nil {
			t.Fatalf("form_b64 accepted invalid body %q", body)
		}
	}
	validForm, err := formCodec.Decode(http.Header{}, []byte("data="+validURL))
	if err != nil || !bytes.Equal(validForm, env) {
		t.Fatalf("form_b64 valid body failed: %v %x", err, validForm)
	}
}
