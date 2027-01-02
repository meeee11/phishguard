package peutil

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"unicode/utf16"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

// The in-memory helpers below are the primary packaging API: they avoid
// temporary files entirely and are used by the payload build pipeline.

// PackageOptions describes optional in-memory PE resource mutations to apply
// in a single winres load/rebuild pass (avoiding repeated full-EXE rewrites).
type PackageOptions struct {
	ResourcesEXE       []byte
	IconICO            []byte
	StripManifest      bool
	VersionInfo        *version.Info
	EnsureRCDATA       map[string][]byte // added only if missing or size differs
	SetRCDATA          map[string][]byte // always set/overwritten
}

// ApplyPackagingBytes applies all requested PE resource mutations in a single
// ResourceSet pass, returning a freshly checksummed PE image.
func ApplyPackagingBytes(base []byte, opts PackageOptions) ([]byte, error) {
	var srcRS *winres.ResourceSet
	if len(opts.ResourcesEXE) > 0 {
		rs, err := winres.LoadFromEXE(bytes.NewReader(opts.ResourcesEXE))
		if err != nil && !errors.Is(err, winres.ErrNoResources) {
			return nil, fmt.Errorf("parse source resources: %w", err)
		}
		srcRS = rs
	}
	var icon *winres.Icon
	if len(opts.IconICO) > 0 {
		ic, err := winres.LoadICO(bytes.NewReader(opts.IconICO))
		if err != nil {
			return nil, fmt.Errorf("parse icon: %w", err)
		}
		icon = ic
	}
	needsWrite := srcRS != nil || icon != nil || opts.StripManifest || opts.VersionInfo != nil || len(opts.SetRCDATA) > 0
	if !needsWrite && len(opts.EnsureRCDATA) > 0 {
		for name, want := range opts.EnsureRCDATA {
			if _, size, ok := FindResourceData(base, name); !ok || size != len(want) {
				needsWrite = true
				break
			}
		}
	}
	if !needsWrite {
		return bytes.Clone(base), nil
	}
	setNames := make([]string, 0, len(opts.SetRCDATA))
	for name := range opts.SetRCDATA {
		setNames = append(setNames, name)
	}
	sort.Strings(setNames)
	ensureNames := make([]string, 0, len(opts.EnsureRCDATA))
	for name := range opts.EnsureRCDATA {
		ensureNames = append(ensureNames, name)
	}
	sort.Strings(ensureNames)

	return patchEXEReader(bytes.NewReader(base), func(rs *winres.ResourceSet) {
		if srcRS != nil {
			mergeResources(srcRS)(rs)
		}
		if icon != nil {
			clearResType(rs, winres.RT_ICON)
			clearResType(rs, winres.RT_GROUP_ICON)
			_ = rs.SetIcon(winres.Name("MAINICON"), icon)
		}
		if opts.StripManifest {
			clearResType(rs, winres.RT_MANIFEST)
		}
		if opts.VersionInfo != nil {
			rs.SetVersionInfo(*opts.VersionInfo)
		}
		for _, name := range ensureNames {
			want := opts.EnsureRCDATA[name]
			if existing := rs.Get(winres.RT_RCDATA, winres.Name(name), 0x0409); len(existing) != len(want) {
				_ = rs.Set(winres.RT_RCDATA, winres.Name(name), 0x0409, want)
			}
		}
		for _, name := range setNames {
			_ = rs.Set(winres.RT_RCDATA, winres.Name(name), 0x0409, opts.SetRCDATA[name])
		}
	})
}

func AddSignatureBytes(data, cert []byte) ([]byte, error) {
	hdr, err := parsePEHeaderLayout(data)
	if err != nil {
		return nil, err
	}
	if hdr.rvaCount <= 4 {
		return nil, errors.New("PE optional header lacks certificate directory entry")
	}
	tableOff := hdr.dirBase + 4*8
	if tableOff < 0 || tableOff+8 > len(data) {
		return nil, fmt.Errorf("invalid certificate table offset %d (file size %d)", tableOff, len(data))
	}
	pad := (8 - len(data)%8) % 8
	out := make([]byte, 0, len(data)+pad+len(cert))
	out = append(out, data...)
	out = append(out, make([]byte, pad)...)
	binary.LittleEndian.PutUint32(out[tableOff:], uint32(len(data)+pad))
	binary.LittleEndian.PutUint32(out[tableOff+4:], uint32(len(cert)))
	out = append(out, cert...)
	return refreshPEChecksum(out), nil
}

// AddRCDATAResource adds or replaces a named RT_RCDATA resource (language
// en-US 0x409) while preserving every other resource.
func AddRCDATAResource(data []byte, name string, content []byte) ([]byte, error) {
	return patchEXEReader(bytes.NewReader(data), func(rs *winres.ResourceSet) {
		_ = rs.Set(winres.RT_RCDATA, winres.Name(name), 0x0409, content)
	})
}

