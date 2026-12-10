package safego

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryGoroutineSurvivesAPanic(t *testing.T) {
	var bad []string
	for _, root := range []string{"../../../internal", "../../../pkg", "../../../../harness/internal"} {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			if strings.Contains(path, "platform/safego/") || strings.Contains(path, "harness/safego/") {
				return nil
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				g, ok := n.(*ast.GoStmt)
				if !ok {
					return true
				}
				if lit, ok := g.Call.Fun.(*ast.FuncLit); ok && recoversFirst(lit.Body) {
					return true
				}
				if sel, ok := g.Call.Fun.(*ast.SelectorExpr); ok {
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == "safego" && sel.Sel.Name == "Run" {
						return true
					}
				}
				bad = append(bad, fset.Position(g.Pos()).String())
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("a panic in one of these goroutines stops the whole process, and every session with it; start them with safego.Go, or open the function with defer safego.Recover:\n%s", strings.Join(bad, "\n"))
	}
}

func recoversFirst(body *ast.BlockStmt) bool {
	if body == nil || len(body.List) == 0 {
		return false
	}
	d, ok := body.List[0].(*ast.DeferStmt)
	if !ok {
		return false
	}
	if sel, ok := d.Call.Fun.(*ast.SelectorExpr); ok {
		if x, ok := sel.X.(*ast.Ident); ok && x.Name == "safego" && strings.HasPrefix(sel.Sel.Name, "Recover") {
			return true
		}
	}
	found := false
	if lit, ok := d.Call.Fun.(*ast.FuncLit); ok {
		ast.Inspect(lit, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "recover" {
					found = true
				}
			}
			return true
		})
	}
	return found
}
