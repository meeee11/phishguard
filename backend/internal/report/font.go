package report

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

type glyphMetric struct {
	gid   sfnt.GlyphIndex
	advEm float64
	valid bool
}

type Face struct {
	f            *sfnt.Font
	file         *os.File
	cleanup      runtime.Cleanup
	Path, Family string
	upem         float64
	asciiGID     [128]sfnt.GlyphIndex
	asciiAdv     [128]float64
	asciiValid   [128]bool
	metricMu     sync.RWMutex
	runes        map[rune]glyphMetric
	kerns        map[uint64]float64
}

func (f *Face) closeFile() {
	if f != nil && f.file != nil {
		f.cleanup.Stop()
		_ = f.file.Close()
		f.file = nil
	}
}

type Weight uint8

const (
	WeightRegular Weight = iota
	WeightBold
	WeightSyntheticBold
)

type GlyphKey struct {
	GID    uint32
	Weight Weight
}
type pdfGlyphEntry struct {
	name, dict string
	stream     []byte
}

type Fonts struct {
	Regular, Bold *Face
	Synthetic     bool
	mu            sync.RWMutex
	outlines      map[GlyphKey]Path
	pdfGlyphs     map[GlyphKey]pdfGlyphEntry
	svgGlyphs     map[GlyphKey]glyphDef
}

const (
	maxOutlineCache = 4096
	maxFontCaches   = 4
)

func cacheGet[K comparable, V any](mu *sync.RWMutex, m *map[K]V, k K) (V, bool) {
	mu.RLock()
	v, ok := (*m)[k]
	mu.RUnlock()
	return v, ok
}

func cachePut[K comparable, V any](mu *sync.RWMutex, m *map[K]V, k K, v V, capN int) {
	mu.Lock()
	if *m == nil || len(*m) >= maxOutlineCache {
		*m = make(map[K]V, capN)
	}
	(*m)[k] = v
	mu.Unlock()
}

func (fs *Fonts) weight(bold bool) Weight {
	return pick(!bold, WeightRegular, pick(fs.Synthetic || fs.Bold == nil, WeightSyntheticBold, WeightBold))
}
func (fs *Fonts) face(w Weight) *Face {
	return pick(w == WeightBold && fs.Bold != nil, fs.Bold, fs.Regular)
}

func (fs *Fonts) outline(buf *sfnt.Buffer, gid sfnt.GlyphIndex, w Weight) (GlyphKey, Path) {
	key := GlyphKey{uint32(gid), w}
	if path, ok := cacheGet(&fs.mu, &fs.outlines, key); ok {
		return key, path
	}
	path, _ := fs.face(w).outline(buf, gid)
	fs.mu.Lock()
	if fs.outlines == nil || len(fs.outlines) >= maxOutlineCache {
		fs.outlines, fs.pdfGlyphs, fs.svgGlyphs = make(map[GlyphKey]Path, 512), nil, nil
	}
	fs.outlines[key] = path
	fs.mu.Unlock()
	return key, path
}

var (
	regularCandidates = []string{
		`C:\Windows\Fonts\msyh.ttc`, `C:\Windows\Fonts\msyh.ttf`, `C:\Windows\Fonts\Deng.ttf`, `C:\Windows\Fonts\simhei.ttf`, `C:\Windows\Fonts\simsun.ttc`,
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", "/usr/share/fonts/opentype/noto/NotoSansCJKsc-Regular.otf",
		"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc", "/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
		"/usr/share/fonts/truetype/arphic/uming.ttc", "/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
		"/System/Library/Fonts/PingFang.ttc", "/System/Library/Fonts/STHeiti Light.ttc", "/Library/Fonts/Arial Unicode.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf", `C:\Windows\Fonts\arial.ttf`,
	}
	boldCandidates = []string{
		`C:\Windows\Fonts\msyhbd.ttc`, `C:\Windows\Fonts\msyhbd.ttf`, `C:\Windows\Fonts\Dengb.ttf`,
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc", "/usr/share/fonts/opentype/noto/NotoSansCJKsc-Bold.otf",
		"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc", "/System/Library/Fonts/PingFang.ttc", `C:\Windows\Fonts\arialbd.ttf`,
	}
	probeRunes = []rune("演练报告钓鱼邮件")
	fontsMu    sync.Mutex
	fontsCache = map[string]*Fonts{}
)

