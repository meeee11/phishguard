package peutil

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/tc-hib/winres"
)

const (
	peSignatureOffset = 0x3C
	sizeOfCoffHeader  = 20
)

type Service struct{}

func readPECertInfo(r io.ReaderAt) (uint32, uint32, int64, error) {
	var dos [2]byte
	if _, err := r.ReadAt(dos[:], 0); err != nil || dos[0] != 'M' || dos[1] != 'Z' {
		return 0, 0, 0, errors.New("not a valid PE file (missing MZ header)")
	}
	var b4 [4]byte
	if _, err := r.ReadAt(b4[:], peSignatureOffset); err != nil {
		return 0, 0, 0, fmt.Errorf("read e_lfanew: %w", err)
	}
	eLfanew := int64(int32(binary.LittleEndian.Uint32(b4[:])))
	if eLfanew < 0x40 {
		return 0, 0, 0, fmt.Errorf("invalid e_lfanew offset: %d", eLfanew)
	}
	var sig [4]byte
	if _, err := r.ReadAt(sig[:], eLfanew); err != nil || string(sig[:]) != "PE\x00\x00" {
		return 0, 0, 0, errors.New("not a valid PE file (missing PE signature)")
	}
	var hdr [sizeOfCoffHeader + 2]byte
	if _, err := r.ReadAt(hdr[:], eLfanew+4); err != nil {
		return 0, 0, 0, fmt.Errorf("read pe header: %w", err)
	}
	var dirOff, rvaCountOff int64
	switch magic := binary.LittleEndian.Uint16(hdr[sizeOfCoffHeader:]); magic {
	case 0x10B:
		rvaCountOff = eLfanew + 4 + sizeOfCoffHeader + 92
		dirOff = eLfanew + 4 + sizeOfCoffHeader + 96
	case 0x20B:
		rvaCountOff = eLfanew + 4 + sizeOfCoffHeader + 108
		dirOff = eLfanew + 4 + sizeOfCoffHeader + 112
	default:
		return 0, 0, 0, fmt.Errorf("unknown PE magic: 0x%X", magic)
	}
	var rvaCnt [4]byte
	if _, err := r.ReadAt(rvaCnt[:], rvaCountOff); err != nil {
		return 0, 0, 0, fmt.Errorf("read NumberOfRvaAndSizes: %w", err)
	}
	if binary.LittleEndian.Uint32(rvaCnt[:]) <= 4 {
		return 0, 0, 0, errors.New("PE optional header lacks certificate directory entry")
	}
	certTableOff := dirOff + 4*8
	var entry [8]byte
	if _, err := r.ReadAt(entry[:], certTableOff); err != nil {
		return 0, 0, 0, fmt.Errorf("read cert table: %w", err)
	}
	return binary.LittleEndian.Uint32(entry[:4]), binary.LittleEndian.Uint32(entry[4:]), certTableOff, nil
}

// RefreshChecksum recalculates the PE OptionalHeader CheckSum in-place on a
// cloned slice so post-patch PE binaries keep a valid header checksum.
func refreshPEChecksum(data []byte) []byte {
	if len(data) < peSignatureOffset+4 {
		return data
	}
	sumOff := int64(binary.LittleEndian.Uint32(data[peSignatureOffset:])) + 4 + sizeOfCoffHeader + 64
	if sumOff < 0 || sumOff+4 > int64(len(data)) {
		return data
	}
	binary.LittleEndian.PutUint32(data[sumOff:], 0)
	var sum uint32
	for i := 0; i+2 <= len(data); i += 2 {
		sum += uint32(binary.LittleEndian.Uint16(data[i:]))
		sum = (sum + (sum >> 16)) & 0xFFFF
	}
	if len(data)%2 != 0 {
		sum += uint32(data[len(data)-1])
		sum = (sum + (sum >> 16)) & 0xFFFF
	}
	binary.LittleEndian.PutUint32(data[sumOff:], sum+uint32(len(data)))
	return data
}

func clearResType(rs *winres.ResourceSet, typ winres.Identifier) {
	rs.WalkType(typ, func(id winres.Identifier, lang uint16, _ []byte) bool {
		rs.Set(typ, id, lang, nil)
		return true
	})
}

func mergeResources(src *winres.ResourceSet) func(*winres.ResourceSet) {
	return func(tgt *winres.ResourceSet) {
		src.Walk(func(typeID, resID winres.Identifier, langID uint16, data []byte) bool {
			tgt.Set(typeID, resID, langID, data)
			return true
		})
	}
}

