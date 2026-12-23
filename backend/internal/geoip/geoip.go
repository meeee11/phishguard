// Package geoip provides optional offline IP geolocation backed by ip2region .xdb files.
package geoip

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"fishtool/internal/logutil"
)

const (
	PresetFull                = "full"
	PresetLite                = "lite"
	metaFileName              = "meta.json"
	MaxUploadBytes            = 150 << 20
	lookupCacheCap            = 16384
	downloadTimeout           = 10 * time.Minute
	geoCacheShards            = 64
	geoCacheShardCap          = lookupCacheCap / geoCacheShards
	regionCacheShards         = 32
	regionCacheShardCap       = 512
	xdbStructure20            = 2
	xdbStructure30            = 3
	xdbVectorIndexPol         = 1
	xdbHeaderLen              = 256
	xdbVectorIndexBytes       = 256 * 256 * 8
	xdbMinFileBytes           = xdbHeaderLen + xdbVectorIndexBytes
	xdbIPv4Version            = 4
	xdbIPv6Version            = 6
	xdbIPv4SegSize            = 14
	xdbIPv6SegSize            = 38
	MaxIntranetZones          = 256
	MaxIntranetZoneLabelRunes = 64
)

var (
	ErrDownloadInProgress  = errors.New("geoip download already in progress")
	ErrUnknownPreset       = errors.New("unknown geoip preset")
	ErrFileTooLarge        = errors.New("geoip database file exceeds size limit")
	ErrInvalidDatabase     = errors.New("invalid xdb database file")
	ErrInvalidIntranetZone = errors.New("invalid intranet zone rule")
	errInvalidXDB          = errors.New("invalid xdb file")
	cgnatPrefix            = netip.MustParsePrefix("100.64.0.0/10")
	continentSet           = map[string]struct{}{
		"亚洲": {}, "欧洲": {}, "北美洲": {}, "南美洲": {}, "非洲": {}, "大洋洲": {}, "南极洲": {},
		"Asia": {}, "Europe": {}, "North America": {}, "South America": {}, "Africa": {}, "Oceania": {}, "Antarctica": {},
		"保留IP": {}, "内网IP": {},
	}
	slotMeta = [2]struct {
		file, tag string
		ipVer     int
	}{{"ip2region_v4.xdb", "v4", xdbIPv4Version}, {"ip2region_v6.xdb", "v6", xdbIPv6Version}}
)

type Location struct {
	Country  string `json:"country,omitempty"`
	Province string `json:"province,omitempty"`
	City     string `json:"city,omitempty"`
	District string `json:"district,omitempty"`
	ISP      string `json:"isp,omitempty"`
	Zone     string `json:"zone,omitempty"`
	Private  bool   `json:"private,omitempty"`
	Display  string `json:"display,omitempty"`
}

type IntranetZone struct {
	CIDR  string `json:"cidr"`
	Label string `json:"label"`
}

type compiledZone struct {
	prefix netip.Prefix
	label  string
}

type Preset struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Source       string `json:"source"`
	License      string `json:"license"`
	HasDistrict  bool   `json:"has_district"`
	V4SizeHintMB int    `json:"v4_size_hint_mb"`
	V6SizeHintMB int    `json:"v6_size_hint_mb"`
	v4URL, v6URL string
}

type DBFileInfo struct {
	Installed   bool  `json:"installed"`
	IPVersion   int   `json:"ip_version"`
	FileSize    int64 `json:"file_size,omitempty"`
	BuiltAt     int64 `json:"built_at,omitempty"`
	InstalledAt int64 `json:"installed_at,omitempty"`
}

type Status struct {
	Installed       bool           `json:"installed"`
	Preset          string         `json:"preset,omitempty"`
	V4              DBFileInfo     `json:"v4"`
	V6              DBFileInfo     `json:"v6"`
	Presets         []Preset       `json:"presets"`
	IntranetZones   []IntranetZone `json:"intranet_zones"`
	Downloading     bool           `json:"downloading"`
	DownloadPreset  string         `json:"download_preset,omitempty"`
	DownloadStage   string         `json:"download_stage,omitempty"`
	DownloadedBytes int64          `json:"downloaded_bytes,omitempty"`
	TotalBytes      int64          `json:"total_bytes,omitempty"`
	LastError       string         `json:"last_error,omitempty"`
}

type diskMeta struct {
	Preset string `json:"preset,omitempty"`
}

func defaultPresets() []Preset {
	return []Preset{
		{
			ID: PresetFull, Name: "GeoCN + GeoLite2 (ip2region-xdb)", Source: "fa1seut0pia/ip2region-xdb",
			License: "MIT", HasDistrict: true, V4SizeHintMB: 66, V6SizeHintMB: 52,
			v4URL: "https://github.com/fa1seut0pia/ip2region-xdb/releases/latest/download/ip2region_v4.xdb",
			v6URL: "https://github.com/fa1seut0pia/ip2region-xdb/releases/latest/download/ip2region_v6.xdb",
		},
		{
			ID: PresetLite, Name: "Official ip2region", Source: "lionsoul2014/ip2region",
			License: "Apache-2.0", HasDistrict: false, V4SizeHintMB: 11, V6SizeHintMB: 36,
			v4URL: "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb",
			v6URL: "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v6.xdb",
		},
	}
}

