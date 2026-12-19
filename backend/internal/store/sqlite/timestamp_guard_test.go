package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestNoStringOperationsOnIntegerTimestamps scans every raw SQL literal across
// internal/**/*.go against the live migrated schema to catch silent string ops
// (substr, julianday, date, COALESCE(,”), quoted comparisons) on INTEGER timestamps.
func TestNoStringOperationsOnIntegerTimestamps(t *testing.T) {
	ctx := context.Background()
	db, err := OpenSQLiteAndMigrate(ctx, "file:"+filepath.Join(t.TempDir(), "guard.db"))
	mustOK(t, err)
	t.Cleanup(func() { _ = db.Close() })

	intCols, textCols, pairs := timestampColumnsByType(t, ctx, db)
	if len(intCols) == 0 {
		t.Fatal("no integer timestamp columns found")
	}
	t.Logf("checking %d integer timestamp column(s) across %d table(s)", len(intCols), pairs)

	type violation struct {
		file, text, why string
		line            int
	}
	var found []violation
	for _, file := range timestampQueryFiles(t) {
		raw, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		mustOK(t, err)
		src := string(raw)
		aliases := tableAliases(src)
		for _, lit := range sqlLiterals(src) {
			stmtTables := statementTables(lit.text)
			for i, line := range strings.Split(lit.text, "\n") {
				if tr := strings.TrimSpace(line); strings.HasPrefix(tr, "//") || strings.HasPrefix(tr, "--") {
					continue
				}
				for col := range intCols {
					if refersToTextTable(line, col, aliases, textCols, stmtTables) {
						continue
					}
					if why := stringOperationOn(line, col); why != "" {
						found = append(found, violation{filepath.Base(file), strings.TrimSpace(line), why, lit.firstLine + i})
					}
				}
				for alias, origin := range cteTimestampColumns(lit.text, intCols) {
					if why := stringOperationOn(line, alias); why != "" {
						found = append(found, violation{filepath.Base(file), strings.TrimSpace(line),
							why + " (CTE output " + alias + " from INTEGER " + origin + ")", lit.firstLine + i})
					}
				}
			}
		}
	}
	if len(found) > 0 {
		var b strings.Builder
		b.WriteString("integer timestamp column(s) treated as text:\n")
		for _, v := range found {
			b.WriteString("  " + v.file + ":" + strconv.Itoa(v.line) + "  " + v.why + "\n      " + v.text + "\n")
		}
		t.Fatal(b.String())
	}
}

type sqlLiteral struct {
	text      string
	firstLine int
}

func sqlLiterals(src string) []sqlLiteral {
	var out []sqlLiteral
	line := 1
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '\n':
			line++
		case '`':
			end := strings.IndexByte(src[i+1:], '`')
			if end < 0 {
				return out
			}
			body := src[i+1 : i+1+end]
			out = append(out, sqlLiteral{body, line})
			line += strings.Count(body, "\n")
			i += end + 1
		}
	}
	return out
}

var sqlKeywords = map[string]bool{
	"WHERE": true, "ORDER": true, "GROUP": true, "LIMIT": true, "ON": true,
	"LEFT": true, "RIGHT": true, "INNER": true, "OUTER": true, "JOIN": true,
	"SET": true, "VALUES": true, "AND": true, "OR": true, "UNION": true,
	"HAVING": true, "SELECT": true, "RETURNING": true, "AS": true,
}

func tableAliases(src string) map[string]string {
	re := regexp.MustCompile(`(?i)\b(?:FROM|JOIN|INTO|UPDATE)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:AS\s+)?([A-Za-z_][A-Za-z0-9_]*)`)
	aliases := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		if !sqlKeywords[strings.ToUpper(m[2])] {
			aliases[m[2]] = m[1]
		}
	}
	return aliases
}

