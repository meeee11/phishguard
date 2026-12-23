// Package qrcode encodes text into ISO/IEC 18004 QR symbols (byte mode, versions 1-10).
package qrcode

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"sync"
)

type Level int

const (
	LevelL Level = iota
	LevelM
	LevelQ
	LevelH
	minVersion = 1
	maxVersion = 10
)

type ecBlock struct{ ecCodewords, blocks1, data1, blocks2, data2 int }

var (
	ErrEmpty = errors.New("qrcode: empty input")
	gfExp    [256]byte
	gfLog    [256]byte
	ecTable  = [4][10]ecBlock{
		LevelL: {{7, 1, 19, 0, 0}, {10, 1, 34, 0, 0}, {15, 1, 55, 0, 0}, {20, 1, 80, 0, 0}, {26, 1, 108, 0, 0}, {18, 2, 68, 0, 0}, {20, 2, 78, 0, 0}, {24, 2, 97, 0, 0}, {30, 2, 116, 0, 0}, {18, 2, 68, 2, 69}},
		LevelM: {{10, 1, 16, 0, 0}, {16, 1, 28, 0, 0}, {26, 1, 44, 0, 0}, {18, 2, 32, 0, 0}, {24, 2, 43, 0, 0}, {16, 4, 27, 0, 0}, {18, 4, 31, 0, 0}, {22, 2, 38, 2, 39}, {22, 3, 36, 2, 37}, {26, 4, 43, 1, 44}},
		LevelQ: {{13, 1, 13, 0, 0}, {22, 1, 22, 0, 0}, {18, 2, 17, 0, 0}, {26, 2, 24, 0, 0}, {18, 2, 15, 2, 16}, {24, 4, 19, 0, 0}, {18, 2, 14, 4, 15}, {22, 4, 18, 2, 19}, {20, 4, 16, 4, 17}, {24, 6, 19, 2, 20}},
		LevelH: {{17, 1, 9, 0, 0}, {28, 1, 16, 0, 0}, {22, 2, 13, 0, 0}, {16, 4, 9, 0, 0}, {22, 2, 11, 2, 12}, {28, 4, 15, 0, 0}, {26, 4, 13, 1, 14}, {26, 4, 14, 2, 15}, {24, 4, 12, 4, 13}, {28, 6, 15, 2, 16}},
	}
	alignmentCenters = [][]int{{}, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50}}
	formatCopy1      = [15][2]int{{8, 0}, {8, 1}, {8, 2}, {8, 3}, {8, 4}, {8, 5}, {8, 7}, {8, 8}, {7, 8}, {5, 8}, {4, 8}, {3, 8}, {2, 8}, {1, 8}, {0, 8}}
	masks            = [8]func(x, y int) bool{
		func(x, y int) bool { return (x+y)%2 == 0 },
		func(x, y int) bool { return y%2 == 0 },
		func(x, y int) bool { return x%3 == 0 },
		func(x, y int) bool { return (x+y)%3 == 0 },
		func(x, y int) bool { return (y/2+x/3)%2 == 0 },
		func(x, y int) bool { return (x*y)%2+(x*y)%3 == 0 },
		func(x, y int) bool { return ((x*y)%2+(x*y)%3)%2 == 0 },
		func(x, y int) bool { return ((x+y)%2+(x*y)%3)%2 == 0 },
	}
)

func init() {
	for i, x := 0, 1; i < 255; i++ {
		gfExp[i], gfLog[byte(x)] = byte(x), byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[(int(gfLog[a])+int(gfLog[b]))%255]
}

var (
	rsGenCache sync.Map
	qrPalette  = color.Palette{color.White, color.Black}
	qrPNGPool  = &qrPNGBufferPool{}
)

type qrPNGBufferPool struct{ p sync.Pool }

func (bp *qrPNGBufferPool) Get() *png.EncoderBuffer {
	if v := bp.p.Get(); v != nil {
		return v.(*png.EncoderBuffer)
	}
	return nil
}

func (bp *qrPNGBufferPool) Put(b *png.EncoderBuffer) { bp.p.Put(b) }

func rsGenerator(ecLen int) []byte {
	if v, ok := rsGenCache.Load(ecLen); ok {
		return v.([]byte)
	}
	gen := []byte{1}
	for i := 0; i < ecLen; i++ {
		next := make([]byte, len(gen)+1)
		for j, c := range gen {
			next[j] ^= c
			next[j+1] ^= gfMul(c, gfExp[i])
		}
		gen = next
	}
	trimmed := gen[1:]
	rsGenCache.Store(ecLen, trimmed)
	return trimmed
}

func rsEncode(data []byte, ecLen int) []byte {
	gen := rsGenerator(ecLen)
	rem := make([]byte, ecLen)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		for i := 0; i < ecLen; i++ {
			rem[i] ^= gfMul(gen[i], factor)
		}
	}
	return rem
}