func classifySpecialIP(addr netip.Addr) (Location, bool) {
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback():
		return Location{Private: true, Display: "本机回环"}, true
	case addr.IsPrivate():
		return Location{Private: true, Display: "内网"}, true
	case cgnatPrefix.Contains(addr):
		return Location{Private: true, Display: "内网 (CGNAT)"}, true
	case addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast():
		return Location{Private: true, Display: "链路本地"}, true
	case addr.IsUnspecified() || addr.IsMulticast():
		return Location{Private: true, Display: "保留地址"}, true
	default:
		return Location{}, false
	}
}

func trimASCIIOrSpace(s string) string {
	if len(s) == 0 || (s[0] > ' ' && s[len(s)-1] > ' ' && s[0] < 0x80 && s[len(s)-1] < 0x80) {
		return s
	}
	return strings.TrimSpace(s)
}

func isPrivateMarker(s string) bool {
	return s == "内网IP" || s == "内网" || strings.Contains(s, "私有网络")
}

func parseRegionString(raw string) Location {
	if raw = trimASCIIOrSpace(raw); raw == "" {
		return Location{}
	}
	clean := func(s string) string {
		if s = trimASCIIOrSpace(s); s == "0" || s == "-" || strings.EqualFold(s, "null") {
			return ""
		}
		return s
	}
	var buf [9]string
	n := 0
	for n < len(buf)-1 {
		idx := strings.IndexByte(raw, '|')
		if idx < 0 {
			break
		}
		buf[n], n, raw = clean(raw[:idx]), n+1, raw[idx+1:]
	}
	buf[n], n = clean(raw), n+1
	p := buf[:n]

	var loc Location
	_, isCont := continentSet[p[0]]
	switch {
	case n >= 7 || (n == 6 && isCont):
		if isPrivateMarker(p[0]) || isPrivateMarker(p[1]) {
			return Location{Private: true, Display: "内网"}
		}
		loc = Location{Country: p[1], Province: p[2], City: p[3], District: p[4], ISP: p[5]}
	case n == 6:
		loc = Location{Country: p[0], Province: p[1], City: p[2], District: p[3], ISP: p[4]}
	case n == 5:
		if isPrivateMarker(p[0]) || isPrivateMarker(p[3]) || isPrivateMarker(p[4]) {
			return Location{Private: true, Display: "内网"}
		}
		if len(p[4]) == 2 && p[4][0] >= 'A' && p[4][0] <= 'Z' && p[4][1] >= 'A' && p[4][1] <= 'Z' {
			loc = Location{Country: p[0], Province: p[1], City: p[2], ISP: p[3]}
		} else {
			loc = Location{Country: p[0], Province: p[2], City: p[3], ISP: p[4]}
		}
	case n == 4:
		if isPrivateMarker(p[0]) || isPrivateMarker(p[3]) {
			return Location{Private: true, Display: "内网"}
		}
		loc = Location{Country: p[0], Province: p[1], City: p[2], ISP: p[3]}
	case n > 0:
		loc.Country = p[0]
		if n > 1 {
			loc.Province = p[1]
		}
		if n > 2 {
			loc.City = p[2]
		}
	}
	var d [4]string
	k := 0
	for _, part := range [4]string{loc.Country, loc.Province, loc.City, loc.District} {
		if part != "" && (k == 0 || d[k-1] != part) {
			d[k], k = part, k+1
		}
	}
	switch k {
	case 1:
		loc.Display = d[0]
	case 2:
		loc.Display = d[0] + " · " + d[1]
	case 3:
		loc.Display = d[0] + " · " + d[1] + " · " + d[2]
	case 4:
		loc.Display = d[0] + " · " + d[1] + " · " + d[2] + " · " + d[3]
	}
	return loc
}

type xdbHeader struct {
	CreatedAt          uint32
	IPVersion, SegSize int
}

func parseXDBHeader(buf []byte, fileSize int64) (xdbHeader, error) {
	if len(buf) < 20 || fileSize < xdbMinFileBytes {
		return xdbHeader{}, fmt.Errorf("%w: file too small (%d bytes)", errInvalidXDB, fileSize)
	}
	ver, pol := binary.LittleEndian.Uint16(buf[0:2]), binary.LittleEndian.Uint16(buf[2:4])
	createdAt, sPtr, ePtr := binary.LittleEndian.Uint32(buf[4:8]), binary.LittleEndian.Uint32(buf[8:12]), binary.LittleEndian.Uint32(buf[12:16])
	if pol != xdbVectorIndexPol {
		return xdbHeader{}, fmt.Errorf("%w: unsupported index policy %d", errInvalidXDB, pol)
	}
	ipVer := xdbIPv4Version
	if ver == xdbStructure30 {
		ipVer = int(binary.LittleEndian.Uint16(buf[16:18]))
	} else if ver != xdbStructure20 {
		return xdbHeader{}, fmt.Errorf("%w: unsupported structure version %d", errInvalidXDB, ver)
	}
	segSize := xdbIPv4SegSize
	if ipVer == xdbIPv6Version {
		segSize = xdbIPv6SegSize
	} else if ipVer != xdbIPv4Version {
		return xdbHeader{}, fmt.Errorf("%w: unsupported ip version %d", errInvalidXDB, ipVer)
	}
	if int64(sPtr) < xdbMinFileBytes || ePtr < sPtr || int64(ePtr)+int64(segSize) > fileSize {
		return xdbHeader{}, fmt.Errorf("%w: invalid segment index bounds", errInvalidXDB)
	}
	return xdbHeader{CreatedAt: createdAt, IPVersion: ipVer, SegSize: segSize}, nil
}

