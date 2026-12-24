// Package astcheck holds repository-wide checks that are cheaper to express by
// parsing the tree than by running it. It has no non-test code on purpose: the
// checks are the deliverable.
package astcheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestNoUnreachableExports fails when an exported symbol is declared but never
// used anywhere in the module. Go's compiler only reports unused *local*
// variables, so a leftover handler, helper or method survives forever and gets
// re-read as if it were live: this is the guard for that (the frontend has the
// same check in src/exports.test.ts).
//
// A symbol only tests touch is reported separately: that is a deliberate shape
// for test hooks, and an accident for everything else.
func TestNoUnreachableExports(t *testing.T) {
	root := filepath.Join("..", "..")

	type decl struct {
		label, name, file string
	}
	var decls []decl
	usages := map[string]int{}     // name -> uses anywhere in the module
	testUsages := map[string]int{} // name -> uses inside _test.go files

	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			file, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			isTest := strings.HasSuffix(path, "_test.go")
			rel := relPath(root, path)
			// Test files declare TestXxx/BenchmarkXxx/ExampleXxx, which the
			// testing package calls reflectively — they are entry points, not
			// library surface.
			if !isTest {
				for _, name := range exportedDecls(file) {
					decls = append(decls, decl{
						label: file.Name.Name + "." + name + " (" + rel + ")",
						name:  name,
						file:  rel,
					})
				}
			}
			for name, n := range usesOnly(file) {
				usages[name] += n
				if isTest {
					testUsages[name] += n
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(decls) == 0 {
		t.Fatal("no declarations found; the walk root is wrong")
	}

	var dead, testOnly []string
	seen := map[string]bool{}
	offender := map[string]bool{}
	for _, d := range decls {
		if seen[d.label] {
			continue
		}
		seen[d.label] = true
		if usages[d.name] == 0 || (testUsages[d.name] == usages[d.name] && strings.Contains(d.file, "internal/")) {
			offender[d.label] = true
		}
		if usages[d.name] == 0 {
			if _, known := pendingRemoval[d.label]; !known {
				dead = append(dead, d.label)
			}
			continue
		}
		if testUsages[d.name] == usages[d.name] && strings.Contains(d.file, "internal/") {
			if _, known := keep[d.label]; !known {
				testOnly = append(testOnly, d.label)
			}
		}
	}
	sort.Strings(dead)
	sort.Strings(testOnly)
	if len(dead) > 0 {
		t.Errorf("exported but never used anywhere — delete it:\n  %s", strings.Join(dead, "\n  "))
	}
	if len(testOnly) > 0 {
		t.Errorf("exported but only tests use it — delete it, or keep it and add it to the keep-list with a reason:\n  %s",
			strings.Join(testOnly, "\n  "))
	}

	var stale []string
	for label := range pendingRemoval {
		if !offender[label] {
			stale = append(stale, label)
		}
	}
	for label := range keep {
		if !offender[label] {
			stale = append(stale, label)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("listed as dead but no longer is — remove from the list:\n  %s", strings.Join(stale, "\n  "))
	}
	t.Logf("dead-export baseline: %d to delete, %d kept with a reason", len(pendingRemoval), len(keep))
}

// The sweep starts from a baseline: these symbols are dead, they are known, and
// they are listed to be deleted next. Anything NOT listed fails the test, so new
// unreachable code cannot land, and a listed symbol that stops offending must be
// removed from the list (the test says so) so the baseline cannot rot into an
// excuse that never expires.
var (
	// Symbols with NO usage anywhere — not even a test. Normally "delete it",
	// so an entry here needs a reason that outweighs that, and the list cannot
	// rot: a listed symbol that stops being unreachable fails the test below.
	pendingRemoval = map[string]string{
		"doctime.MarshalJSON (internal/doctime/instant.go)": "encoding/json hook: Marshal calls it through the json.Marshaler interface, so no line in the tree names it. It is the type's WIRE FORMAT (Unix milliseconds, or null when unset) and deleting it would silently downgrade Instant to a struct dump.",
		"store.MarshalJSON (internal/store/archive.go)":     "encoding/json hook on ArchiveCell: json.Marshal calls it by interface; it defines the manifest's typed-cell wire format.",
	}

	// A method that exists because a stdlib mechanism calls it by reflection
	// (errors.Is/As, http.ResponseController, encoding/json, database/sql) is
	// live even though no line names it, and a documented test seam is live for
	// the suite that owns it.
	keep = map[string]string{
		"model.EvalConditionMap (internal/payload/model/condition_eval.go)": "reference condition evaluator used to assert shared ConditionNode truth-table vectors",
		"build.DecodeConfigBlock (internal/payload/build/program.go)":       "test/dev decoder used to verify AGCF resource round-trips and tamper detection",
		"proto.SealRandom (internal/payload/proto/protocol.go)":             "test client envelope sealer used by telemetry/e2e contract tests",
		"proto.EncodeArtifactBody (internal/payload/proto/protocol.go)":     "reference frame encoder mirroring the C++ runtime; exercised by contract tests",
		"proto.EncodeInnerFrame (internal/payload/proto/protocol.go)":       "reference inner-frame encoder mirroring the C++ runtime; exercised by contract tests",
		"crypto.BeaconPublicKeyHex (internal/crypto/crypto.go)":             "legacy RSA helper retained for crypto package tests and migration diagnostics",
		"crypto.EnsureBeaconKeyPair (internal/crypto/crypto.go)":            "legacy key helper retained for crypto package tests and migration diagnostics",
		"mailer.Unwrap (internal/service/mailer/message.go)":                "error-chain hook: errors.Is/As walk it, nothing calls it by name",
		"middleware.Unwrap (internal/api/middleware/logger.go)":             "http.ResponseController hook: the stdlib unwraps it",
		"api.Unwrap (internal/api/server_routes.go)":                        "http.ResponseController hook: statusCaptureWriter unwraps it for SetWriteDeadline/Flush",
		"shared.Unwrap (internal/api/shared/commandid.go)":                  "http.ResponseController hook: handlers wrapped by commandRecorder unwrap it for SetWriteDeadline/Flush",
		"sitehost.Unwrap (internal/service/sitehost/scenario_pages.go)":     "http.ResponseController hook: the reverse proxy is served through statusRecorder and discovers Flush by unwrapping it",
		"report.GlyphCount (internal/report/pdf.go)":                        "test seam: asserts one outline per glyph is shared across sizes and colours",
		"store.UnmarshalJSON (internal/store/archive.go)":                   "encoding/json hook on ArchiveCell: json.Unmarshal calls it by interface; the only by-name mention is another package's test of the same method name, so the name-based sweep sees it as test-only",
		"dto.UnmarshalJSON (internal/api/dto/jsontext.go)":                  "encoding/json hook on JSONText: json.Unmarshal calls it through json.Unmarshaler so JSON-string fields also accept native JSON objects/arrays",
		"logutil.Default (internal/logutil/logutil.go)":                     "test seam: a capturing logger has to be restored, and SetDefault without a getter would leave every later test in the process writing into the capture",
		"mcp.Tools (internal/mcp/server.go)":                                "test seam: the registry guard test walks the full tool list; production consumers go through tools/list, which must not become a second registry",

		// doctime.Instant is a codec, so UnmarshalJSON is reached by interface
		// rather than by name.
		"doctime.UnmarshalJSON (internal/doctime/instant.go)": "encoding/json hook: Unmarshal calls it through the json.Unmarshaler interface",
	}
)

func relPath(root, path string) string {
	if r, err := filepath.Rel(root, path); err == nil {
		return filepath.ToSlash(r)
	}
	return path
}

// exportedDecls returns the exported names a file declares, including methods
// on exported and unexported receivers alike: a method nobody calls is just as
// dead wherever it hangs.
func exportedDecls(file *ast.File) []string {
	var out []string
	for _, node := range file.Decls {
		switch d := node.(type) {
		case *ast.FuncDecl:
			if d.Name.IsExported() {
				out = append(out, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name.IsExported() {
						out = append(out, s.Name.Name)
					}
				case *ast.ValueSpec:
					for _, n := range s.Names {
						if n.IsExported() {
							out = append(out, n.Name)
						}
					}
				}
			}
		}
	}
	return out
}

// usesOnly counts identifier mentions that are not declarations: a local
// variable, a parameter, a struct field or a receiver name tells us nothing
// about whether a symbolic is reachable.
func usesOnly(file *ast.File) map[string]int {
	declared := map[*ast.Ident]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncDecl:
			declared[n.Name] = true
		case *ast.TypeSpec:
			declared[n.Name] = true
		case *ast.ValueSpec:
			for _, id := range n.Names {
				declared[id] = true
			}
		case *ast.Field:
			for _, id := range n.Names {
				declared[id] = true
			}
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, lhs := range n.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						declared[id] = true
					}
				}
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				for _, side := range []ast.Expr{n.Key, n.Value} {
					if id, ok := side.(*ast.Ident); ok {
						declared[id] = true
					}
				}
			}
		}
		return true
	})

	out := map[string]int{}
	ast.Inspect(file, func(node ast.Node) bool {
		id, ok := node.(*ast.Ident)
		if !ok || declared[id] || id.Name == "_" || id.Name == "" {
			return true
		}
		out[id.Name]++
		return true
	})
	return out
}