func (l Level) String() string {
	if l >= LevelL && l <= LevelH {
		return [...]string{"L", "M", "Q", "H"}[l]
	}
	return "H"
}

func (l Level) indicator() int {
	if l >= LevelL && l <= LevelH {
		return [...]int{1, 0, 3, 2}[l]
	}
	return 2
}

type Code struct {
	Version, Mask, Size int
	Level               Level
	modules, reserved   []bool
}

func (c *Code) Dark(x, y int) bool {
	return x >= 0 && y >= 0 && x < c.Size && y < c.Size && c.modules[y*c.Size+x]
}

func capacityBytes(v int, l Level) int {
	b := ecTable[l][v-minVersion]
	cb := 8
	if v > 9 {
		cb = 16
	}
	return ((b.blocks1*b.data1+b.blocks2*b.data2)*8 - 4 - cb) / 8
}

func MaxPayloadBytes(l Level) int { return capacityBytes(maxVersion, l) }

func Encode(text string, level Level) (*Code, error) {
	data := []byte(text)
	for v := minVersion; v <= maxVersion; v++ {
		if len(data) <= capacityBytes(v, level) {
			c := newSymbol(v, level)
			c.placeData(buildCodewords(data, v, level))
			c.selectMask()
			return c, nil
		}
	}
	return nil, fmt.Errorf("qrcode: %d bytes exceeds the %d-byte capacity of version %d at level %s",
		len(data), capacityBytes(maxVersion, level), maxVersion, level)
}

func EncodePNG(text string, level Level, scale int) ([]byte, error) {
	if text == "" {
		return nil, ErrEmpty
	}
	c, err := Encode(text, level)
	if err != nil {
		return nil, err
	}
	return c.PNG(scale)
}

func buildCodewords(data []byte, version int, level Level) []byte {
	b := ecTable[level][version-minVersion]
	total := b.blocks1*b.data1 + b.blocks2*b.data2
	var buf []byte
	nbits := 0
	put := func(val uint32, n int) {
		for i := n - 1; i >= 0; i-- {
			if nbits%8 == 0 {
				buf = append(buf, 0)
			}
			if (val>>uint(i))&1 == 1 {
				buf[nbits/8] |= 1 << uint(7-nbits%8)
			}
			nbits++
		}
	}
	cb := 8
	if version > 9 {
		cb = 16
	}
	put(0b0100, 4)
	put(uint32(len(data)), cb)
	for _, x := range data {
		put(uint32(x), 8)
	}
	if term := min(4, total*8-nbits); term > 0 {
		put(0, term)
	}
	if rem := nbits % 8; rem != 0 {
		put(0, 8-rem)
	}
	for i := 0; nbits < total*8; i++ {
		put(uint32([2]byte{0xEC, 0x11}[i&1]), 8)
	}
	type block struct{ data, ec []byte }
	blocks := make([]block, 0, b.blocks1+b.blocks2)
	off := 0
	for _, g := range [2][2]int{{b.blocks1, b.data1}, {b.blocks2, b.data2}} {
		for i := 0; i < g[0]; i++ {
			d := buf[off : off+g[1]]
			off += g[1]
			blocks = append(blocks, block{d, rsEncode(d, b.ecCodewords)})
		}
	}
	out := make([]byte, 0, total+(b.blocks1+b.blocks2)*b.ecCodewords)
	for i := 0; i < max(b.data1, b.data2); i++ {
		for _, blk := range blocks {
			if i < len(blk.data) {
				out = append(out, blk.data[i])
			}
		}
	}
	for i := 0; i < b.ecCodewords; i++ {
		for _, blk := range blocks {
			out = append(out, blk.ec[i])
		}
	}
	return out
}

func forEachFormatCell(size int, fn func(i, x, y int)) {
	for i, c := range formatCopy1 {
		fn(i, c[0], c[1])
		if i < 8 {
			fn(i, size-1-i, 8)
		} else {
			fn(i, 8, size-15+i)
		}
	}
}

func bch(data, checkBits, gen int) int {
	v := data << checkBits
	for i := checkBits + 5; i >= checkBits; i-- {
		if (v>>uint(i))&1 != 0 {
			v ^= gen << uint(i-checkBits)
		}
	}
	return data<<checkBits | v
}