type regionCacheShard struct {
	mu    sync.RWMutex
	items map[uint64]Location
	_     [24]byte // cache-line padding to avoid false sharing
}

const (
	xdbSegBufMax = 64 << 10 // 64 KiB pooled buffer for single-ReadAt vector block scans
)

var xdbSegBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, xdbSegBufMax)
		return &b
	},
}

type xdbReader struct {
	fileMu      sync.RWMutex
	file        *os.File
	vectorIndex []byte
	fileSize    int64
	header      xdbHeader
	regionCache [regionCacheShards]regionCacheShard
}

func (r *xdbReader) close() {
	if r == nil {
		return
	}
	r.fileMu.Lock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
	r.fileMu.Unlock()
}

// openXDB validates an .xdb header and, when loadReader is true, keeps only
// the 512 KiB vector index in RAM plus an open *os.File for concurrent ReadAt
// lookups (saving ~118 MiB of Go heap compared to loading full v4+v6 files).
func openXDB(path string, loadReader bool) (*xdbReader, xdbHeader, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, xdbHeader{}, nil, err
	}
	keepOpen := false
	defer func() {
		if !keepOpen {
			_ = f.Close()
		}
	}()
	stat, err := f.Stat()
	if err != nil {
		return nil, xdbHeader{}, nil, err
	}
	size := stat.Size()
	if size < xdbMinFileBytes {
		return nil, xdbHeader{}, stat, fmt.Errorf("%w: file too small (%d bytes)", errInvalidXDB, size)
	}
	if loadReader && size > MaxUploadBytes {
		return nil, xdbHeader{}, stat, ErrFileTooLarge
	}
	var hdrBuf [xdbHeaderLen]byte
	if _, err := io.ReadFull(f, hdrBuf[:]); err != nil {
		return nil, xdbHeader{}, stat, fmt.Errorf("%w: read header: %v", errInvalidXDB, err)
	}
	hdr, err := parseXDBHeader(hdrBuf[:], size)
	if err != nil || !loadReader {
		return nil, hdr, stat, err
	}
	vectorIndex := make([]byte, xdbVectorIndexBytes)
	if _, err := io.ReadFull(f, vectorIndex); err != nil {
		return nil, xdbHeader{}, stat, fmt.Errorf("%w: read vector index: %v", errInvalidXDB, err)
	}
	keepOpen = true
	return &xdbReader{file: f, vectorIndex: vectorIndex, fileSize: size, header: hdr}, hdr, stat, nil
}

// lookupRegionPtrLocked requires r.fileMu.RLock() to be held by the caller.
func (r *xdbReader) lookupRegionPtrLocked(dataPtr uint32, dataLen int) (Location, error) {
	if dataLen == 0 {
		return Location{}, nil
	}
	if int64(dataPtr) < xdbHeaderLen || int64(dataPtr)+int64(dataLen) > r.fileSize {
		return Location{}, fmt.Errorf("%w: region pointer out of range", errInvalidXDB)
	}
	key := (uint64(dataPtr) << 16) | uint64(uint16(dataLen))
	shard := &r.regionCache[(dataPtr^(dataPtr>>7))&(regionCacheShards-1)]

	shard.mu.RLock()
	if shard.items != nil {
		if loc, ok := shard.items[key]; ok {
			shard.mu.RUnlock()
			return loc, nil
		}
	}
	shard.mu.RUnlock()

	if r.file == nil {
		return Location{}, nil
	}
	var stackBuf [256]byte
	var raw []byte
	if dataLen <= len(stackBuf) {
		raw = stackBuf[:dataLen]
	} else {
		raw = make([]byte, dataLen)
	}
	if _, err := r.file.ReadAt(raw, int64(dataPtr)); err != nil {
		return Location{}, fmt.Errorf("%w: read region: %v", errInvalidXDB, err)
	}
	loc := parseRegionString(string(raw))
	shard.mu.Lock()
	if shard.items == nil {
		shard.items = make(map[uint64]Location, 64)
	} else if len(shard.items) >= regionCacheShardCap {
		clear(shard.items)
	}
	shard.items[key] = loc
	shard.mu.Unlock()
	return loc, nil
}

func (r *xdbReader) vectorRange(b0, b1 byte, segSize int64) (uint32, uint32, bool, error) {
	idx := (int(b0)<<8 | int(b1)) << 3
	sPtr, ePtr := binary.LittleEndian.Uint32(r.vectorIndex[idx:idx+4]), binary.LittleEndian.Uint32(r.vectorIndex[idx+4:idx+8])
	if sPtr == 0 || ePtr == 0 || ePtr < sPtr {
		return 0, 0, false, nil
	}
	if int64(ePtr)+segSize > r.fileSize {
		return 0, 0, false, fmt.Errorf("%w: segment pointer out of range", errInvalidXDB)
	}
	return sPtr, ePtr, true, nil
}

