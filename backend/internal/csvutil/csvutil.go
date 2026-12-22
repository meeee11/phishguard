package csvutil

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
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
	if len(data) >= 2 && ((data[0] == 0xFF && data[1] == 0xFE) || (data[0] == 0xFE && data[1] == 0xFF)) {
		order := unicode.LittleEndian
		if data[0] == 0xFE && data[1] == 0xFF {
			order = unicode.BigEndian
		}
		decoded, err := unicode.UTF16(order, unicode.UseBOM).NewDecoder().Bytes(data)
		if err != nil {
			return "", fmt.Errorf("csv: decode utf-16: %w", err)
		}
		return string(decoded), nil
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
	records, err := readAllRecords(text, sniffDelimiter(text))
	if err != nil {
		return nil, err
	}
	var data []Row
	for _, rec := range records {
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

func readAllRecords(text string, delim byte) ([]Row, error) {
	var (
		out      []Row
		cells    []string
		field    strings.Builder
		inQuotes bool
		quoted   bool
	)
	line := 1
	recordStartLine := 1
	quoteStartLine := 1
	flushField := func() {
		cells = append(cells, field.String())
		field.Reset()
		quoted = false
	}
	flushRecord := func() {
		flushField()
		out = append(out, Row{Line: recordStartLine, Cells: cells})
		cells = nil
	}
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
		case ch == '"' && field.Len() == 0 && !quoted:
			inQuotes = true
			quoted = true
			quoteStartLine = line
		case ch == delim:
			flushField()
		case ch == '\r' || ch == '\n':
			if ch == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			flushRecord()
			line++
			recordStartLine = line
		default:
			field.WriteByte(ch)
		}
	}
	if inQuotes {
		return nil, fmt.Errorf("csv: unterminated quote starting at line %d", quoteStartLine)
	}
	if field.Len() > 0 || cells != nil || quoted {
		flushRecord()
	}
	return out, nil
}

// sniffDelimiter scores candidate delimiters across the first 20 logical CSV
// records while ignoring delimiters and newlines inside quoted fields.
func sniffDelimiter(text string) byte {
	var countsByDelim [3][]int
	candidates := [3]byte{',', ';', '\t'}
	var cur [3]int
	hasContent := false
	inQuotes := false
	atFieldStart := true
	records := 0
	flush := func() {
		if hasContent {
			for k := range candidates {
				countsByDelim[k] = append(countsByDelim[k], cur[k])
			}
			records++
		}
		cur = [3]int{}
		hasContent = false
		atFieldStart = true
	}
	for i := 0; i < len(text) && records < 20; i++ {
		ch := text[i]
		if inQuotes {
			if ch == '"' {
				if i+1 < len(text) && text[i+1] == '"' {
					i++
				} else {
					inQuotes = false
				}
			}
			continue
		}
		switch ch {
		case '"':
			if atFieldStart {
				inQuotes = true
				hasContent = true
				atFieldStart = false
			} else {
				hasContent = true
			}
		case '\r', '\n':
			if ch == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			flush()
		default:
			if ch != ' ' && ch != '\t' {
				hasContent = true
			}
			matched := false
			for k, d := range candidates {
				if ch == d {
					cur[k]++
					matched = true
				}
			}
			if matched {
				hasContent = true
				atFieldStart = true
			} else if ch != ' ' {
				atFieldStart = false
			}
		}
	}
	if records < 20 {
		flush()
	}
	best, bestScore := byte(','), -1.0
	for k, delim := range candidates {
		counts := countsByDelim[k]
		if len(counts) == 0 {
			continue
		}
		sum := 0
		for _, c := range counts {
			sum += c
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