func DiscoverFonts(override string) (*Fonts, error) {
	key := strings.TrimSpace(override)
	fontsMu.Lock()
	if f := fontsCache[key]; f != nil {
		fontsMu.Unlock()
		return f, nil
	}
	fontsMu.Unlock()

	fonts, err := loadFonts(key)
	if err != nil {
		return nil, err
	}
	fontsMu.Lock()
	if existing := fontsCache[key]; existing != nil {
		fontsMu.Unlock()
		closeFonts(fonts)
		return existing, nil
	}
	if len(fontsCache) >= maxFontCaches {
		for k := range fontsCache {
			if k != "" {
				delete(fontsCache, k)
				break
			}
		}
	}
	fontsCache[key] = fonts
	fontsMu.Unlock()
	return fonts, nil
}

func closeFonts(fs *Fonts) {
	if fs == nil {
		return
	}
	if fs.Regular != nil {
		fs.Regular.closeFile()
	}
	if fs.Bold != nil && fs.Bold != fs.Regular {
		fs.Bold.closeFile()
	}
}

func loadFonts(override string) (*Fonts, error) {
	var tried []string
	regular, err := pickFace(override, regularCandidates, "", &tried)
	if regular == nil {
		return nil, fmt.Errorf("no usable font found (%s); install a CJK font or set the report font path: %w", strings.Join(tried, "; "), err)
	}
	if override != "" && regular.Path == override {
		return &Fonts{Regular: regular, Bold: regular, Synthetic: true}, nil
	}
	bold, _ := pickFace("", boldCandidates, regular.Path, nil)
	synthetic := bold == nil || bold.Path == regular.Path
	if synthetic && bold != nil && bold != regular {
		bold.closeFile()
	}
	return &Fonts{Regular: regular, Bold: pick(synthetic, regular, bold), Synthetic: synthetic}, nil
}