func (r *xdbReader) searchLocation(addr netip.Addr) (Location, error) {
	if r == nil || len(r.vectorIndex) == 0 {
		return Location{}, nil
	}
	addr = addr.Unmap()
	r.fileMu.RLock()
	defer r.fileMu.RUnlock()
	if r.file == nil {
		return Location{}, nil
	}
	if addr.Is4() && r.header.IPVersion == xdbIPv4Version {
		a4 := addr.As4()
		sPtr, ePtr, ok, err := r.vectorRange(a4[0], a4[1], xdbIPv4SegSize)
		if !ok || err != nil {
			return Location{}, err
		}
		ip := binary.BigEndian.Uint32(a4[:])
		blockLen := int(ePtr-sPtr) + xdbIPv4SegSize
		if blockLen <= xdbSegBufMax {
			bp := xdbSegBufPool.Get().(*[]byte)
			block := (*bp)[:blockLen]
			_, err := r.file.ReadAt(block, int64(sPtr))
			if err != nil {
				xdbSegBufPool.Put(bp)
				return Location{}, err
			}
			var dataPtr uint32
			var dataLen int
			found := false
			for l, h := 0, int((ePtr-sPtr)/xdbIPv4SegSize); l <= h; {
				m := (l + h) >> 1
				p := uint32(m) * xdbIPv4SegSize
				if ip < binary.LittleEndian.Uint32(block[p:p+4]) {
					h = m - 1
				} else if ip > binary.LittleEndian.Uint32(block[p+4:p+8]) {
					l = m + 1
				} else {
					dataLen = int(binary.LittleEndian.Uint16(block[p+8 : p+10]))
					dataPtr = binary.LittleEndian.Uint32(block[p+10 : p+14])
					found = true
					break
				}
			}
			xdbSegBufPool.Put(bp)
			if found {
				return r.lookupRegionPtrLocked(dataPtr, dataLen)
			}
			return Location{}, nil
		}
		var seg [xdbIPv4SegSize]byte
		for l, h := 0, int((ePtr-sPtr)/xdbIPv4SegSize); l <= h; {
			m := (l + h) >> 1
			p := sPtr + uint32(m)*xdbIPv4SegSize
			if _, err := r.file.ReadAt(seg[:], int64(p)); err != nil {
				return Location{}, err
			}
			if ip < binary.LittleEndian.Uint32(seg[0:4]) {
				h = m - 1
			} else if ip > binary.LittleEndian.Uint32(seg[4:8]) {
				l = m + 1
			} else {
				return r.lookupRegionPtrLocked(binary.LittleEndian.Uint32(seg[10:14]), int(binary.LittleEndian.Uint16(seg[8:10])))
			}
		}
	} else if addr.Is6() && r.header.IPVersion == xdbIPv6Version {
		a16 := addr.As16()
		sPtr, ePtr, ok, err := r.vectorRange(a16[0], a16[1], xdbIPv6SegSize)
		if !ok || err != nil {
			return Location{}, err
		}
		ipHi, ipLo := binary.BigEndian.Uint64(a16[0:8]), binary.BigEndian.Uint64(a16[8:16])
		blockLen := int(ePtr-sPtr) + xdbIPv6SegSize
		if blockLen <= xdbSegBufMax {
			bp := xdbSegBufPool.Get().(*[]byte)
			block := (*bp)[:blockLen]
			_, err := r.file.ReadAt(block, int64(sPtr))
			if err != nil {
				xdbSegBufPool.Put(bp)
				return Location{}, err
			}
			var dataPtr uint32
			var dataLen int
			found := false
			for l, h := 0, int((ePtr-sPtr)/xdbIPv6SegSize); l <= h; {
				m := (l + h) >> 1
				p := uint32(m) * xdbIPv6SegSize
				sHi := binary.BigEndian.Uint64(block[p : p+8])
				if ipHi < sHi || (ipHi == sHi && ipLo < binary.BigEndian.Uint64(block[p+8:p+16])) {
					h = m - 1
				} else if eHi := binary.BigEndian.Uint64(block[p+16 : p+24]); ipHi > eHi || (ipHi == eHi && ipLo > binary.BigEndian.Uint64(block[p+24:p+32])) {
					l = m + 1
				} else {
					dataLen = int(binary.LittleEndian.Uint16(block[p+32 : p+34]))
					dataPtr = binary.LittleEndian.Uint32(block[p+34 : p+38])
					found = true
					break
				}
			}
			xdbSegBufPool.Put(bp)
			if found {
				return r.lookupRegionPtrLocked(dataPtr, dataLen)
			}
			return Location{}, nil
		}
		var seg [xdbIPv6SegSize]byte
		for l, h := 0, int((ePtr-sPtr)/xdbIPv6SegSize); l <= h; {
			m := (l + h) >> 1
			p := sPtr + uint32(m)*xdbIPv6SegSize
			if _, err := r.file.ReadAt(seg[:], int64(p)); err != nil {
				return Location{}, err
			}
			sHi := binary.BigEndian.Uint64(seg[0:8])
			if ipHi < sHi || (ipHi == sHi && ipLo < binary.BigEndian.Uint64(seg[8:16])) {
				h = m - 1
			} else if eHi := binary.BigEndian.Uint64(seg[16:24]); ipHi > eHi || (ipHi == eHi && ipLo > binary.BigEndian.Uint64(seg[24:32])) {
				l = m + 1
			} else {
				return r.lookupRegionPtrLocked(binary.LittleEndian.Uint32(seg[34:38]), int(binary.LittleEndian.Uint16(seg[32:34])))
			}
		}
	}
	return Location{}, nil
}