// FindResourceData locates the raw file offset and size of a named RT_RCDATA
// resource inside a PE image.
func FindResourceData(data []byte, name string) (offset, size int, ok bool) {
	hdr, err := parsePEHeaderLayout(data)
	if err != nil {
		return 0, 0, false
	}
	resRVA := binary.LittleEndian.Uint32(data[hdr.dirBase+16 : hdr.dirBase+20])
	resSize := binary.LittleEndian.Uint32(data[hdr.dirBase+20 : hdr.dirBase+24])
	if resRVA == 0 || resSize == 0 {
		return 0, 0, false
	}
	sectOff, numSections := hdr.sectOff, hdr.numSections
	type section struct {
		va, vsize, rawSize, rawPtr int
	}
	sections := make([]section, 0, numSections)
	for i := 0; i < numSections; i++ {
		h := data[sectOff+i*40 : sectOff+(i+1)*40]
		sections = append(sections, section{
			va:      int(binary.LittleEndian.Uint32(h[12:16])),
			vsize:   int(binary.LittleEndian.Uint32(h[8:12])),
			rawSize: int(binary.LittleEndian.Uint32(h[16:20])),
			rawPtr:  int(binary.LittleEndian.Uint32(h[20:24])),
		})
	}
	rvaToOff := func(rva int) (int, bool) {
		for _, s := range sections {
			sz := s.vsize
			if s.rawSize > sz {
				sz = s.rawSize
			}
			if rva >= s.va && rva < s.va+sz {
				off := s.rawPtr + (rva - s.va)
				if off >= 0 && off < len(data) {
					return off, true
				}
			}
		}
		return 0, false
	}
	rsrcBase, ok := rvaToOff(int(resRVA))
	if !ok || rsrcBase < 0 || rsrcBase+16 > len(data) {
		return 0, 0, false
	}
	type dirEntry struct {
		nameOrID uint32
		offset   uint32
	}
	readDir := func(off int) ([]dirEntry, bool) {
		if off < 0 || off+16 > len(data) {
			return nil, false
		}
		named := int(binary.LittleEndian.Uint16(data[off+12 : off+14]))
		ids := int(binary.LittleEndian.Uint16(data[off+14 : off+16]))
		n := named + ids
		if n < 0 || n > 4096 || off+16+n*8 > len(data) {
			return nil, false
		}
		out := make([]dirEntry, 0, n)
		for i := 0; i < n; i++ {
			e := data[off+16+i*8 : off+16+(i+1)*8]
			out = append(out, dirEntry{
				nameOrID: binary.LittleEndian.Uint32(e[0:4]),
				offset:   binary.LittleEndian.Uint32(e[4:8]),
			})
		}
		return out, true
	}
	readName := func(nameOff int) (string, bool) {
		off := rsrcBase + nameOff
		if off < 0 || off+2 > len(data) {
			return "", false
		}
		n := int(binary.LittleEndian.Uint16(data[off : off+2]))
		if n < 0 || n > 256 || off+2+n*2 > len(data) {
			return "", false
		}
		u := make([]uint16, n)
		for i := 0; i < n; i++ {
			u[i] = binary.LittleEndian.Uint16(data[off+2+i*2 : off+4+i*2])
		}
		return string(utf16.Decode(u)), true
	}
	entries, ok := readDir(rsrcBase)
	if !ok {
		return 0, 0, false
	}
	// Level 1: resource type (RT_RCDATA = 10).
	typeOff := -1
	for _, e := range entries {
		if e.nameOrID&0x80000000 == 0 && e.nameOrID == uint32(winres.RT_RCDATA) {
			if e.offset&0x80000000 == 0 {
				return 0, 0, false
			}
			typeOff = rsrcBase + int(e.offset&0x7fffffff)
			break
		}
	}
	if typeOff < 0 {
		return 0, 0, false
	}
	nameEntries, ok := readDir(typeOff)
	if !ok {
		return 0, 0, false
	}
	nameOff := -1
	for _, e := range nameEntries {
		if e.nameOrID&0x80000000 != 0 {
			s, ok := readName(int(e.nameOrID & 0x7fffffff))
			if ok && s == name {
				if e.offset&0x80000000 == 0 {
					return 0, 0, false
				}
				nameOff = rsrcBase + int(e.offset&0x7fffffff)
				break
			}
		}
	}
	if nameOff < 0 {
		return 0, 0, false
	}
	langEntries, ok := readDir(nameOff)
	if !ok || len(langEntries) == 0 {
		return 0, 0, false
	}
	// Prefer en-US, otherwise the first entry.
	chosen := langEntries[0]
	for _, e := range langEntries {
		if e.nameOrID&0x80000000 == 0 && e.nameOrID == 0x0409 {
			chosen = e
			break
		}
	}
	if chosen.offset&0x80000000 != 0 {
		return 0, 0, false
	}
	dataEntryOff := rsrcBase + int(chosen.offset)
	if dataEntryOff < 0 || dataEntryOff+16 > len(data) {
		return 0, 0, false
	}
	dataRVA := int(binary.LittleEndian.Uint32(data[dataEntryOff : dataEntryOff+4]))
	dataSize := int(binary.LittleEndian.Uint32(data[dataEntryOff+4 : dataEntryOff+8]))
	fileOff, ok := rvaToOff(dataRVA)
	if !ok || dataSize < 0 || fileOff+dataSize > len(data) {
		return 0, 0, false
	}
	return fileOff, dataSize, true
}

// PatchRCDATAResource overwrites the bytes of an existing RT_RCDATA resource
// in place. Caller must own data exclusively.
func PatchRCDATAResource(data []byte, name string, content []byte) ([]byte, error) {
	off, size, ok := FindResourceData(data, name)
	if !ok {
		return nil, fmt.Errorf("RCDATA resource %q not found", name)
	}
	if len(content) > size {
		return nil, fmt.Errorf("RCDATA resource %q capacity exceeded (%d > %d)", name, len(content), size)
	}
	copy(data[off:off+len(content)], content)
	clear(data[off+len(content) : off+size])
	return refreshPEChecksum(data), nil
}
