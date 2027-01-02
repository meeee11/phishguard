// Package astcheck holds repository-wide static checks powered by go/types.
// It has no non-test code on purpose: the checks are the deliverable.
package astcheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type goListPkg struct {
	ImportPath   string
	Name         string
	Dir          string
	Export       string
	Standard     bool
	GoFiles      []string
	TestGoFiles  []string
	XTestGoFiles []string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

// TestNoUnreachableSymbols uses go/types across the full module to verify that
// every non-test exported symbol (func/method/type/var/const) and unexported
// package-level function/method is genuinely referenced by symbol identity —
// closing the name-collision and unexported-dead-code blind spots of flat AST
// identifier counting.
func TestNoUnreachableSymbols(t *testing.T) {
	root := filepath.Join("..", "..")
	absRoot, err := filepath.Abs(root)
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}

	// Ask `go list -deps -export -json` for package layout and compiled export
	// data of external/stdlib dependencies (fast with warm build cache).
	cmd := exec.Command("go", "list", "-deps", "-export", "-test", "-json", "./cmd/...", "./internal/...", "./pkg/...")
	cmd.Dir = absRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list failed: %v\n%s", err, stderr.String())
	}

	exportPaths := map[string]string{}
	localPkgs := map[string]*goListPkg{}
	dec := json.NewDecoder(&stdout)
	for {
		var p goListPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("decode go list: %v", err)
		}
		if p.Export != "" {
			exportPaths[p.ImportPath] = p.Export
		}
		// Skip synthetic test-main / .test packages; keep real module packages.
		if strings.HasPrefix(p.ImportPath, "phishguard/") && !strings.HasSuffix(p.ImportPath, ".test") && !strings.Contains(p.ImportPath, " [") {
			cp := p
			localPkgs[p.ImportPath] = &cp
		}
	}
	if len(localPkgs) == 0 {
		t.Fatal("no local packages discovered")
	}

	fset := token.NewFileSet()
	gcImp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		ep, ok := exportPaths[path]
		if !ok || ep == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(ep)
	})

	checked := map[string]*types.Package{}
	prodUses := map[types.Object]int{}
	testUses := map[types.Object]int{}
	allInterfaces := []*types.Interface{}
	seenIfaces := map[*types.Interface]bool{}

	recordInterface := func(t types.Type) {
		if iface, ok := t.Underlying().(*types.Interface); ok && iface.NumMethods() > 0 && !seenIfaces[iface] {
			seenIfaces[iface] = true
			allInterfaces = append(allInterfaces, iface)
		}
	}
	collectInterfacesFromPkg := func(pkg *types.Package) {
		if pkg == nil {
			return
		}
		scope := pkg.Scope()
		for _, name := range scope.Names() {
			if tn, ok := scope.Lookup(name).(*types.TypeName); ok {
				recordInterface(tn.Type())
			}
		}
	}

	var checkPkg func(importPath string) (*types.Package, error)
	var imp types.Importer = importerFunc(func(path string) (*types.Package, error) {
		if _, isLocal := localPkgs[path]; isLocal {
			return checkPkg(path)
		}
		pkg, err := gcImp.Import(path)
		if err == nil {
			collectInterfacesFromPkg(pkg)
		}
		return pkg, err
	})

	recordInfo := func(info *types.Info, isTestFile func(pos token.Pos) bool) {
		addUse := func(obj types.Object, pos token.Pos) {
			if obj == nil {
				return
			}
			// Normalize generic instantiations back to origin declarations.
			if fn, ok := obj.(*types.Func); ok {
				obj = fn.Origin()
			}
			if isTestFile(pos) {
				testUses[obj]++
			} else {
				prodUses[obj]++
			}
		}
		for id, obj := range info.Uses {
			addUse(obj, id.Pos())
		}
		for selExpr, sel := range info.Selections {
			addUse(sel.Obj(), selExpr.Pos())
		}
		for _, tv := range info.Types {
			if tv.Type != nil {
				recordInterface(tv.Type)
			}
		}
	}

	parseDirFiles := func(dir string, names []string) ([]*ast.File, error) {
		out := make([]*ast.File, 0, len(names))
		for _, name := range names {
			f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
		return out, nil
	}

	type checkedLocal struct {
		lp        *goListPkg
		pkg       *types.Package
		prodFiles []*ast.File
	}
	checkedLocals := map[string]*checkedLocal{}

	checkPkg = func(importPath string) (*types.Package, error) {
		if pkg, ok := checked[importPath]; ok {
			return pkg, nil
		}
		lp := localPkgs[importPath]
		files, err := parseDirFiles(lp.Dir, lp.GoFiles)
		if err != nil {
			return nil, err
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		cfg := types.Config{Importer: imp}
		pkg, err := cfg.Check(importPath, fset, files, info)
		if err != nil {
			return nil, fmt.Errorf("typecheck %s: %w", importPath, err)
		}
		checked[importPath] = pkg
		checkedLocals[importPath] = &checkedLocal{lp: lp, pkg: pkg, prodFiles: files}
		collectInterfacesFromPkg(pkg)
		recordInfo(info, func(token.Pos) bool { return false })
		return pkg, nil
	}

	// 1. Typecheck all production local packages in deterministic order.
	paths := make([]string, 0, len(localPkgs))
	for p := range localPkgs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if _, err := checkPkg(p); err != nil {
			t.Fatalf("check %s: %v", p, err)
		}
	}

	// 2. Also typecheck in-package TestGoFiles & external XTestGoFiles so test
	// references are recorded accurately against the same types.Object instances
	// (matching external refs directly, and in-package test refs by pkg+name+recv).
	inPkgTestUsed := map[string]bool{}
	symKey := func(obj types.Object) string {
		pkgPath := ""
		if obj.Pkg() != nil {
			pkgPath = obj.Pkg().Path()
		}
		if fn, ok := obj.(*types.Func); ok {
			sig := fn.Type().(*types.Signature)
			if recv := sig.Recv(); recv != nil {
				rt := recv.Type()
				if ptr, ok := rt.(*types.Pointer); ok {
					rt = ptr.Elem()
				}
				if named, ok := rt.(*types.Named); ok {
					return pkgPath + "." + named.Obj().Name() + "." + fn.Name()
				}
			}
		}
		return pkgPath + "." + obj.Name()
	}

	for _, p := range paths {
		cl := checkedLocals[p]
		lp := cl.lp
		if len(lp.TestGoFiles) > 0 {
			testFiles, err := parseDirFiles(lp.Dir, lp.TestGoFiles)
			if err != nil {
				t.Fatalf("parse tests %s: %v", p, err)
			}
			// Re-parse prod files cleanly for combined package test typecheck
			prodFiles, err := parseDirFiles(lp.Dir, lp.GoFiles)
			if err != nil {
				t.Fatalf("reparse prod %s: %v", p, err)
			}
			testFileSet := map[*token.File]bool{}
			for _, tf := range testFiles {
				testFileSet[fset.File(tf.Pos())] = true
			}
			info := &types.Info{
				Uses:       map[*ast.Ident]types.Object{},
				Selections: map[*ast.SelectorExpr]*types.Selection{},
			}
			cfg := types.Config{Importer: imp}
			if _, err := cfg.Check(p, fset, append(prodFiles, testFiles...), info); err != nil {
				t.Fatalf("typecheck tests %s: %v", p, err)
			}
			for id, obj := range info.Uses {
				if obj == nil || !testFileSet[fset.File(id.Pos())] {
					continue
				}
				if fn, ok := obj.(*types.Func); ok {
					obj = fn.Origin()
				}
				inPkgTestUsed[symKey(obj)] = true
			}
			for selExpr, sel := range info.Selections {
				if !testFileSet[fset.File(selExpr.Pos())] {
					continue
				}
				obj := sel.Obj()
				if fn, ok := obj.(*types.Func); ok {
					obj = fn.Origin()
				}
				inPkgTestUsed[symKey(obj)] = true
			}
		}
		if len(lp.XTestGoFiles) > 0 {
			xFiles, err := parseDirFiles(lp.Dir, lp.XTestGoFiles)
			if err != nil {
				t.Fatalf("parse xtests %s: %v", p, err)
			}
			info := &types.Info{
				Uses:       map[*ast.Ident]types.Object{},
				Selections: map[*ast.SelectorExpr]*types.Selection{},
			}
			cfg := types.Config{Importer: imp}
			if _, err := cfg.Check(p+"_test", fset, xFiles, info); err != nil {
				t.Fatalf("typecheck xtests %s: %v", p, err)
			}
			recordInfo(info, func(token.Pos) bool { return true })
		}
	}

	// Build stdlib/reflection interface method sets for automatic interface-hook detection.
	stdInterfaceHooks := map[string]bool{
		"Error": true, "String": true, "GoString": true,
		"MarshalJSON": true, "UnmarshalJSON": true, "MarshalText": true, "UnmarshalText": true,
		"Scan": true, "Value": true, "Unwrap": true, "Is": true, "As": true,
		"ServeHTTP": true, "Flush": true, "Hijack": true, "ReadFrom": true,
		"Read": true, "Write": true, "Close": true,
		"Len": true, "Less": true, "Swap": true,
	}

	// Helper: reports whether concrete method `fn` implements any method of any
	// interface whose method name matches AND which appears in the module or stdlib.
	implementsAnyInterface := func(fn *types.Func) bool {
		sig := fn.Type().(*types.Signature)
		recv := sig.Recv()
		if recv == nil {
			return false
		}
		if stdInterfaceHooks[fn.Name()] {
			return true
		}
		rt := recv.Type()
		ptrRT := rt
		if _, isPtr := rt.(*types.Pointer); !isPtr {
			ptrRT = types.NewPointer(rt)
		}
		for _, iface := range allInterfaces {
			hasMethod := false
			for i := 0; i < iface.NumMethods(); i++ {
				if iface.Method(i).Name() == fn.Name() {
					hasMethod = true
					break
				}
			}
			if !hasMethod {
				continue
			}
			if types.Implements(rt, iface) || types.Implements(ptrRT, iface) {
				return true
			}
		}
		return false
	}

	// 3. Audit every declared exported symbol AND every unexported func/method
	// in non-test local files.
	var deadExports, testOnlyExports, deadUnexported []string
	seenKeep := map[string]bool{}

	for _, p := range paths {
		cl := checkedLocals[p]
		pkg := cl.pkg
		scope := pkg.Scope()

		checkObj := func(obj types.Object) {
			pos := fset.Position(obj.Pos())
			rel := relPath(absRoot, pos.Filename)
			if strings.HasSuffix(rel, "_test.go") {
				return
			}
			name := obj.Name()
			if name == "_" || name == "main" || name == "init" {
				return
			}
			fn, isFunc := obj.(*types.Func)
			isMethod := isFunc && fn.Type().(*types.Signature).Recv() != nil

			// Only check unexported functions/methods (not unexported consts/vars/types
			// which are often iota sentinels or private helper fields/types).
			if !obj.Exported() {
				if !isFunc {
					return
				}
				if isMethod && implementsAnyInterface(fn) {
					return
				}
				pCount := prodUses[obj]
				tCount := testUses[obj]
				if inPkgTestUsed[symKey(obj)] {
					tCount++
				}
				if pCount == 0 && tCount == 0 {
					deadUnexported = append(deadUnexported, fmt.Sprintf("%s (%s:%d)", symKey(obj), rel, pos.Line))
				}
				return
			}

			// Exported symbol check
			if isMethod && implementsAnyInterface(fn) {
				return
			}
			pCount := prodUses[obj]
			tCount := testUses[obj]
			if inPkgTestUsed[symKey(obj)] {
				tCount++
			}
			label := pkg.Name() + "." + name + " (" + rel + ")"
			if isMethod {
				if recv := fn.Type().(*types.Signature).Recv(); recv != nil {
					rt := recv.Type()
					if ptr, ok := rt.(*types.Pointer); ok {
						rt = ptr.Elem()
					}
					if named, ok := rt.(*types.Named); ok {
						label = pkg.Name() + "." + named.Obj().Name() + "." + name + " (" + rel + ")"
					}
				}
			}

			if pCount == 0 && tCount == 0 {
				deadExports = append(deadExports, label)
				return
			}
			if pCount == 0 && tCount > 0 && strings.Contains(rel, "internal/") {
				if _, ok := keepTestOnly[label]; ok {
					seenKeep[label] = true
				} else {
					testOnlyExports = append(testOnlyExports, label)
				}
			}
		}

		for _, name := range scope.Names() {
			obj := scope.Lookup(name)
			checkObj(obj)
			if tn, ok := obj.(*types.TypeName); ok {
				if named, ok := tn.Type().(*types.Named); ok {
					for i := 0; i < named.NumMethods(); i++ {
						checkObj(named.Method(i))
					}
				}
			}
		}
	}

	sort.Strings(deadExports)
	sort.Strings(testOnlyExports)
	sort.Strings(deadUnexported)

	if len(deadExports) > 0 {
		t.Errorf("exported symbol has zero references (go/types) — delete it:\n  %s", strings.Join(deadExports, "\n  "))
	}
	if len(testOnlyExports) > 0 {
		t.Errorf("exported symbol is only referenced by tests — delete it or document in keepTestOnly:\n  %s", strings.Join(testOnlyExports, "\n  "))
	}
	if len(deadUnexported) > 0 {
		t.Errorf("unexported func/method has zero references — delete it:\n  %s", strings.Join(deadUnexported, "\n  "))
	}

	var stale []string
	for label := range keepTestOnly {
		if !seenKeep[label] {
			stale = append(stale, label)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("keepTestOnly entry is no longer test-only — remove it:\n  %s", strings.Join(stale, "\n  "))
	}
	t.Logf("go/types dead-symbol audit: %d local packages checked, %d documented test seams", len(localPkgs), len(keepTestOnly))
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

// Documented test seams under internal/ that exist solely for test harnesses.
var keepTestOnly = map[string]string{
	"build.DecodeConfigBlock (internal/payload/build/program.go)":   "test/dev decoder used to verify AGCF resource round-trips and tamper detection",
	"proto.SealRandom (internal/payload/proto/protocol.go)":         "test client envelope sealer used by telemetry/e2e contract tests",
	"proto.EncodeArtifactBody (internal/payload/proto/protocol.go)": "reference frame encoder mirroring the C++ runtime; exercised by contract tests",
	"proto.EncodeInnerFrame (internal/payload/proto/protocol.go)":   "reference inner-frame encoder mirroring the C++ runtime; exercised by contract tests",
	"report.pdfSink.GlyphCount (internal/report/pdf.go)":            "test seam: asserts one outline per glyph is shared across sizes and colours",
	"logutil.Default (internal/logutil/logutil.go)":                 "test seam: restores capturing logger after SetDefault in tests",
	"mcp.Server.Tools (internal/mcp/server.go)":                     "test seam: enumerates registered MCP tools for schema/route contract tests",
	"ratelimit.Map.Cap (internal/ratelimit/ratelimit.go)":           "test seam: asserts configured entry cap in rate-limiter unit tests",
	"sqlite.Store.DB (internal/store/sqlite/infra.go)":              "test seam: exposes underlying *sql.DB for SQLite store integration assertions",
}

func relPath(root, path string) string {
	if r, err := filepath.Rel(root, path); err == nil {
		return filepath.ToSlash(r)
	}
	return path
}