type geoCacheShard struct {
	mu    sync.RWMutex
	items map[netip.Addr]Location
	_     [24]byte // cache-line padding to eliminate false sharing across cores
}

type xdbSnapshot struct {
	v4, v6 *xdbReader
	cache  [geoCacheShards]geoCacheShard
}

func geoShardIndex(addr netip.Addr) uint32 {
	var h uint32
	if addr.Is4() {
		a4 := addr.As4()
		h = uint32(a4[0])*16777619 ^ uint32(a4[1])*31 ^ uint32(a4[2])*17 ^ uint32(a4[3])
	} else {
		a16 := addr.As16()
		h = uint32(a16[0])*31 ^ uint32(a16[1])*17 ^ uint32(a16[2])*13 ^ uint32(a16[3])*7 ^
			uint32(a16[12])*31 ^ uint32(a16[13])*17 ^ uint32(a16[14])*13 ^ uint32(a16[15])
	}
	return (h ^ (h >> 6)) & (geoCacheShards - 1)
}

type dbSlot struct {
	r    *xdbReader
	info DBFileInfo
}

type Service struct {
	mu                  sync.RWMutex
	dir, preset         string
	slots               [2]dbSlot
	presets             []Preset
	intranetZones       []IntranetZone
	snap                atomic.Pointer[xdbSnapshot]
	zonesSnap           atomic.Pointer[[]compiledZone]
	dlMu                sync.Mutex
	closed              bool
	downloading         bool
	dlPreset, dlStage   string
	dlBytes, totalBytes atomic.Int64
	lastError           string
	httpClient          *http.Client
	closeCtx            context.Context
	cancel              context.CancelFunc
	wg                  sync.WaitGroup
}

func New(dir string) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		dir: dir, presets: defaultPresets(), closeCtx: ctx, cancel: cancel,
		slots: [2]dbSlot{{info: DBFileInfo{IPVersion: xdbIPv4Version}}, {info: DBFileInfo{IPVersion: xdbIPv6Version}}},
		httpClient: &http.Client{
			Timeout:   downloadTimeout,
			Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 30 * time.Second},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if !strings.EqualFold(req.URL.Scheme, "https") {
					return fmt.Errorf("refusing non-https redirect to %s", req.URL.Scheme)
				}
				return nil
			},
		},
	}
	if strings.TrimSpace(dir) != "" {
		s.reloadFromDisk()
	} else {
		s.snap.Store(&xdbSnapshot{})
	}
	return s
}

func (s *Service) Close() {
	if s == nil {
		return
	}
	s.dlMu.Lock()
	s.closed = true
	s.dlMu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
	s.mu.Lock()
	s.clearReadersLocked()
	s.mu.Unlock()
}

func (s *Service) clearReadersLocked() {
	var oldReaders [2]*xdbReader
	for i, m := range slotMeta {
		oldReaders[i] = s.slots[i].r
		s.slots[i] = dbSlot{info: DBFileInfo{IPVersion: m.ipVer}}
	}
	s.publishSnapshotLocked()
	for _, r := range oldReaders {
		r.close()
	}
}

func (s *Service) publishSnapshotLocked() {
	s.snap.Store(&xdbSnapshot{v4: s.slots[0].r, v6: s.slots[1].r})
}

func (s *Service) reloadFromDisk() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearReadersLocked()
	if s.dir == "" {
		return
	}
	var meta diskMeta
	if raw, err := os.ReadFile(filepath.Join(s.dir, metaFileName)); err == nil {
		_ = json.Unmarshal(raw, &meta)
	}
	s.preset = meta.Preset
	for i, m := range slotMeta {
		if r, info, err := openXDBWithInfo(filepath.Join(s.dir, m.file), m.ipVer); err == nil {
			s.slots[i] = dbSlot{r: r, info: info}
		} else if !os.IsNotExist(err) {
			logutil.Warnf("geoip: skip invalid %s: %v", m.file, err)
		}
	}
	s.publishSnapshotLocked()
}

func openXDBWithInfo(path string, expectedIPVer int) (*xdbReader, DBFileInfo, error) {
	info := DBFileInfo{IPVersion: expectedIPVer}
	r, hdr, stat, err := openXDB(path, true)
	if err != nil {
		return nil, info, err
	}
	if hdr.IPVersion != expectedIPVer {
		r.close()
		return nil, info, fmt.Errorf("%w: expected IPv%d, got IPv%d", ErrInvalidDatabase, expectedIPVer, hdr.IPVersion)
	}
	info.Installed, info.FileSize, info.InstalledAt = true, stat.Size(), stat.ModTime().UTC().UnixMilli()
	if hdr.CreatedAt > 0 {
		info.BuiltAt = int64(hdr.CreatedAt) * 1000
	}
	return r, info, nil
}

