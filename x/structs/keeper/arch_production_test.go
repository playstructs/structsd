package keeper_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// keeperFuncs parses every non-test source file in the keeper package and
// returns its function declarations keyed by bare name. Methods and functions
// share the namespace on purpose: the call graph below is name-based, which
// over-approximates, and over-approximation is the safe direction for both
// tests in this file.
func keeperFuncs(t *testing.T) (map[string][]*ast.FuncDecl, map[*ast.FuncDecl]string) {
	t.Helper()

	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)

	byName := map[string][]*ast.FuncDecl{}
	fileOf := map[*ast.FuncDecl]string{}
	fset := token.NewFileSet()
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		source, err := os.ReadFile(path)
		require.NoError(t, err, "reading %s", path)
		file, err := parser.ParseFile(fset, path, source, 0)
		require.NoError(t, err, "parsing %s", path)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			byName[fn.Name.Name] = append(byName[fn.Name.Name], fn)
			fileOf[fn] = path
		}
	}
	return byName, fileOf
}

// calledNames returns the bare names of everything a function body calls.
func calledNames(fn *ast.FuncDecl) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch f := call.Fun.(type) {
		case *ast.Ident:
			names[f.Name] = true
		case *ast.SelectorExpr:
			names[f.Sel.Name] = true
		}
		return true
	})
	return names
}

// assignsField reports whether the body assigns to a selector with this name.
func assignsField(fn *ast.FuncDecl, field string) bool {
	found := false
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range assign.Lhs {
			if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == field {
				found = true
			}
		}
		return true
	})
	return found
}

// readsFieldBefore reports whether the body reads the field at a position
// earlier than its first call to the named method.
func readsFieldBefore(fn *ast.FuncDecl, field, method string) bool {
	firstRead, firstCall := token.NoPos, token.NoPos
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == method && (firstCall == token.NoPos || n.Pos() < firstCall) {
				firstCall = n.Pos()
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == field && (firstRead == token.NoPos || n.Pos() < firstRead) {
				firstRead = n.Pos()
			}
		}
		return true
	})
	return firstRead != token.NoPos && (firstCall == token.NoPos || firstRead < firstCall)
}

/* TestArch_HandlersReturnProductionErrorsBeforeCommit exists because
 * production accounting reports failure through a side channel.
 *
 * StructsLoadIncrement, StructsLoadDecrement and stopProduction are reached
 * from deep inside combat, teardown and planet release, none of which can
 * return an error, so a settlement failure is stored on the CurrentContext and
 * CommitAll refuses to write half-settled power. In a block hook CommitAll logs
 * and drops the context's writes. In a transaction it panics: baseapp recovers
 * that and the transaction fails, but with ErrPanic rather than the typed error
 * a client can act on. A handler should therefore return cc.productionErr
 * itself before committing.
 *
 * Reachability across this package cannot be computed by name - GetStatus,
 * Commit and Delete are all on some path to a load change - so this test checks
 * the entry points instead: a handler that calls one of them directly must read
 * productionErr before its first CommitAll. The set of functions that write the
 * side channel is pinned too, so adding a new writer forces a look at its
 * callers.
 */
func TestArch_HandlersReturnProductionErrorsBeforeCommit(t *testing.T) {
	byName, fileOf := keeperFuncs(t)

	writers := map[string]bool{}
	for name, decls := range byName {
		for _, fn := range decls {
			if assignsField(fn, "productionErr") {
				writers[name] = true
			}
		}
	}
	require.Equal(t, map[string]bool{
		"StructsLoadIncrement": true,
		"StructsLoadDecrement": true,
		"stopProduction":       true,
	}, writers, "the set of productionErr writers changed; add their entry points below")

	// Every call a handler makes that can end in one of the writers.
	entryPoints := map[string]bool{
		"StructsLoadIncrement": true,
		"StructsLoadDecrement": true,
		"stopProduction":       true,
		"startProduction":      true,
		"GoOnline":             true,
		"GoOffline":            true,
		"DestroyAndCommit":     true,
		"InitiateStruct":       true,
		"NewAttackContext":     true,
		"AttemptPlanetExplore": true,
		"MigrateToNewPlanet":   true,
	}

	var missing []string
	for name, decls := range byName {
		for _, fn := range decls {
			if !strings.HasPrefix(fileOf[fn], "msg_server_") {
				continue
			}
			calls := calledNames(fn)
			if !calls["CommitAll"] {
				continue
			}
			for callee := range calls {
				if entryPoints[callee] && !readsFieldBefore(fn, "productionErr", "CommitAll") {
					missing = append(missing, fileOf[fn]+": "+name+" calls "+callee)
				}
			}
		}
	}
	sort.Strings(missing)
	require.Empty(t, missing,
		"these handlers can reach a production settlement failure and commit without returning "+
			"cc.productionErr first")
}

/* TestArch_ProductionMirrorsReadThroughProjection guards the lazy expiry.
 *
 * A production job that outlives its window is not cleaned up at midnight:
 * doing that would be a per-player loop in a block hook. It is settled the next
 * time anything touches its owner's load. Until then the raw player structsLoad
 * still contains the job's draw, the rig's status still carries the online bit,
 * and planet attributes 12-15 still name the job. Reading any of them raw
 * therefore reports power that is not being drawn and rigs that are not
 * running. The getters on PlayerCache, StructCache and PlanetCache project, and
 * the queries call the project* helpers; only the production files themselves,
 * which own the booking, and the setters may touch the raw values.
 */
func TestArch_ProductionMirrorsReadThroughProjection(t *testing.T) {
	byName, fileOf := keeperFuncs(t)

	// The attribute ids whose raw value can be stale.
	rawIds := []string{
		"StructsLoadAttributeId",
		"BlockStartOreMineAttributeId",
		"BlockStartOreRefineAttributeId",
		"OreMiningActiveQuantityAttributeId",
		"OreRefiningActiveQuantityAttributeId",
	}
	readers := map[string]bool{"GetGridAttribute": true, "GetPlanetAttribute": true}

	allowedFiles := map[string]bool{
		"production.go":         true,
		"production_cache.go":   true,
		"production_genesis.go": true,
	}
	// Mutations read the raw value to adjust it; that is the one legitimate use.
	allowedFuncs := map[string]bool{
		"player_cache.go: StructsLoadIncrement": true,
		"player_cache.go: StructsLoadDecrement": true,
		// These getters are the projection.
		"planet_cache.go: GetBlockStartOreMine":         true,
		"planet_cache.go: GetBlockStartOreRefine":       true,
		"planet_cache.go: GetOreMiningActiveQuantity":   true,
		"planet_cache.go: GetOreRefiningActiveQuantity": true,
	}

	var raw []string
	for name, decls := range byName {
		for _, fn := range decls {
			file := fileOf[fn]
			if allowedFiles[file] || allowedFuncs[file+": "+name] {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !readers[sel.Sel.Name] {
					return true
				}
				arg, ok := call.Args[len(call.Args)-1].(*ast.SelectorExpr)
				if !ok {
					return true
				}
				for _, id := range rawIds {
					if arg.Sel.Name == id {
						raw = append(raw, file+": "+name+" reads "+id)
					}
				}
				return true
			})
		}
	}
	sort.Strings(raw)
	require.Empty(t, raw,
		"these read a production-mirrored attribute raw; use the projecting getter "+
			"(GetStructsLoad, GetBlockStartOreMine, ...) or productionLoad()")
}
