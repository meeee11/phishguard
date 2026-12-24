package peutil

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/tc-hib/winres"
)

const (
	peSignatureOffset = 0x3C
	sizeOfCoffHeader  = 20
)

type Service struct{}

func New() (*Service, error) { return &Service{}, nil }

type CertInfo struct {
	Signed bool  `json:"signed"`
	Size   int64 `json:"size"`
}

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

func validateCertRegion(fileSize int64, certRVA, certSize uint32) error {
	if certRVA == 0 || certSize == 0 {
		return errors.New("file is not signed")
	}
	if int64(certSize) > fileSize || int64(certRVA) > fileSize || int64(certRVA)+int64(certSize) > fileSize {
		return fmt.Errorf("invalid certificate region: offset %d size %d exceeds file size %d", certRVA, certSize, fileSize)
	}
	return nil
}

func (s *Service) CheckSignature(path string) (*CertInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rva, size, _, err := readPECertInfo(f)
	if err != nil {
		return nil, err
	}
	return &CertInfo{Signed: rva != 0 && size != 0, Size: int64(size)}, nil
}

func (s *Service) ExtractSignature(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rva, size, _, err := readPECertInfo(f)
	if err != nil {
		return nil, err
	}
	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := validateCertRegion(stat.Size(), rva, size); err != nil {
		return nil, err
	}
	cert := make([]byte, size)
	if _, err := f.ReadAt(cert, int64(rva)); err != nil {
		return nil, fmt.Errorf("read certificate: %w", err)
	}
	return cert, nil
}