func patchEXEReader(r io.ReadSeeker, fn func(*winres.ResourceSet)) ([]byte, error) {
	rs, err := winres.LoadFromEXE(r)
	if err != nil {
		if !errors.Is(err, winres.ErrNoResources) {
			return nil, fmt.Errorf("load resources: %w", err)
		}
		rs = &winres.ResourceSet{}
	}
	fn(rs)
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := rs.WriteToEXE(&buf, r, winres.ForceCheckSum(), winres.WithAuthenticode(winres.RemoveSignature)); err != nil {
		return nil, fmt.Errorf("write exe: %w", err)
	}
	res := buf.Bytes()
	if len(res) >= 0x40 {
		if off := int(binary.LittleEndian.Uint32(res[peSignatureOffset:])) + 8; off >= 0 && off+4 <= len(res) && binary.LittleEndian.Uint32(res[off:]) == 0 {
			binary.LittleEndian.PutUint32(res[off:], uint32(time.Now().Unix()))
			res = refreshPEChecksum(res)
		}
	}
	return res, nil
}

type peHeaderLayout struct {
	numSections int
	dirBase     int
	sectOff     int
}

func parsePEHeaderLayout(data []byte) (peHeaderLayout, error) {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return peHeaderLayout{}, errors.New("file too small or missing MZ header")
	}
	eLfanew := int(binary.LittleEndian.Uint32(data[peSignatureOffset:]))
	if eLfanew < 0x40 || eLfanew+24 > len(data) {
		return peHeaderLayout{}, errors.New("PE header out of bounds")
	}
	if string(data[eLfanew:eLfanew+4]) != "PE\x00\x00" {
		return peHeaderLayout{}, errors.New("not a valid PE file")
	}
	coff := eLfanew + 4
	numSections := int(binary.LittleEndian.Uint16(data[coff+2:]))
	optSize := int(binary.LittleEndian.Uint16(data[coff+16:]))
	opt := coff + sizeOfCoffHeader
	if opt+2 > len(data) || optSize < 2 || opt+optSize > len(data) {
		return peHeaderLayout{}, errors.New("PE optional header out of bounds")
	}
	var dirBase int
	switch magic := binary.LittleEndian.Uint16(data[opt:]); magic {
	case 0x10B:
		dirBase = opt + 96
	case 0x20B:
		dirBase = opt + 112
	default:
		return peHeaderLayout{}, fmt.Errorf("unknown PE magic 0x%X", magic)
	}
	if dirBase+24 > len(data) {
		return peHeaderLayout{}, errors.New("PE resource data directory out of bounds")
	}
	sectOff := opt + optSize
	if sectOff < opt || sectOff+numSections*40 > len(data) {
		return peHeaderLayout{}, errors.New("PE section headers out of bounds")
	}
	return peHeaderLayout{numSections: numSections, dirBase: dirBase, sectOff: sectOff}, nil
}

// FixResourceDataDir makes the PE resource data directory point at the .rsrc
// section emitted by rsrc_stub (MinGW does not always write it for an empty
// resource section).
func FixResourceDataDir(data []byte) ([]byte, error) {
	hdr, err := parsePEHeaderLayout(data)
	if err != nil {
		return nil, err
	}
	resDirOff := hdr.dirBase + 16
	for i := 0; i < hdr.numSections; i++ {
		off := hdr.sectOff + i*40
		if bytes.Equal(data[off:off+6], []byte{'.', 'r', 's', 'r', 'c', 0}) {
			rsrcVSize := binary.LittleEndian.Uint32(data[off+8:])
			if raw := binary.LittleEndian.Uint32(data[off+16:]); raw > rsrcVSize {
				rsrcVSize = raw
			}
			rsrcVA := binary.LittleEndian.Uint32(data[off+12:])
			out := bytes.Clone(data)
			binary.LittleEndian.PutUint32(out[resDirOff:], rsrcVA)
			binary.LittleEndian.PutUint32(out[resDirOff+4:], rsrcVSize)
			return out, nil
		}
	}
	return data, nil
}

// FixPETimeStamp fills a zero COFF timestamp with the current time.
func FixPETimeStamp(data []byte) []byte {
	if len(data) < 0x40 {
		return data
	}
	tsOff := int64(binary.LittleEndian.Uint32(data[0x3C:])) + 8
	if tsOff+4 > int64(len(data)) || binary.LittleEndian.Uint32(data[tsOff:]) != 0 {
		return data
	}
	out := bytes.Clone(data)
	binary.LittleEndian.PutUint32(out[tsOff:], uint32(time.Now().Unix()))
	return refreshPEChecksum(out)
}
