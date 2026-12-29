package build

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"sort"
	"unicode/utf8"
)

// Deterministic TLV encoding of ConfigPayload (the AGCF payload bytes).
//
// Every node is tag(u8) | length(u32 BE) | value(length bytes). Map/struct
// containers are emitted with child tags in ascending order.
const (
	tagPayloadID       byte = 0x01
	tagTargetLabel     byte = 0x02
	tagExpiresAt       byte = 0x03
	tagEndpoint        byte = 0x10
	tagTransport       byte = 0x20
	maxTLVStringLength      = 16 << 10
)

const (
	endpointTagHost      byte = 0x01
	endpointTagPort      byte = 0x02
	endpointTagKeyID     byte = 0x03
	endpointTagServerPub byte = 0x04
)

const (
	transportTagMethod     byte = 0x01
	transportTagPath       byte = 0x02
	transportTagCodecID    byte = 0x03
	transportTagUserAgent  byte = 0x04
	transportTagHeaders    byte = 0x05
	transportTagResponse   byte = 0x06
	responseTagMaxRetries  byte = 0x01
	responseTagBaseBackoff byte = 0x02
	responseTagMaxBackoff  byte = 0x03
	responseTagJitter      byte = 0x04
	headerEntryTag         byte = 0x01
	headerEntryKeyTag      byte = 0x01
	headerEntryValueTag    byte = 0x02
)

func codecIDFor(codec string) (byte, error) {
	switch codec {
	case "raw":
		return 1, nil
	case "json_b64":
		return 2, nil
	case "form_b64":
		return 3, nil
	default:
		return 0, fmt.Errorf("unsupported transport codec %q", codec)
	}
}

func codecForID(id byte) (string, error) {
	switch id {
	case 1:
		return "raw", nil
	case 2:
		return "json_b64", nil
	case 3:
		return "form_b64", nil
	default:
		return "", fmt.Errorf("unknown transport codec id %d", id)
	}
}

type tlvField struct {
	tag   byte
	value []byte
}

func encodeContainer(fields ...tlvField) []byte {
	sort.SliceStable(fields, func(i, j int) bool { return fields[i].tag < fields[j].tag })
	var out bytes.Buffer
	for _, f := range fields {
		out.WriteByte(f.tag)
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(f.value)))
		out.Write(lenBuf[:])
		out.Write(f.value)
	}
	return out.Bytes()
}

func tlvString(tag byte, s string) (tlvField, error) {
	if !utf8.ValidString(s) {
		return tlvField{}, fmt.Errorf("TLV string is not valid UTF-8")
	}
	if len(s) > maxTLVStringLength {
		return tlvField{}, fmt.Errorf("TLV string exceeds %d bytes", maxTLVStringLength)
	}
	return tlvField{tag: tag, value: []byte(s)}, nil
}

func tlvBytes(tag byte, v []byte) tlvField { return tlvField{tag: tag, value: v} }

func tlvU8(tag byte, v byte) tlvField { return tlvField{tag: tag, value: []byte{v}} }

func tlvU16(tag byte, v int) tlvField {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], uint16(v))
	return tlvField{tag: tag, value: b[:]}
}

func tlvU32(tag byte, v uint32) tlvField {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return tlvField{tag: tag, value: b[:]}
}

func tlvU64(tag byte, v uint64) tlvField {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	return tlvField{tag: tag, value: b[:]}
}