func (s *Service) RemoveSignature(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rva, size, tableOff, err := readPECertInfo(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if err := validateCertRegion(int64(len(data)), rva, size); err != nil {
		return nil, err
	}
	if int64(rva) < tableOff+8 {
		return nil, fmt.Errorf("invalid certificate region: offset %d overlaps PE header", rva)
	}
	start, end := int(rva), int(rva)+int(size)
	stripped := make([]byte, 0, len(data)-(end-start))
	stripped = append(stripped, data[:start]...)
	stripped = append(stripped, data[end:]...)
	for i := tableOff; i < tableOff+8 && i < int64(len(stripped)); i++ {
		stripped[i] = 0
	}
	return refreshPEChecksum(stripped), nil
}

func (s *Service) AddSignature(targetPath string, cert []byte) ([]byte, error) {
	data, err := os.ReadFile(targetPath)
	if err != nil {
		return nil, err
	}
	_, _, tableOff, err := readPECertInfo(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if tableOff < 0 || tableOff+8 > int64(len(data)) {
		return nil, fmt.Errorf("invalid certificate table offset %d (file size %d)", tableOff, len(data))
	}
	pad := (8 - len(data)%8) % 8
	binary.LittleEndian.PutUint32(data[tableOff:], uint32(len(data)+pad))
	binary.LittleEndian.PutUint32(data[tableOff+4:], uint32(len(cert)))
	result := make([]byte, 0, len(data)+pad+len(cert))
	result = append(result, data...)
	result = append(result, make([]byte, pad)...)
	result = append(result, cert...)
	return refreshPEChecksum(result), nil
}

// RefreshChecksum recalculates the PE OptionalHeader CheckSum in-place on a
// cloned slice so post-patch PE binaries keep a valid header checksum.
func RefreshChecksum(data []byte) []byte {
	return refreshPEChecksum(bytes.Clone(data))
}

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

func (s *Service) ReplaceIcon(targetPath, iconPath string) ([]byte, error) {
	icoData, err := os.ReadFile(iconPath)
	if err != nil {
		return nil, fmt.Errorf("read icon: %w", err)
	}
	icon, err := winres.LoadICO(bytes.NewReader(icoData))
	if err != nil {
		return nil, fmt.Errorf("parse icon: %w", err)
	}
	return patchEXEFile(targetPath, func(rs *winres.ResourceSet) {
		clearResType(rs, winres.RT_ICON)
		clearResType(rs, winres.RT_GROUP_ICON)
		rs.SetIcon(winres.Name("MAINICON"), icon)
	})
}

func (s *Service) CopyAllResources(sourcePath, targetPath string) ([]byte, error) {
	srcRS, err := loadResources(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("parse source: %w", err)
	}
	return patchEXEFile(targetPath, mergeResources(srcRS))
}

func (s *Service) StripManifest(targetPath string) ([]byte, error) {
	return patchEXEFile(targetPath, func(rs *winres.ResourceSet) { clearResType(rs, winres.RT_MANIFEST) })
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

func loadResources(path string) (*winres.ResourceSet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return winres.LoadFromEXE(f)
}

func patchEXEFile(path string, fn func(*winres.ResourceSet)) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return patchEXEReader(f, fn)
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

// LoadableRanges returns the raw file ranges of PE sections that are
// initialized and readable (the sections that can contain compiled slots).
func LoadableRanges(data []byte) ([][2]int, bool) {
	if len(data) < 0x40 || string(data[:2]) != "MZ" {
		return nil, false
	}
	peOff := int(binary.LittleEndian.Uint32(data[0x3C:0x40]))
	if peOff <= 0 || peOff+24 > len(data) || string(data[peOff:peOff+4]) != "PE\x00\x00" {
		return nil, false
	}
	coff := peOff + 4
	numSections := int(binary.LittleEndian.Uint16(data[coff+2 : coff+4]))
	optSize := int(binary.LittleEndian.Uint16(data[coff+16 : coff+18]))
	opt := coff + 20
	if numSections <= 0 || numSections > 96 || optSize < 2 || opt+optSize > len(data) {
		return nil, false
	}
	if magic := binary.LittleEndian.Uint16(data[opt : opt+2]); magic != 0x10B && magic != 0x20B {
		return nil, false
	}
	sec := opt + optSize
	if sec+numSections*40 > len(data) {
		return nil, false
	}
	ranges := make([][2]int, 0, numSections)
	for i := 0; i < numSections; i++ {
		h := data[sec+i*40 : sec+(i+1)*40]
		rawSize := int(binary.LittleEndian.Uint32(h[16:20]))
		rawPtr := int(binary.LittleEndian.Uint32(h[20:24]))
		ch := binary.LittleEndian.Uint32(h[36:40])
		if rawSize == 0 || rawPtr == 0 || ch&0x80 != 0 || ch&0x40000000 == 0 || rawPtr >= len(data) {
			continue
		}
		hi := rawPtr + rawSize
		if hi > len(data) {
			hi = len(data)
		}
		if hi > rawPtr {
			ranges = append(ranges, [2]int{rawPtr, hi})
		}
	}
	return ranges, true
}

// FindSlotOffsets searches initialized PE section data for a marker. It
// falls back to a full-file scan for non-PE payloads.
func FindSlotOffsets(data []byte, marker []byte) []int {
	var ranges [][2]int
	if rs, ok := LoadableRanges(data); ok {
		ranges = rs
	} else {
		ranges = [][2]int{{0, len(data)}}
	}
	var offsets []int
	for _, r := range ranges {
		for off := r[0]; off+len(marker) <= r[1]; {
			idx := indexBytes(data[off:r[1]], marker)
			if idx < 0 {
				break
			}
			off += idx
			offsets = append(offsets, off)
			off += len(marker)
		}
	}
	return offsets
}

func indexBytes(haystack, needle []byte) int {
	return bytes.Index(haystack, needle)
}

// FixResourceDataDir makes the PE resource data directory point at the .rsrc
// section emitted by rsrc_stub (MinGW does not always write it for an empty
// resource section).
func FixResourceDataDir(data []byte) ([]byte, error) {
	if len(data) < 0x40 {
		return nil, errors.New("file too small for DOS header")
	}
	eLfanew := int(binary.LittleEndian.Uint32(data[0x3C:]))
	if eLfanew < 0x40 || eLfanew+24 > len(data) {
		return nil, errors.New("PE header out of bounds")
	}
	if string(data[eLfanew:eLfanew+4]) != "PE\x00\x00" {
		return nil, errors.New("not a valid PE file")
	}
	coff := eLfanew + 4
	numSections := int(binary.LittleEndian.Uint16(data[coff+2:]))
	optSize := int(binary.LittleEndian.Uint16(data[coff+16:]))
	opt := coff + 20
	if opt+2 > len(data) {
		return nil, errors.New("PE optional header out of bounds")
	}
	var dirBase int
	switch magic := binary.LittleEndian.Uint16(data[opt:]); magic {
	case 0x10B:
		dirBase = opt + 96
	case 0x20B:
		dirBase = opt + 112
	default:
		return nil, fmt.Errorf("unknown PE magic 0x%X", magic)
	}
	resDirOff := dirBase + 16
	if resDirOff+8 > len(data) {
		return nil, errors.New("PE resource data directory out of bounds")
	}
	sectOff := opt + optSize
	if sectOff < opt || sectOff+numSections*40 > len(data) {
		return nil, errors.New("PE section headers out of bounds")
	}
	for i := 0; i < numSections; i++ {
		off := sectOff + i*40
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

// SignatureInfo describes the Authenticode certificate table presence.
type SignatureInfo struct {
	Signed bool  `json:"signed"`
	Size   int64 `json:"size"`
}

// InspectSignature is an alias for CheckSignature for the new inspect API.
func (s *Service) InspectSignature(path string) (*SignatureInfo, error) {
	info, err := s.CheckSignature(path)
	if err != nil {
		return nil, err
	}
	return &SignatureInfo{Signed: info.Signed, Size: info.Size}, nil
}
