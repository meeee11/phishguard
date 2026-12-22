package csvutil

import (
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

func encodeUTF16(s string, littleEndian bool) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u16)*2)
	if littleEndian {
		out[0], out[1] = 0xFF, 0xFE
		for i, v := range u16 {
			binary.LittleEndian.PutUint16(out[2+i*2:], v)
		}
	} else {
		out[0], out[1] = 0xFE, 0xFF
		for i, v := range u16 {
			binary.BigEndian.PutUint16(out[2+i*2:], v)
		}
	}
	return out
}

func TestDecodeUTF16BOM(t *testing.T) {
	want := "email\tname\r\na@example.com\t张三\r\n"
	for _, tc := range []struct {
		name string
		le   bool
	}{{"UTF-16LE", true}, {"UTF-16BE", false}} {
		got, err := Decode(encodeUTF16(want, tc.le))
		if err != nil {
			t.Fatalf("%s Decode err = %v", tc.name, err)
		}
		if got != want {
			t.Fatalf("%s Decode = %q, want %q", tc.name, got, want)
		}
	}
}

func TestParseMidFieldQuoteAndUnterminatedQuote(t *testing.T) {
	// Unquoted field containing a quote mid-field must NOT enter quote mode and swallow rows.
	input := "email,name,notes\na@example.com,O'Neil \"Bob\",5\" Monitor\nb@example.com,Alice,OK\n"
	tbl, err := Parse(input)
	if err != nil {
		t.Fatalf("Parse mid-field quote err = %v", err)
	}
	if len(tbl.Rows) != 2 {
		t.Fatalf("got %d rows, want 2 (rows=%+v)", len(tbl.Rows), tbl.Rows)
	}
	if tbl.Rows[0].Cells[1] != `O'Neil "Bob"` || tbl.Rows[0].Cells[2] != `5" Monitor` {
		t.Fatalf("unexpected row 0 cells: %+v", tbl.Rows[0].Cells)
	}
	if tbl.Rows[1].Cells[0] != "b@example.com" {
		t.Fatalf("unexpected row 1: %+v", tbl.Rows[1])
	}

	// Unterminated quoted field at EOF must fail explicitly instead of silently swallowing rows.
	unterminated := "email,name\na@example.com,\"unclosed\nb@example.com,Alice\n"
	if _, err := Parse(unterminated); err == nil || !strings.Contains(err.Error(), "unterminated quote") {
		t.Fatalf("expected unterminated quote error, got %v", err)
	}
}

func TestParseMultilineStartLineAndQuotedSniffDelimiter(t *testing.T) {
	// Quoted cell with commas and newlines in a semicolon-delimited CSV must sniff ';' and preserve start line.
	input := "email;name;notes\na@example.com;\"Smith, Bob\";\"line1,a,b\nline2,c,d\"\nb@example.com;Alice;plain\n"
	tbl, err := Parse(input)
	if err != nil {
		t.Fatalf("Parse err = %v", err)
	}
	if len(tbl.Header.Cells) != 3 || tbl.Header.Cells[0] != "email" {
		t.Fatalf("expected semicolon split header, got %+v", tbl.Header.Cells)
	}
	if len(tbl.Rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(tbl.Rows))
	}
	if tbl.Rows[0].Line != 2 {
		t.Fatalf("multiline row start line = %d, want 2", tbl.Rows[0].Line)
	}
	if tbl.Rows[1].Line != 4 {
		t.Fatalf("second row start line = %d, want 4", tbl.Rows[1].Line)
	}
}