func maxInt(v, min int) int {
	if v < min {
		return min
	}
	return v
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func decodeServerPubForTLV(b64 string) ([]byte, error) {
	if b64 == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(b64)
	if err != nil {
		raw, err = base64.StdEncoding.DecodeString(b64)
	}
	if err != nil {
		return nil, fmt.Errorf("decode endpoint server_pub_b64: %w", err)
	}
	if len(raw) != 65 && len(raw) != 0 {
		return nil, fmt.Errorf("endpoint server_pub must be 65 bytes, got %d", len(raw))
	}
	return raw, nil
}

// EncodeConfigTLV renders the deterministic TLV payload bytes (without the
// 16-byte AGCF header).
func EncodeConfigTLV(payload ConfigPayload) ([]byte, error) {
	pid, err := tlvString(tagPayloadID, payload.PayloadID)
	if err != nil {
		return nil, err
	}
	label, err := tlvString(tagTargetLabel, payload.TargetLabel)
	if err != nil {
		return nil, err
	}
	host, err := tlvString(endpointTagHost, payload.Endpoint.Host)
	if err != nil {
		return nil, err
	}
	keyID, err := tlvString(endpointTagKeyID, payload.Endpoint.KeyID)
	if err != nil {
		return nil, err
	}
	pub, err := decodeServerPubForTLV(payload.Endpoint.ServerPubB64)
	if err != nil {
		return nil, err
	}
	if payload.Endpoint.Port < 0 || payload.Endpoint.Port > 65535 {
		return nil, fmt.Errorf("endpoint port out of range")
	}
	endpoint := encodeContainer(
		host,
		tlvU16(endpointTagPort, payload.Endpoint.Port),
		keyID,
		tlvBytes(endpointTagServerPub, pub),
	)

	method, err := tlvString(transportTagMethod, payload.Transport.Method)
	if err != nil {
		return nil, err
	}
	path, err := tlvString(transportTagPath, payload.Transport.Path)
	if err != nil {
		return nil, err
	}
	ua, err := tlvString(transportTagUserAgent, payload.Transport.UserAgent)
	if err != nil {
		return nil, err
	}
	codecID, err := codecIDFor(payload.Transport.Codec)
	if err != nil {
		return nil, err
	}
	headerKeys := make([]string, 0, len(payload.Transport.Headers))
	for k := range payload.Transport.Headers {
		headerKeys = append(headerKeys, k)
	}
	sort.Strings(headerKeys)
	headerItems := make([][]byte, 0, len(headerKeys))
	for _, k := range headerKeys {
		hk, herr := tlvString(headerEntryKeyTag, k)
		if herr != nil {
			return nil, herr
		}
		hv, herr := tlvString(headerEntryValueTag, payload.Transport.Headers[k])
		if herr != nil {
			return nil, herr
		}
		headerItems = append(headerItems, encodeContainer(hk, hv))
	}
	var headersBuf bytes.Buffer
	for _, item := range headerItems {
		headersBuf.WriteByte(headerEntryTag)
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(item)))
		headersBuf.Write(lenBuf[:])
		headersBuf.Write(item)
	}
	rp := payload.Transport.Response
	response := encodeContainer(
		tlvU16(responseTagMaxRetries, rp.MaxRetries),
		tlvU32(responseTagBaseBackoff, uint32(maxInt(rp.BaseBackoffMs, 0))),
		tlvU32(responseTagMaxBackoff, uint32(maxInt(rp.MaxBackoffMs, 0))),
		tlvU8(responseTagJitter, boolByte(rp.Jitter)),
	)
	transport := encodeContainer(
		method,
		path,
		tlvU8(transportTagCodecID, codecID),
		ua,
		tlvBytes(transportTagHeaders, headersBuf.Bytes()),
		tlvBytes(transportTagResponse, response),
	)

	return encodeContainer(
		pid,
		label,
		tlvU64(tagExpiresAt, uint64(payload.ExpiresAt)),
		tlvBytes(tagEndpoint, endpoint),
		tlvBytes(tagTransport, transport),
	), nil
}

type tlvNode struct {
	tag   byte
	value []byte
}

func parseTLVSequence(data []byte) ([]tlvNode, error) {
	var out []tlvNode
	for pos := 0; pos < len(data); {
		if pos+5 > len(data) {
			return nil, fmt.Errorf("truncated TLV header")
		}
		tag := data[pos]
		length := int(binary.BigEndian.Uint32(data[pos+1 : pos+5]))
		pos += 5
		if length < 0 || pos+length > len(data) {
			return nil, fmt.Errorf("TLV length %d exceeds buffer", length)
		}
		out = append(out, tlvNode{tag: tag, value: data[pos : pos+length]})
		pos += length
	}
	return out, nil
}

func findTLV(nodes []tlvNode, tag byte) ([]byte, bool) {
	for _, n := range nodes {
		if n.tag == tag {
			return n.value, true
		}
	}
	return nil, false
}

func decodeTLVString(v []byte) string { return string(v) }