func pickFace(override string, candidates []string, skipPath string, tried *[]string) (*Face, error) {
	if override != "" {
		candidates = append([]string{override}, candidates...)
	}
	var fallback *Face
	var firstErr error
	log := func(path, msg string) {
		if tried != nil {
			*tried = append(*tried, filepath.Base(path)+": "+msg)
		}
	}
	for _, path := range candidates {
		if path == "" || path == skipPath {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			log(path, "not found")
			continue
		}
		face, err := loadFace(path)
		if err != nil {
			log(path, err.Error())
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if face.covers(probeRunes) {
			if fallback != nil {
				fallback.closeFile()
			}
			return face, nil
		}
		log(path, "no CJK coverage")
		if fallback == nil {
			fallback = face
		} else {
			face.closeFile()
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, pick(firstErr != nil, firstErr, errors.New("no candidate font file exists"))
}

func loadFace(path string) (*Face, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = file.Close()
		}
	}()
	var magic [4]byte
	n, _ := file.ReadAt(magic[:], 0)
	var f *sfnt.Font
	var buf sfnt.Buffer
	if n == 4 && string(magic[:]) == "ttcf" {
		coll, err := sfnt.ParseCollectionReaderAt(file)
		if err != nil {
			return nil, err
		}
		if coll.NumFonts() == 0 {
			return nil, errors.New("empty font collection")
		}
		idx := 0
		for i := 0; i < coll.NumFonts(); i++ {
			if cf, err := coll.Font(i); err == nil {
				if name, _ := cf.Name(&buf, sfnt.NameIDFamily); strings.Contains(strings.ToUpper(name), "SC") || strings.Contains(name, "Simplified") {
					idx = i
					break
				}
			}
		}
		if f, err = coll.Font(idx); err != nil {
			return nil, err
		}
	} else if f, err = sfnt.ParseReaderAt(file); err != nil {
		return nil, err
	}
	upem := f.UnitsPerEm()
	if upem == 0 {
		return nil, errors.New("font reports zero units per em")
	}
	family, _ := f.Name(&buf, sfnt.NameIDFamily)
	face := &Face{f: f, file: file, Path: path, Family: family, upem: float64(upem), runes: make(map[rune]glyphMetric, 512), kerns: make(map[uint64]float64, 512)}
	face.cleanup = runtime.AddCleanup(face, func(fp *os.File) { _ = fp.Close() }, file)
	for r := rune(0); r < 128; r++ {
		if gid, err := f.GlyphIndex(&buf, r); err == nil && gid != 0 {
			face.asciiGID[r], face.asciiValid[r] = gid, true
			if adv, err := f.GlyphAdvance(&buf, gid, face.ppem(), 0); err == nil {
				face.asciiAdv[r] = face.em(adv)
			}
		}
	}
	ok = true
	return face, nil
}

func (f *Face) covers(runes []rune) bool {
	var buf sfnt.Buffer
	for _, r := range runes {
		if gid, err := f.f.GlyphIndex(&buf, r); err != nil || gid == 0 {
			return false
		}
	}
	return true
}

func (f *Face) ppem() fixed.Int26_6        { return fixed.I(int(f.upem)) }
func (f *Face) em(v fixed.Int26_6) float64 { return float64(v) / (64 * f.upem) }

func (f *Face) metric(buf *sfnt.Buffer, r rune) glyphMetric {
	if uint32(r) < 128 {
		return glyphMetric{f.asciiGID[r], f.asciiAdv[r], f.asciiValid[r]}
	}
	if m, ok := cacheGet(&f.metricMu, &f.runes, r); ok {
		return m
	}
	var m glyphMetric
	if gid, err := f.f.GlyphIndex(buf, r); err == nil && gid != 0 {
		var advEm float64
		if adv, err := f.f.GlyphAdvance(buf, gid, f.ppem(), font.HintingNone); err == nil {
			advEm = f.em(adv)
		}
		m = glyphMetric{gid, advEm, true}
	}
	cachePut(&f.metricMu, &f.runes, r, m, 1024)
	return m
}

func (f *Face) kernEm(buf *sfnt.Buffer, a, b sfnt.GlyphIndex) float64 {
	pair := uint64(a)<<32 | uint64(b)
	if kv, ok := cacheGet(&f.metricMu, &f.kerns, pair); ok {
		return kv
	}
	var kv float64
	if k, err := f.f.Kern(buf, a, b, f.ppem(), font.HintingNone); err == nil {
		kv = f.em(k)
	}
	cachePut(&f.metricMu, &f.kerns, pair, kv, 1024)
	return kv
}

func (f *Face) outline(buf *sfnt.Buffer, gid sfnt.GlyphIndex) (Path, error) {
	segs, err := f.f.LoadGlyph(buf, gid, f.ppem(), nil)
	if err != nil {
		return nil, err
	}
	pt := func(p fixed.Point26_6) Point { return Point{f.em(p.X), -f.em(p.Y)} }
	var path Path
	var cur Point
	for _, seg := range segs {
		switch seg.Op {
		case sfnt.SegmentOpMoveTo:
			cur = pt(seg.Args[0])
			path.MoveTo(cur.X, cur.Y)
		case sfnt.SegmentOpLineTo:
			cur = pt(seg.Args[0])
			path.LineTo(cur.X, cur.Y)
		case sfnt.SegmentOpQuadTo:
			ctrl, end := pt(seg.Args[0]), pt(seg.Args[1])
			path.CurveTo(cur.X+2.0/3.0*(ctrl.X-cur.X), cur.Y+2.0/3.0*(ctrl.Y-cur.Y), end.X+2.0/3.0*(ctrl.X-end.X), end.Y+2.0/3.0*(ctrl.Y-end.Y), end.X, end.Y)
			cur = end
		case sfnt.SegmentOpCubeTo:
			c1, c2, end := pt(seg.Args[0]), pt(seg.Args[1]), pt(seg.Args[2])
			path.CurveTo(c1.X, c1.Y, c2.X, c2.Y, end.X, end.Y)
			cur = end
		}
	}
	return path, nil
}
