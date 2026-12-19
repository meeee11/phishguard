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
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// TestNoLiteralsInCustomValidators fails when a validator's Custom callback
// produces TEXT instead of naming a catalog key.
//
// The mechanism it guards is narrow and was the last hole in the i18n work:
// Validator.Custom takes a func() string, so whatever that function returns is
// used VERBATIM. By the time the Validator sees it the catalog has already been
// bypassed, and no later rendering can recover the key — which is how field-level
// messages stayed hardcoded literals while the envelope around them was fully
// keyed. CustomKey exists to fix that, and this check is what keeps it fixed.
//
// What counts as a violation: a STRING LITERAL inside a Custom(...) call whose
// text contains a non-ASCII letter. That is deliberately narrower than "contains
// no key", because there are legitimate things to return:
//
//   - "" (the "this field is valid" sentinel),
//   - an expression that is already a rendered catalog string (i18n.T(...)) or a
//     value built from one,
//   - an ASCII-only fragment, which is a format string or a join separator rather
//     than translatable prose.
//
// The non-ASCII test is the discriminator because every user-facing message in
// this project is written in Chinese in the source and translated on the way out;
// a Chinese literal returned from a validator is therefore always a message that
// escaped the catalog. It is the same signal catalog_test.go relies on to find
// hardcoded strings, applied to the one API that can hide them behind a function.
func TestNoLiteralsInCustomValidators(t *testing.T) {
	root := filepath.Join("..", "..")

	var found []string
	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			// The validator package itself defines Custom and CustomKey; its own
			// doc examples mention them.
			if strings.HasSuffix(filepath.ToSlash(path), "pkg/validator/validator.go") {
				return nil
			}
			file, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if !isCustomCall(call) {
					return true
				}
				// Walk the arguments only: the callee is a selector expression and
				// carries no message text.
				for _, arg := range call.Args {
					ast.Inspect(arg, func(inner ast.Node) bool {
						lit, ok := inner.(*ast.BasicLit)
						if !ok || lit.Kind != token.STRING {
							return true
						}
						text, uerr := strconv.Unquote(lit.Value)
						if uerr != nil {
							return true
						}
						if hasNonASCIILetter(text) {
							pos := fset.Position(lit.Pos())
							rel, _ := filepath.Rel(root, pos.Filename)
							found = append(found, rel+":"+strconv.Itoa(pos.Line)+"  "+lit.Value)
						}
						return true
					})
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	if len(found) > 0 {
		var b strings.Builder
		b.WriteString("Validator.Custom returns text, which cannot be translated once the key is gone.\n")
		b.WriteString("Use CustomKey(field, key, msg.Params{...}) with a key from the catalog instead:\n")
		for _, f := range found {
			b.WriteString("  " + f + "\n")
		}
		t.Fatal(b.String())
	}
}

// isCustomCall reports whether call is a `v.Custom(...)` invocation.
func isCustomCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	return sel.Sel != nil && sel.Sel.Name == "Custom"
}

// hasNonASCIILetter reports whether text contains a letter outside ASCII.
//
// Letters only, not any non-ASCII rune: the messages in this project are Chinese,
// but a string could legitimately contain a non-ASCII punctuation mark (a
// full-width comma in a format, say) without carrying translatable prose.
func hasNonASCIILetter(text string) bool {
	for _, r := range text {
		if r > unicode.MaxASCII && unicode.IsLetter(r) {
			return true
		}
	}
	return false
}
