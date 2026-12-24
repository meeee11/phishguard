package artifactbuild

import (
	"encoding/binary"
	"fmt"
	"path"
	"strings"
	"unicode/utf16"
)

// BuildLNK creates a minimal MS-SHLLINK (.lnk) Shortcut targeting a path
// relative to the shortcut's own location. It intentionally omits
// LinkTargetIDList so the same package can be extracted to any directory;
// Explorer resolves the relative path against the .lnk location.
//
// When relativeTarget is empty an absolute target must be supplied.
func BuildLNK(relativeTarget, absoluteTarget, description, arguments, workingDir string) ([]byte, error) {
	if relativeTarget == "" && absoluteTarget == "" {
		return nil, fmt.Errorf("lnk: target is required")
	}
	target := relativeTarget
	if target == "" {
		target = absoluteTarget
	}
	const (
		flagHasName       = 0x00000004
		flagHasRelative   = 0x00000008
		flagHasWorkingDir = 0x00000010
		flagHasArguments  = 0x00000020
		flagHasIcon       = 0x00000040
		flagIsUnicode     = 0x00000080
	)
	flags := uint32(flagHasRelative | flagIsUnicode)
	if description != "" {
		flags |= flagHasName
	}
	if workingDir != "" {
		flags |= flagHasWorkingDir
	}
	if arguments != "" {
		flags |= flagHasArguments
	}
	_ = flagHasIcon

	var buf []byte
	appendU32 := func(v uint32) {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		buf = append(buf, b[:]...)
	}
	appendU16 := func(v uint16) {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		buf = append(buf, b[:]...)
	}
	appendString := func(s string) {
		if s == "" {
			return
		}
		u := utf16.Encode([]rune(s))
		appendU16(uint16(len(u)))
		for _, ch := range u {
			appendU16(ch)
		}
	}

	// ShellLinkHeader (76 bytes)
	appendU32(0x0000004C) // HeaderSize
	buf = append(buf,
		0x01, 0x14, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46) // LinkCLSID
	appendU32(flags)
	appendU32(0x00000020) // FileAttributes = ARCHIVE
	appendU32(0)          // CreationTime low
	appendU32(0)          // CreationTime high
	appendU32(0)          // AccessTime low
	appendU32(0)          // AccessTime high
	appendU32(0)          // WriteTime low
	appendU32(0)          // WriteTime high
	appendU32(0)          // FileSize
	appendU32(0)          // IconIndex
	appendU32(1)          // ShowCommand = SW_SHOWNORMAL
	appendU16(0)          // HotKey
	appendU16(0)          // Reserved1
	appendU32(0)          // Reserved2
	appendU32(0)          // Reserved3
	if len(buf) != 76 {
		return nil, fmt.Errorf("lnk: internal header size %d", len(buf))
	}
	if flags&flagHasName != 0 {
		appendString(description)
	}
	if flags&flagHasRelative != 0 {
		appendString(target)
	}
	if flags&flagHasWorkingDir != 0 {
		appendString(workingDir)
	}
	if flags&flagHasArguments != 0 {
		appendString(arguments)
	}
	return buf, nil
}

// RelativeLNKTarget computes a Windows-style relative target from the .lnk
// directory to the target file. Both paths are slash-separated package paths.
func RelativeLNKTarget(linkPath, targetPath string) string {
	linkDir := path.Dir(linkPath)
	if linkDir == "." || linkDir == "/" {
		linkDir = ""
	}
	rel := relPathSlash(linkDir, targetPath)
	rel = strings.ReplaceAll(rel, "/", "\\")
	if !strings.HasPrefix(rel, "\\") && !strings.HasPrefix(rel, "..") && !strings.Contains(rel, ":") {
		rel = ".\\" + rel
	}
	return rel
}

func relPathSlash(fromDir, target string) string {
	from := []string{}
	if fromDir != "" && fromDir != "." && fromDir != "/" {
		for _, p := range strings.Split(strings.Trim(fromDir, "/"), "/") {
			if p != "" {
				from = append(from, p)
			}
		}
	}
	to := []string{}
	for _, p := range strings.Split(strings.Trim(target, "/"), "/") {
		if p != "" {
			to = append(to, p)
		}
	}
	common := 0
	for common < len(from) && common < len(to) && from[common] == to[common] {
		common++
	}
	parts := make([]string, 0, (len(from)-common)+(len(to)-common))
	for i := common; i < len(from); i++ {
		parts = append(parts, "..")
	}
	parts = append(parts, to[common:]...)
	if len(parts) == 0 {
		return ""
	}
	return path.Join(parts...)
}