func NormalizeIntranetZones(raw []IntranetZone) ([]IntranetZone, []compiledZone, error) {
	if len(raw) > MaxIntranetZones {
		return nil, nil, fmt.Errorf("%w: at most %d intranet zones allowed", ErrInvalidIntranetZone, MaxIntranetZones)
	}
	norm := make([]IntranetZone, 0, len(raw))
	compiled := make([]compiledZone, 0, len(raw))
	seen := make(map[netip.Prefix]struct{}, len(raw))
	for i, item := range raw {
		rawCIDR, label := strings.TrimSpace(item.CIDR), strings.TrimSpace(item.Label)
		if rawCIDR == "" && label == "" {
			continue
		}
		if rawCIDR == "" {
			return nil, nil, fmt.Errorf("%w: row %d missing cidr", ErrInvalidIntranetZone, i+1)
		}
		if label == "" {
			return nil, nil, fmt.Errorf("%w: row %d missing label", ErrInvalidIntranetZone, i+1)
		}
		if utf8.RuneCountInString(label) > MaxIntranetZoneLabelRunes {
			return nil, nil, fmt.Errorf("%w: row %d label exceeds %d chars", ErrInvalidIntranetZone, i+1, MaxIntranetZoneLabelRunes)
		}
		var prefix netip.Prefix
		if strings.Contains(rawCIDR, "/") {
			p, err := netip.ParsePrefix(rawCIDR)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: row %d invalid cidr %q", ErrInvalidIntranetZone, i+1, rawCIDR)
			}
			addr := p.Addr().Unmap()
			bits := p.Bits()
			if p.Addr().Is4In6() && bits >= 96 {
				bits -= 96
			}
			prefix = netip.PrefixFrom(addr, bits).Masked()
		} else {
			addr, err := netip.ParseAddr(rawCIDR)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: row %d invalid ip/cidr %q", ErrInvalidIntranetZone, i+1, rawCIDR)
			}
			addr = addr.Unmap()
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if _, dup := seen[prefix]; dup {
			return nil, nil, fmt.Errorf("%w: duplicate cidr %q", ErrInvalidIntranetZone, prefix.String())
		}
		seen[prefix] = struct{}{}
		norm = append(norm, IntranetZone{CIDR: prefix.String(), Label: label})
		compiled = append(compiled, compiledZone{prefix: prefix, label: label})
	}
	slices.SortStableFunc(compiled, func(a, b compiledZone) int {
		if a.prefix.Bits() != b.prefix.Bits() {
			if a.prefix.Bits() > b.prefix.Bits() {
				return -1
			}
			return 1
		}
		return strings.Compare(a.prefix.String(), b.prefix.String())
	})
	return norm, compiled, nil
}

func (s *Service) SetIntranetZones(raw []IntranetZone) ([]IntranetZone, error) {
	norm, compiled, err := NormalizeIntranetZones(raw)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return norm, nil
	}
	s.mu.Lock()
	s.intranetZones = norm
	if len(compiled) == 0 {
		s.zonesSnap.Store(nil)
	} else {
		cp := compiled
		s.zonesSnap.Store(&cp)
	}
	s.publishSnapshotLocked()
	s.mu.Unlock()
	return append([]IntranetZone(nil), norm...), nil
}