func refersToTextTable(line, col string, aliases map[string]string, textCols map[string]map[string]bool, stmtTables []string) bool {
	qualified := regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\.` + regexp.QuoteMeta(col) + `\b`)
	var tables []string
	for _, m := range qualified.FindAllStringSubmatch(line, -1) {
		if resolved, ok := aliases[m[1]]; ok {
			tables = append(tables, resolved)
		}
	}
	if len(tables) == 0 {
		tables = stmtTables
	}
	if len(tables) == 0 {
		return false
	}
	for _, table := range tables {
		if !textCols[table][col] && !(table == "" && textCols[""][col]) {
			return false
		}
	}
	return true
}

func statementTables(stmt string) []string {
	re := regexp.MustCompile(`(?i)\b(?:FROM|JOIN|INTO|UPDATE)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllStringSubmatch(stmt, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

func timestampColumnsByType(t *testing.T, ctx context.Context, db *sql.DB) (map[string]bool, map[string]map[string]bool, int) {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT m.name, p.name, p.type FROM sqlite_master m JOIN pragma_table_info(m.name) p WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' AND p.name LIKE '%_at'`)
	mustOK(t, err)
	defer rows.Close()
	intCols, qualified := map[string]bool{}, map[string]bool{}
	textCols := map[string]map[string]bool{"": {}}
	for rows.Next() {
		var table, col, declType string
		mustOK(t, rows.Scan(&table, &col, &declType))
		if strings.HasSuffix(col, "_legacy") {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(declType), "INTEGER") {
			intCols[col] = true
			qualified[table+"."+col] = true
			continue
		}
		if textCols[table] == nil {
			textCols[table] = map[string]bool{}
		}
		textCols[table][col], textCols[""][col] = true, true
	}
	mustOK(t, rows.Err())
	return intCols, textCols, len(qualified)
}

func stringOperationOn(line, col string) string {
	ref := `(?:[A-Za-z_][A-Za-z0-9_]*\.)?` + regexp.QuoteMeta(col)
	for _, p := range [][2]string{
		{`substr\(\s*` + ref + `\s*,`, "substr() over INTEGER"},
		{`julianday\(\s*` + ref + `\s*\)`, "julianday() over INTEGER"},
		{`date\(\s*` + ref + `\s*[,)]`, "date() over INTEGER"},
		{`COALESCE\(\s*(?:MIN|MAX)?\(\s*` + ref + `\s*\)\s*,\s*''\s*\)`, "COALESCE(,'') over INTEGER"},
		{ref + `\s*(?:>=|<=|<>|!=|>|<)\s*'`, "quoted literal comparison on INTEGER"},
		{`'\s*(?:>=|<=|<>|!=|>|<)\s*` + ref, "quoted literal comparison on INTEGER"},
		{ref + `\s*=\s*''`, "empty string equality on INTEGER"},
	} {
		if regexp.MustCompile(p[0]).MatchString(line) {
			return p[1]
		}
	}
	return ""
}

func timestampQueryFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	mustOK(t, filepath.Walk(filepath.Join("..", ".."), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && info.Name() == "migrations" {
			return filepath.SkipDir
		}
		if !info.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	}))
	sort.Strings(files)
	return files
}

func cteTimestampColumns(stmt string, intCols map[string]bool) map[string]string {
	re := regexp.MustCompile(`(?is)\b(?:MIN|MAX)\s*\(\s*(?:[A-Za-z_][A-Za-z0-9_]*\.)?([A-Za-z_][A-Za-z0-9_]*)\s*\)\s+AS\s+([A-Za-z_][A-Za-z0-9_]*)`)
	out := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(stmt, -1) {
		if intCols[m[1]] {
			out[m[2]] = m[1]
		}
	}
	return out
}

func TestTimestampGuardSelfChecks(t *testing.T) {
	intCols := map[string]bool{"created_at": true, "updated_at": true}
	if got := cteTimestampColumns("WITH f AS (SELECT MIN(created_at) AS at FROM campaign_events) SELECT substr(at,1,10) FROM f", intCols); got["at"] != "created_at" {
		t.Fatalf("cteTimestampColumns = %v", got)
	}
	if got := cteTimestampColumns("SELECT MAX(duration_ms) AS longest FROM campaign_events", intCols); len(got) != 0 {
		t.Fatalf("non-timestamp claimed: %v", got)
	}
	for _, bad := range []string{
		`substr(c.created_at, 1, 10)`, `julianday(created_at)`, `COALESCE(MAX(created_at), '')`, `created_at >= '2026-01-01'`, `created_at = ''`,
	} {
		if stringOperationOn(bad, "created_at") == "" {
			t.Fatalf("stringOperationOn missed %q", bad)
		}
	}
}
