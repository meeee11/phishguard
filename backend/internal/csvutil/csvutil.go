package csvutil

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const MaxUploadBytes = 10 << 20

var ErrEmpty = errors.New("csv: no records")

type Row struct {
	Line  int
	Cells []string
}

type Table struct {
	Header Row
	Rows   []Row
}

func Decode(data []byte) (string, error) {
	if len(data) > MaxUploadBytes {
		return "", fmt.Errorf("csv: file exceeds %d bytes", MaxUploadBytes)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(data) {
		return string(data), nil
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data)
	if err != nil {
		return "", fmt.Errorf("csv: decode: %w", err)
	}
	return string(decoded), nil
}

func Parse(text string) (*Table, error) {
	if strings.TrimSpace(text) == "" {
		return nil, ErrEmpty
	}
	var data []Row
	for _, rec := range readAllRecords(text, sniffDelimiter(text)) {
		for _, cell := range rec.Cells {
			if strings.TrimSpace(cell) != "" {
				data = append(data, rec)
				break
			}
		}
	}
	if len(data) == 0 {
		return nil, ErrEmpty
	}
	return &Table{Header: data[0], Rows: data[1:]}, nil
}

func readAllRecords(text string, delim byte) []Row {
	var (
		out      []Row
		cells    []string
		field    strings.Builder
		inQuotes bool
	)
	line := 1
	flushField := func() { cells = append(cells, field.String()); field.Reset() }
	flushRecord := func() { flushField(); out = append(out, Row{Line: line, Cells: cells}); cells = nil }
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case inQuotes:
			if ch == '"' {
				if i+1 < len(text) && text[i+1] == '"' {
					field.WriteByte('"')
					i++
				} else {
					inQuotes = false
				}
			} else {
				if ch == '\n' {
					line++
				}
				field.WriteByte(ch)
			}
		case ch == '"':
			inQuotes = true
		case ch == delim:
			flushField()
		case ch == '\r' || ch == '\n':
			if ch == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			flushRecord()
			line++
		default:
			field.WriteByte(ch)
		}
	}
	if field.Len() > 0 || cells != nil {
		flushRecord()
	}
	return out
}

func sniffDelimiter(text string) byte {
	var lines []string
	for s := text; len(s) > 0 && len(lines) < 20; {
		ln, rest, _ := strings.Cut(s, "\n")
		s = rest
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, strings.TrimSuffix(ln, "\r"))
		}
	}
	best, bestScore := byte(','), -1.0
	for _, delim := range []byte{',', ';', '\t'} {
		if len(lines) == 0 {
			break
		}
		sum, counts := 0, make([]int, len(lines))
		for i, ln := range lines {
			counts[i] = strings.Count(ln, string(delim))
			sum += counts[i]
		}
		mean := float64(sum) / float64(len(counts))
		if mean == 0 {
			continue
		}
		variance := 0.0
		for _, c := range counts {
			d := float64(c) - mean
			variance += d * d
		}
		if score := mean - variance/float64(len(counts)); score > bestScore {
			bestScore, best = score, delim
		}
	}
	return best
}
