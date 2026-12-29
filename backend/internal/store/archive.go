package store

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"phishguard/internal/doctime"
)

type CampaignArchive struct {
	ArchivedAt doctime.Instant
	File       string
	Size       int64
	Summary    string
}

type ArchiveCell struct {
	Kind byte // 'n' null, 's' string, 'i' integer, 'f' float, 'b' blob
	S    string
	I    int64
	F    float64
	B    []byte
}

func NullCell() ArchiveCell           { return ArchiveCell{Kind: 'n'} }
func StringCell(s string) ArchiveCell { return ArchiveCell{Kind: 's', S: s} }
func IntCell(i int64) ArchiveCell     { return ArchiveCell{Kind: 'i', I: i} }
func FloatCell(f float64) ArchiveCell { return ArchiveCell{Kind: 'f', F: f} }
func BlobCell(b []byte) ArchiveCell   { return ArchiveCell{Kind: 'b', B: b} }

func (c ArchiveCell) Value() any {
	switch c.Kind {
	case 's':
		return c.S
	case 'i':
		return c.I
	case 'f':
		return c.F
	case 'b':
		if c.B == nil {
			return []byte{} // keep NOT NULL BLOB columns non-null on restore
		}
		return c.B
	}
	return nil
}

func (c ArchiveCell) MarshalJSON() ([]byte, error) {
	switch c.Kind {
	case 's':
		return json.Marshal([]any{"s", c.S})
	case 'i':
		return json.Marshal([]any{"i", c.I})
	case 'f':
		return json.Marshal([]any{"f", c.F})
	case 'b':
		return json.Marshal([]any{"b", base64.StdEncoding.EncodeToString(c.B)})
	default:
		return json.Marshal([]any{"n"})
	}
}

func (c *ArchiveCell) UnmarshalJSON(raw []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return fmt.Errorf("archive cell: %w", err)
	}
	if len(parts) == 0 {
		return fmt.Errorf("archive cell: empty")
	}
	var tag string
	if err := json.Unmarshal(parts[0], &tag); err != nil {
		return fmt.Errorf("archive cell tag: %w", err)
	}
	*c = ArchiveCell{Kind: 'n'}
	if len(parts) < 2 {
		return nil
	}
	switch tag {
	case "s":
		c.Kind = 's'
		return json.Unmarshal(parts[1], &c.S)
	case "i":
		c.Kind = 'i'
		return json.Unmarshal(parts[1], &c.I)
	case "f":
		c.Kind = 'f'
		return json.Unmarshal(parts[1], &c.F)
	case "b":
		c.Kind = 'b'
		var encoded string
		if err := json.Unmarshal(parts[1], &encoded); err != nil {
			return err
		}
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return fmt.Errorf("archive cell blob: %w", err)
		}
		c.B = decoded
		return nil
	}
	return fmt.Errorf("archive cell: unknown tag %q", tag)
}

type ArchiveRowIter func() (row []ArchiveCell, ok bool, err error)
