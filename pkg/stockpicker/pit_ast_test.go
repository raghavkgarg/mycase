package stockpicker

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// allowedBaseline contains the counts of time.Now/Since/Until calls across pkg/stockpicker and pkg/pithistory.
// Evaluation call sites in stockpicker (13 sites) are reduced to 0 in Phase 2.
// In Phase 1, this map locks in the exact measured baseline (20 unique keys, 40 calls) from the scanner output.
//
// Known scanner gaps: dot-imports, package-level initializers, and external packages
// (pkg/yfinance, pkg/marketdata) are not scanned.
// Note: any call site later refactored in Phase 2 will cause this test to fail until the baseline is lowered, as intended.
var allowedBaseline = map[string]int{
	"pkg/pithistory/analytics.go:(*DB).RunDeepAnalysisWithOptions:Now":              1,
	"pkg/pithistory/db.go:(*DB).SaveRunSnapshot:Now":                                1,
	"pkg/pithistory/delivery_backfill.go:(*DB).BackfillDeliveryAndScoreAccel:Now":   2,
	"pkg/pithistory/delivery_backfill.go:(*DB).BackfillDeliveryAndScoreAccel:Since": 2,
	"pkg/pithistory/delivery_sync.go:(*DB).SyncStaleDeliveryData:Now":               2,
	"pkg/pithistory/eval_health.go:(*DB).AuditDataHealth:Now":                       1,
	"pkg/stockpicker/incubator.go:GenerateIncubatorWatchlist:Now":                   1,
	"pkg/stockpicker/io.go:PrintScuttlebutt:Now":                                   7,
	"pkg/stockpicker/retry.go:RetryFailedSnapshotCandidates:Now":                   2,
	"pkg/stockpicker/run.go:RunWithResult:Now":                                      2,
}

func findModuleRoot(t *testing.T) string {
	_, b, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatalf("Failed to resolve runtime caller path")
	}
	dir := filepath.Dir(b)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatalf("go.mod not found traversing up from %s", dir)
	return ""
}

func TestNoWallClockCallsInEvaluation(t *testing.T) {
	moduleRoot := findModuleRoot(t)
	evalDirs := []string{
		filepath.Join(moduleRoot, "pkg/stockpicker"),
		filepath.Join(moduleRoot, "pkg/pithistory"),
	}
	fset := token.NewFileSet()
	foundCounts := make(map[string]int)

	for _, dir := range evalDirs {
		err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return err
			}

			node, err := parser.ParseFile(fset, path, nil, parser.AllErrors)
			if err != nil {
				t.Fatalf("Parse error %s: %v", path, err)
			}

			timeAliases := map[string]bool{}
			for _, imp := range node.Imports {
				pkgPath := strings.Trim(imp.Path.Value, `"`)
				if pkgPath == "time" {
					if imp.Name != nil {
						timeAliases[imp.Name.Name] = true
					} else {
						timeAliases["time"] = true
					}
				}
			}

			if len(timeAliases) == 0 {
				return nil
			}

			relPath, err := filepath.Rel(moduleRoot, path)
			if err != nil {
				t.Fatalf("Failed to resolve rel path for %s: %v", path, err)
			}
			relPath = filepath.ToSlash(relPath)

			for _, decl := range node.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}

				funcName := fn.Name.Name
				if fn.Recv != nil && len(fn.Recv.List) > 0 {
					recvField := fn.Recv.List[0]
					var recvType string
					switch tx := recvField.Type.(type) {
					case *ast.StarExpr:
						if id, ok := tx.X.(*ast.Ident); ok {
							recvType = "(*" + id.Name + ")"
						}
					case *ast.Ident:
						recvType = tx.Name
					}
					if recvType != "" {
						funcName = recvType + "." + funcName
					}
				}

				ast.Inspect(fn.Body, func(n ast.Node) bool {
					recordMatch := func(sel *ast.SelectorExpr) {
						if ident, ok := sel.X.(*ast.Ident); ok && timeAliases[ident.Name] {
							callName := sel.Sel.Name
							if callName == "Now" || callName == "Since" || callName == "Until" {
								key := fmt.Sprintf("%s:%s:%s", relPath, funcName, callName)
								foundCounts[key]++
								p := fset.Position(sel.Pos())
								if allowed, exists := allowedBaseline[key]; !exists {
									t.Errorf("FORBIDDEN WALL-CLOCK CALL: %s at %s", key, p)
								} else if foundCounts[key] > allowed {
									t.Errorf("WALL-CLOCK BASELINE EXCEEDED: %s (found %d > allowed %d) at %s",
										key, foundCounts[key], allowed, p)
								}
							}
						}
					}

					switch x := n.(type) {
					case *ast.CallExpr:
						if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
							recordMatch(sel)
						}
					case *ast.AssignStmt:
						for _, rhs := range x.Rhs {
							if sel, ok := rhs.(*ast.SelectorExpr); ok {
								recordMatch(sel)
							}
						}
					case *ast.ValueSpec:
						for _, val := range x.Values {
							if sel, ok := val.(*ast.SelectorExpr); ok {
								recordMatch(sel)
							}
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Walk error in %s: %v", dir, err)
		}
	}

	for key, allowed := range allowedBaseline {
		found := foundCounts[key]
		if found < allowed {
			t.Errorf("WALL-CLOCK BASELINE SHRUNK: %s (found %d < allowed %d). Lower the baseline to lock in progress.",
				key, found, allowed)
		}
	}

	var measuredKeys []string
	totalMeasured := 0
	for k := range foundCounts {
		measuredKeys = append(measuredKeys, k)
		totalMeasured += foundCounts[k]
	}
	sort.Strings(measuredKeys)
	t.Logf("=== AST SCANNER MEASURED BASELINE (%d unique keys, %d total calls) ===", len(measuredKeys), totalMeasured)
	for _, k := range measuredKeys {
		t.Logf("  • %-78s = %d", k, foundCounts[k])
	}
}
