package csvutil

import "strings"

// SanitizeSpreadsheetCell neutralizes spreadsheet formula injection (CWE-1236)
// by prefixing a single quote when a cell starts with formula trigger characters
// (including after leading whitespace or control characters).
func SanitizeSpreadsheetCell(value string) string {
	if value == "" {
		return value
	}
	if value[0] == '\t' || value[0] == '\r' || value[0] == '\n' || value[0] == '|' {
		return "'" + value
	}
	if trimmed := strings.TrimLeft(value, " \t\r\n"); trimmed != "" && strings.IndexByte("=+-@|", trimmed[0]) >= 0 {
		return "'" + value
	}
	return value
}