func newSymbol(version int, level Level) *Code {
	size := version*4 + 17
	c := &Code{Version: version, Level: level, Size: size, modules: make([]bool, size*size), reserved: make([]bool, size*size)}
	setRes := func(x, y int, dark bool) {
		if x >= 0 && y >= 0 && x < size && y < size {
			c.modules[y*size+x], c.reserved[y*size+x] = dark, true
		}
	}
	for _, p := range [3][2]int{{0, 0}, {size - 7, 0}, {0, size - 7}} {
		for dy := -1; dy <= 7; dy++ {
			for dx := -1; dx <= 7; dx++ {
				d := max(max(dx-3, 3-dx), max(dy-3, 3-dy))
				setRes(p[0]+dx, p[1]+dy, d == 3 || d <= 1)
			}
		}
	}
	for i := 8; i < size-8; i++ {
		setRes(i, 6, i%2 == 0)
		setRes(6, i, i%2 == 0)
	}
	centers, last := alignmentCenters[version-minVersion], size-7
	for _, cy := range centers {
		for _, cx := range centers {
			if (cx == 6 && cy == 6) || (cx == last && cy == 6) || (cx == 6 && cy == last) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					setRes(cx+dx, cy+dy, max(max(dx, -dx), max(dy, -dy)) != 1)
				}
			}
		}
	}
	setRes(8, size-8, true)
	forEachFormatCell(size, func(_, x, y int) { c.reserved[y*size+x] = true })
	if version >= 7 {
		bits := bch(version, 12, 0x1F25)
		for i := 0; i < 18; i++ {
			bit, x, y := (bits>>uint(i))&1 == 1, i/3, size-11+i%3
			c.modules[y*size+x], c.modules[x*size+y] = bit, bit
		}
	}
	return c
}

func (c *Code) placeData(codewords []byte) {
	size, bitIdx, totalBits, upward := c.Size, 0, len(codewords)*8, true
	for x := size - 1; x > 0; x -= 2 {
		if x == 6 {
			x = 5
		}
		for i := 0; i < size; i++ {
			y := i
			if upward {
				y = size - 1 - i
			}
			for dx := 0; dx < 2; dx++ {
				if xx := x - dx; !c.reserved[y*size+xx] {
					c.modules[y*size+xx] = bitIdx < totalBits && codewords[bitIdx/8]&(1<<uint(7-bitIdx%8)) != 0
					bitIdx++
				}
			}
		}
		upward = !upward
	}
}

func (c *Code) selectMask() {
	apply := func(mask int) {
		fn := masks[mask]
		for y := 0; y < c.Size; y++ {
			for x := 0; x < c.Size; x++ {
				if idx := y*c.Size + x; !c.reserved[idx] && fn(x, y) {
					c.modules[idx] = !c.modules[idx]
				}
			}
		}
	}
	writeFmt := func(mask int) {
		bits := bch(c.Level.indicator()<<3|mask, 10, 0x537) ^ 0x5412
		forEachFormatCell(c.Size, func(i, x, y int) { c.modules[y*c.Size+x] = (bits>>uint(i))&1 == 1 })
	}
	best, bestPenalty := 0, -1
	for mask := 0; mask < 8; mask++ {
		apply(mask)
		writeFmt(mask)
		p := c.penalty()
		apply(mask)
		if bestPenalty < 0 || p < bestPenalty {
			best, bestPenalty = mask, p
		}
	}
	c.Mask = best
	apply(best)
	writeFmt(best)
}

func (c *Code) penalty() int {
	n, score, dark := c.Size, 0, 0
	scoreLine := func(get func(int) bool) {
		var prev bool
		run, bits := 0, 0
		for j := 0; j < n; j++ {
			cur := get(j)
			if j > 0 && cur == prev {
				run++
			} else {
				if run >= 5 {
					score += run - 2
				}
				prev, run = cur, 1
			}
			bits = (bits << 1) & 0x7FF
			if cur {
				bits |= 1
			}
			if j >= 10 && (bits == 0x5D0 || bits == 0x05D) {
				score += 40
			}
		}
		if run >= 5 {
			score += run - 2
		}
	}
	for i := 0; i < n; i++ {
		scoreLine(func(x int) bool { return c.modules[i*n+x] })
		scoreLine(func(y int) bool { return c.modules[y*n+i] })
	}
	for y := 0; y < n-1; y++ {
		for x := 0; x < n-1; x++ {
			d := c.modules[y*n+x]
			if d == c.modules[y*n+x+1] && d == c.modules[(y+1)*n+x] && d == c.modules[(y+1)*n+x+1] {
				score += 3
			}
		}
	}
	for _, m := range c.modules {
		if m {
			dark++
		}
	}
	dev := dark*100/(n*n) - 50
	return score + max(dev, -dev)/5*10
}

func (c *Code) PNG(scale int) ([]byte, error) {
	scale = max(scale, 1)
	const quiet = 4
	dim := (c.Size + quiet*2) * scale
	img := image.NewPaletted(image.Rect(0, 0, dim, dim), qrPalette)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if !c.Dark(x, y) {
				continue
			}
			x0, y0 := (x+quiet)*scale, (y+quiet)*scale
			for dy := 0; dy < scale; dy++ {
				rowOff := (y0+dy)*img.Stride + x0
				for dx := 0; dx < scale; dx++ {
					img.Pix[rowOff+dx] = 1
				}
			}
		}
	}
	var buf bytes.Buffer
	buf.Grow(dim * 2)
	enc := png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: qrPNGPool}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("qrcode: encode png: %w", err)
	}
	return buf.Bytes(), nil
}
