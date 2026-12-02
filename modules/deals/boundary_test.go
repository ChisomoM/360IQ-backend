package deals_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Deals builds on ProfileIQ, CaptureIQ and ContractIQ. Those modules see deals
// only through interfaces they declare (implemented by deals.Access and wired in
// main), so the dependency runs one way and they keep working without deals.
func TestLowerModulesDoNotImportDeals(t *testing.T) {
	for _, dir := range []string{"../profiles", "../captures", "../contracts"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no Go files (%v)", dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue // tests may wire deals.Access in
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), f, src, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range parsed.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if path == "backend/modules/deals" || strings.HasPrefix(path, "backend/modules/deals/") {
					t.Errorf("%s imports %s; declare an interface there and wire deals.Access in main", f, path)
				}
			}
		}
	}
}
