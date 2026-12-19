package astcheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoRenderedTextInInternalLogs fails when `apperr.NewInternal`'s log
// argument is produced by i18n.
//
// NewInternal(logMsg, cause) carries two different things for two different
// readers: the CLIENT gets the generic "error.internal" key (so the console
// localizes it), and the SERVER LOG gets logMsg. Rendering logMsg through i18n
// made the log follow the REQUEST language, which has two consequences, both bad:
//
//   - a deployment whose operators read Chinese produced Chinese log lines and an
//     English runbook could not grep for a failure;
//   - the log line said "创建失败" instead of naming the operation, so it was
//     neither stable nor searchable.
//
// The correct value is a stable English label — most often derived from the
// catalog key, which is already the operation's identifier. This check is what
// keeps the two channels from being re-merged: before it, 182 sites rendered
// their log message, and the pattern is easy to reintroduce because the code
// reads as if it were translating a user-facing string.
func TestNoRenderedTextInInternalLogs(t *testing.T) {
	root := filepath.Join("..", "..")

	var found []string
	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				// Only the constructors whose FIRST argument is a log message.
				switch sel.Sel.Name {
				case "NewInternal", "NewInternalWithLog":
				default:
					return true
				}
				if !rendersText(call.Args[0]) {
					return true
				}
				pos := fset.Position(call.Pos())
				rel, _ := filepath.Rel(root, pos.Filename)
				found = append(found, rel+":"+itoa(pos.Line))
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	if len(found) > 0 {
		t.Fatalf("apperr.NewInternal's log message is rendered text, so the server log follows\n"+
			"the request language and cannot be grepped. Pass a stable English label instead\n"+
			"(see logPhrase in internal/api/handler/crud):\n  %s",
			strings.Join(found, "\n  "))
	}
}

// rendersText reports whether expr is, or is built from, an i18n rendering call.
func rendersText(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "i18n" {
				switch sel.Sel.Name {
				case "T", "Tf", "TL", "Render", "RenderCtx":
					return true
				}
			}
		}
		// A concatenation or Sprintf built on a rendering call counts too: the
		// rendered text is part of the log message either way.
		for _, arg := range e.Args {
			if rendersText(arg) {
				return true
			}
		}
	case *ast.BinaryExpr:
		return rendersText(e.X) || rendersText(e.Y)
	}
	return false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
