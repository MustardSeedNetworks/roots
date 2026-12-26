// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// A small file that the updater goes by after a power cut has to be on the disk, with its
// name, before the next step. pkg/atomicfile sees to that, so nothing here creates a file
// itself but what is listed, with why.
func TestOnlyAtomicfileWritesTheUpdatersRecords(t *testing.T) {
	allowed := map[string]string{
		"holdRunning":   "a lock: nothing is in it",
		"openRunLock":   "a lock: what is in it is for people",
		"reserve":       "room: nothing is in it, and it is allocated before it counts",
		"copyFile":      "a copy of the data, which flushTree writes out",
		"copyProgram":   "a program, flushed before it is renamed",
		"replaceBinary": "a program, flushed before it is renamed",
		"extractMember": "a program's file, flushed before it is renamed",
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen, copied := map[string]bool{}, false
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), entry.Name(), nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if calls(fn, "copyFile") {
				copied = true
				if !calls(fn, "flushTree") {
					t.Errorf("%s: %s copies files that nothing writes out: call flushTree", entry.Name(), fn.Name.Name)
				}
			}
			ast.Inspect(fn, func(node ast.Node) bool {
				if creates(node) {
					seen[fn.Name.Name] = true
					if allowed[fn.Name.Name] == "" {
						t.Errorf("%s: %s creates a file itself; use writeFile, writePrivate or pkg/atomicfile", entry.Name(), fn.Name.Name)
					}
				}
				return true
			})
		}
	}
	if !copied {
		t.Error("nothing calls copyFile any more")
	}
	for name := range allowed {
		if !seen[name] {
			t.Errorf("%s creates no file any more: take it off the list", name)
		}
	}
}

// calls reports whether fn calls the function name of this package.
func calls(fn *ast.FuncDecl, name string) bool {
	found := false
	ast.Inspect(fn, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			called, plain := call.Fun.(*ast.Ident)
			found = found || plain && called.Name == name
		}
		return true
	})
	return found
}

// creates reports a call that can create a file.
func creates(node ast.Node) bool {
	if flag, ok := node.(*ast.SelectorExpr); ok {
		return flag.Sel.Name == "O_CREATE" || flag.Sel.Name == "O_CREAT"
	}
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return false
	}
	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch fn.Sel.Name {
	case "Create", "CreateTemp":
		return true
	case "WriteFile":
		pkg, ok := fn.X.(*ast.Ident)
		return !ok || pkg.Name != "atomicfile"
	}
	return false
}