// DecodeConfigTLV parses deterministic TLV payload bytes into ConfigPayload.
func DecodeConfigTLV(data []byte) (ConfigPayload, error) {
	var payload ConfigPayload
	top, err := parseTLVSequence(data)
	if err != nil {
		return payload, err
	}
	if v, ok := findTLV(top, tagPayloadID); ok {
		payload.PayloadID = decodeTLVString(v)
	} else {
		return payload, fmt.Errorf("missing payload_id")
	}
	if v, ok := findTLV(top, tagTargetLabel); ok {
		payload.TargetLabel = decodeTLVString(v)
	}
	if v, ok := findTLV(top, tagExpiresAt); ok {
		if len(v) != 8 {
			return payload, fmt.Errorf("invalid expires_at length %d", len(v))
		}
		payload.ExpiresAt = int64(binary.BigEndian.Uint64(v))
	}
	if v, ok := findTLV(top, tagEndpoint); ok {
		nodes, perr := parseTLVSequence(v)
		if perr != nil {
			return payload, fmt.Errorf("endpoint: %w", perr)
		}
		if f, ok := findTLV(nodes, endpointTagHost); ok {
			payload.Endpoint.Host = decodeTLVString(f)
		}
		if p, ok := findTLV(nodes, endpointTagPort); ok {
			if len(p) != 2 {
				return payload, fmt.Errorf("endpoint port length %d", len(p))
			}
			payload.Endpoint.Port = int(binary.BigEndian.Uint16(p))
		}
		if k, ok := findTLV(nodes, endpointTagKeyID); ok {
			payload.Endpoint.KeyID = decodeTLVString(k)
		}
		if pub, ok := findTLV(nodes, endpointTagServerPub); ok {
			if len(pub) != 65 {
				return payload, fmt.Errorf("endpoint server_pub length %d", len(pub))
			}
			payload.Endpoint.ServerPubB64 = base64.RawURLEncoding.EncodeToString(pub)
		}
	}
	if v, ok := findTLV(top, tagTransport); ok {
		nodes, perr := parseTLVSequence(v)
		if perr != nil {
			return payload, fmt.Errorf("transport: %w", perr)
		}
		if m, ok := findTLV(nodes, transportTagMethod); ok {
			payload.Transport.Method = decodeTLVString(m)
		}
		if p, ok := findTLV(nodes, transportTagPath); ok {
			payload.Transport.Path = decodeTLVString(p)
		}
		if u, ok := findTLV(nodes, transportTagUserAgent); ok {
			payload.Transport.UserAgent = decodeTLVString(u)
		}
		if c, ok := findTLV(nodes, transportTagCodecID); ok {
			if len(c) != 1 {
				return payload, fmt.Errorf("transport codec id length %d", len(c))
			}
			codec, cerr := codecForID(c[0])
			if cerr != nil {
				return payload, cerr
			}
			payload.Transport.Codec = codec
		}
		if h, ok := findTLV(nodes, transportTagHeaders); ok {
			entries, herr := parseTLVSequence(h)
			if herr != nil {
				return payload, fmt.Errorf("transport headers: %w", herr)
			}
			headers := map[string]string{}
			for _, entry := range entries {
				kv, kerr := parseTLVSequence(entry.value)
				if kerr != nil {
					return payload, fmt.Errorf("transport header entry: %w", kerr)
				}
				key, _ := findTLV(kv, headerEntryKeyTag)
				val, _ := findTLV(kv, headerEntryValueTag)
				headers[decodeTLVString(key)] = decodeTLVString(val)
			}
			if len(headers) > 0 {
				payload.Transport.Headers = headers
			}
		}
		if r, ok := findTLV(nodes, transportTagResponse); ok {
			rn, rerr := parseTLVSequence(r)
			if rerr != nil {
				return payload, fmt.Errorf("transport response: %w", rerr)
			}
			if x, ok := findTLV(rn, responseTagMaxRetries); ok && len(x) == 2 {
				payload.Transport.Response.MaxRetries = int(binary.BigEndian.Uint16(x))
			}
			if x, ok := findTLV(rn, responseTagBaseBackoff); ok && len(x) == 4 {
				payload.Transport.Response.BaseBackoffMs = int(binary.BigEndian.Uint32(x))
			}
			if x, ok := findTLV(rn, responseTagMaxBackoff); ok && len(x) == 4 {
				payload.Transport.Response.MaxBackoffMs = int(binary.BigEndian.Uint32(x))
			}
			if x, ok := findTLV(rn, responseTagJitter); ok && len(x) == 1 {
				payload.Transport.Response.Jitter = x[0] != 0
			}
		}
	}
	return payload, nil
}