func (s *Service) IntranetZones() []IntranetZone {
	if s == nil {
		return []IntranetZone{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.intranetZones) == 0 {
		return []IntranetZone{}
	}
	return append([]IntranetZone(nil), s.intranetZones...)
}

func (s *Service) IntranetZoneCount() int {
	if s == nil {
		return 0
	}
	if zp := s.zonesSnap.Load(); zp != nil {
		return len(*zp)
	}
	return 0
}

func (s *Service) matchIntranetZone(addr netip.Addr) (string, bool) {
	if s == nil {
		return "", false
	}
	zp := s.zonesSnap.Load()
	if zp == nil {
		return "", false
	}
	for _, z := range *zp {
		if z.prefix.Contains(addr) {
			return z.label, true
		}
	}
	return "", false
}

func (s *Service) Status() Status {
	if s == nil {
		return Status{V4: DBFileInfo{IPVersion: xdbIPv4Version}, V6: DBFileInfo{IPVersion: xdbIPv6Version}, Presets: defaultPresets(), IntranetZones: []IntranetZone{}}
	}
	s.mu.RLock()
	v4Info, v6Info, preset, presets := s.slots[0].info, s.slots[1].info, s.preset, append([]Preset(nil), s.presets...)
	zones := make([]IntranetZone, len(s.intranetZones))
	copy(zones, s.intranetZones)
	s.mu.RUnlock()
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	return Status{
		Installed: v4Info.Installed || v6Info.Installed, Preset: preset, V4: v4Info, V6: v6Info, Presets: presets,
		IntranetZones: zones,
		Downloading:   s.downloading, DownloadPreset: s.dlPreset, DownloadStage: s.dlStage,
		DownloadedBytes: s.dlBytes.Load(), TotalBytes: s.totalBytes.Load(), LastError: s.lastError,
	}
}

func (s *Service) Lookup(rawIP string) Location {
	addr, ok := parseInputIP(rawIP)
	if !ok {
		return Location{}
	}
	addr = addr.Unmap()
	if s == nil {
		if special, matched := classifySpecialIP(addr); matched {
			return special
		}
		return Location{}
	}
	snap := s.snap.Load()
	if snap != nil {
		shard := &snap.cache[geoShardIndex(addr)]
		shard.mu.RLock()
		if shard.items != nil {
			if cached, found := shard.items[addr]; found {
				shard.mu.RUnlock()
				return cached
			}
		}
		shard.mu.RUnlock()
	}

	var loc Location
	cacheable := false
	if label, matched := s.matchIntranetZone(addr); matched {
		_, isSpecial := classifySpecialIP(addr)
		loc, cacheable = Location{Private: isSpecial, Zone: label, Display: label}, true
	} else if special, matched := classifySpecialIP(addr); matched {
		loc, cacheable = special, true
	} else if snap != nil {
		reader := snap.v6
		if addr.Is4() {
			reader = snap.v4
		}
		if reader != nil {
			var err error
			loc, err = reader.searchLocation(addr)
			if err != nil {
				logutil.Warnf("geoip: lookup %s failed: %v", addr.String(), err)
				return Location{}
			}
			cacheable = true
		}
	}
	if cacheable && snap != nil {
		shard := &snap.cache[geoShardIndex(addr)]
		shard.mu.Lock()
		if shard.items == nil {
			shard.items = make(map[netip.Addr]Location, geoCacheShardCap)
		} else if len(shard.items) >= geoCacheShardCap {
			clear(shard.items)
		}
		shard.items[addr] = loc
		shard.mu.Unlock()
	}
	return loc
}

func parseInputIP(raw string) (netip.Addr, bool) {
	ipStr := trimASCIIOrSpace(raw)
	if ipStr == "" {
		return netip.Addr{}, false
	}
	if addr, err := netip.ParseAddr(ipStr); err == nil {
		return addr.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(ipStr); err == nil {
		return ap.Addr().Unmap(), true
	}
	if host, _, err := net.SplitHostPort(ipStr); err == nil {
		if addr, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

func (s *Service) StartDownload(presetID string, includeIPv6 bool) error {
	if s == nil {
		return errors.New("geoip service unavailable")
	}
	id := strings.TrimSpace(presetID)
	s.mu.RLock()
	var preset Preset
	found := false
	for _, p := range s.presets {
		if p.ID == id {
			preset, found = p, true
			break
		}
	}
	s.mu.RUnlock()
	if !found {
		return ErrUnknownPreset
	}
	s.dlMu.Lock()
	if s.closed {
		s.dlMu.Unlock()
		return errors.New("geoip service closed")
	}
	if s.downloading {
		s.dlMu.Unlock()
		return ErrDownloadInProgress
	}
	s.downloading, s.dlPreset, s.dlStage, s.lastError = true, preset.ID, "ipv4", ""
	s.dlBytes.Store(0)
	s.totalBytes.Store(0)
	s.wg.Add(1)
	s.dlMu.Unlock()

	go func() {
		defer s.wg.Done()
		err := s.runDownload(preset, includeIPv6)
		s.dlMu.Lock()
		s.downloading, s.dlStage, s.lastError = false, "", ""
		if err != nil {
			s.lastError = err.Error()
			logutil.Warnf("geoip: download preset=%s failed: %v", preset.ID, err)
		}
		s.dlMu.Unlock()
	}()
	return nil
}

func (s *Service) ensureDir() (string, error) {
	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()
	if dir == "" {
		return "", errors.New("geoip data directory not configured")
	}
	return dir, os.MkdirAll(dir, 0700)
}

func (s *Service) runDownload(preset Preset, includeIPv6 bool) error {
	dir, err := s.ensureDir()
	if err != nil {
		return err
	}
	if err := s.downloadOne(dir, preset.v4URL, "ipv4", xdbIPv4Version, preset.ID); err != nil {
		return err
	}
	if includeIPv6 && preset.v6URL != "" {
		return s.downloadOne(dir, preset.v6URL, "ipv6", xdbIPv6Version, preset.ID)
	}
	return nil
}

type countWriter struct {
	io.Writer
	n  int64
	on func(int64)
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.n += int64(n)
	if c.on != nil && n > 0 {
		c.on(c.n)
	}
	return n, err
}

func writeTempXDB(dir, pattern string, r io.Reader, onProgress func(int64)) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	path := f.Name()
	n, copyErr := io.Copy(&countWriter{Writer: f, on: onProgress}, io.LimitReader(r, MaxUploadBytes+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n > MaxUploadBytes {
		_ = os.Remove(path)
		if n > MaxUploadBytes {
			return "", ErrFileTooLarge
		}
		if copyErr != nil {
			return "", copyErr
		}
		return "", closeErr
	}
	return path, nil
}

func (s *Service) downloadOne(dir, url, stage string, expectedIPVer int, presetID string) error {
	s.dlMu.Lock()
	s.dlStage = stage
	s.dlMu.Unlock()
	s.dlBytes.Store(0)
	s.totalBytes.Store(0)

	req, err := http.NewRequestWithContext(s.closeCtx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "fishtool-geoip-fetch")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", stage, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch %s: upstream returned HTTP %d", stage, resp.StatusCode)
	}
	if resp.ContentLength > MaxUploadBytes {
		return ErrFileTooLarge
	}
	if resp.ContentLength > 0 {
		s.totalBytes.Store(resp.ContentLength)
	}
	tmpPath, err := writeTempXDB(dir, "geoip-dl-*.tmp", resp.Body, func(n int64) {
		s.dlBytes.Store(n)
	})
	if err != nil {
		if errors.Is(err, ErrFileTooLarge) {
			return err
		}
		return fmt.Errorf("read %s stream: %w", stage, err)
	}
	_, err = s.installTempFile(tmpPath, expectedIPVer, presetID)
	return err
}

func (s *Service) InstallUpload(r io.Reader) (DBFileInfo, error) {
	if s == nil {
		return DBFileInfo{}, errors.New("geoip service unavailable")
	}
	dir, err := s.ensureDir()
	if err != nil {
		return DBFileInfo{}, err
	}
	tmpPath, err := writeTempXDB(dir, "geoip-up-*.tmp", r, nil)
	if err != nil {
		return DBFileInfo{}, err
	}
	return s.installTempFile(tmpPath, 0, "custom")
}

func (s *Service) installTempFile(tmpPath string, expectedIPVer int, presetID string) (DBFileInfo, error) {
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	_, hdr, _, err := openXDB(tmpPath, false)
	if err != nil {
		return DBFileInfo{}, fmt.Errorf("%w: %v", ErrInvalidDatabase, err)
	}
	if expectedIPVer != 0 && hdr.IPVersion != expectedIPVer {
		return DBFileInfo{}, fmt.Errorf("%w: expected IPv%d xdb, got IPv%d", ErrInvalidDatabase, expectedIPVer, hdr.IPVersion)
	}
	idx := 0
	if hdr.IPVersion == xdbIPv6Version {
		idx = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	destPath := filepath.Join(s.dir, slotMeta[idx].file)
	// Detach and close the active handle BEFORE renaming destPath so Windows
	// releases the file lock cleanly without failing os.Rename.
	prevSlot := s.slots[idx]
	if prevSlot.r != nil {
		s.slots[idx].r = nil
		s.publishSnapshotLocked()
		prevSlot.r.close()
	}
	restorePrev := func() {
		if prevSlot.info.Installed {
			if reopened, reInfo, rerr := openXDBWithInfo(destPath, slotMeta[idx].ipVer); rerr == nil {
				s.slots[idx] = dbSlot{r: reopened, info: reInfo}
				s.publishSnapshotLocked()
			}
		}
	}
	backupPath := destPath + ".bak"
	_ = os.Remove(backupPath)
	_, statErr := os.Stat(destPath)
	hadBackup := statErr == nil && os.Rename(destPath, backupPath) == nil
	if err := os.Rename(tmpPath, destPath); err != nil {
		if hadBackup {
			_ = os.Rename(backupPath, destPath)
		}
		restorePrev()
		return DBFileInfo{}, fmt.Errorf("install geoip file: %w", err)
	}
	cleanup = false
	reader, info, err := openXDBWithInfo(destPath, hdr.IPVersion)
	if err != nil {
		_ = os.Remove(destPath)
		if hadBackup {
			_ = os.Rename(backupPath, destPath)
		}
		restorePrev()
		return DBFileInfo{}, err
	}
	if hadBackup {
		_ = os.Remove(backupPath)
	}
	s.slots[idx] = dbSlot{r: reader, info: info}
	if presetID != "" {
		s.preset = presetID
		if raw, err := json.Marshal(diskMeta{Preset: presetID}); err == nil {
			_ = os.WriteFile(filepath.Join(s.dir, metaFileName), raw, 0600)
		}
	}
	s.publishSnapshotLocked()
	return info, nil
}

func (s *Service) Remove(target string) error {
	if s == nil {
		return nil
	}
	s.dlMu.Lock()
	busy := s.downloading
	s.dlMu.Unlock()
	if busy {
		return ErrDownloadInProgress
	}
	if target = strings.ToLower(strings.TrimSpace(target)); target == "" {
		target = "all"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var toClose []*xdbReader
	var toDelete []string
	for i, m := range slotMeta {
		if target == "all" || target == m.tag {
			if s.slots[i].r != nil {
				toClose = append(toClose, s.slots[i].r)
			}
			s.slots[i] = dbSlot{info: DBFileInfo{IPVersion: m.ipVer}}
			if s.dir != "" {
				toDelete = append(toDelete, filepath.Join(s.dir, m.file))
			}
		}
	}
	s.publishSnapshotLocked()
	for _, r := range toClose {
		r.close()
	}
	for _, p := range toDelete {
		_ = os.Remove(p)
	}
	if !s.slots[0].info.Installed && !s.slots[1].info.Installed {
		s.preset = ""
		if s.dir != "" {
			_ = os.Remove(filepath.Join(s.dir, metaFileName))
		}
	}
	return nil
}
