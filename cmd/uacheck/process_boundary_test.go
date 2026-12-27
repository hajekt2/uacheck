package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
)

// auditProcessSource is a regression tripwire, not a sandbox. It rejects new
// process APIs regardless of executable spelling, including aliases/function
// values and package initializers. Every reachable non-test Go file is scanned.
// A hand-built exec.Cmd is in scope too: it never spells exec.Command, so a
// composite literal of exec.Cmd and the launch methods on a known *exec.Cmd
// receiver are process references in their own right. The explicit
// file+function pins constrain existing launch sites to the reviewed
// self-worker route, including its os.Executable factories/callers.
func auditProcessSource(pkg, file string, data []byte) error {
	fs := token.NewFileSet()
	parsed, err := parser.ParseFile(fs, file, data, 0)
	if err != nil {
		return err
	}
	imports := map[string]string{}
	for _, imp := range parsed.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name == "." && (path == "os/exec" || path == "syscall" || path == "os" || path == "golang.org/x/sys/windows") {
			return fmt.Errorf("unreviewed process dot import: %s/%s: %s", pkg, file, path)
		}
		imports[name] = path
	}
	aliases := execCmdTypeAliases(parsed, imports)
	for _, decl := range parsed.Decls {
		function := "<package initializer>"
		fn, isFunction := decl.(*ast.FuncDecl)
		if isFunction {
			function = fn.Name.Name
			if fn.Recv != nil {
				var receiver bytes.Buffer
				if err := format.Node(&receiver, fs, fn.Recv.List[0].Type); err != nil {
					return err
				}
				function = receiver.String() + "." + function
			}
		}
		pinned := function
		if vars, ok := decl.(*ast.GenDecl); ok && vars.Tok == token.VAR && len(vars.Specs) > 0 {
			// A file can have several initializers, so a pin names the first variable.
			pinned = "var " + vars.Specs[0].(*ast.ValueSpec).Names[0].Name
		}
		pin := processFunctionPin(pkg, file, pinned)
		if pin != "" {
			var body bytes.Buffer
			if err := format.Node(&body, fs, decl); err != nil {
				return err
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(body.Bytes())); got != pin {
				return fmt.Errorf("reviewed self-worker function changed: %s/%s:%s", pkg, file, pinned)
			}
		}
		cmdReceivers := execCmdReceivers(decl, imports, aliases)
		var violation error
		ast.Inspect(decl, func(node ast.Node) bool {
			if violation != nil {
				return false
			}
			var targetPackage, targetName string
			switch n := node.(type) {
			case *ast.CompositeLit:
				if isExecCmdType(n.Type, imports, aliases) {
					targetPackage, targetName = "os/exec", "Cmd{}"
				}
			case *ast.BasicLit:
				if text, err := strconv.Unquote(n.Value); err == nil && windowsLauncher(text) {
					targetPackage, targetName = windowsProcedure, text
				}
			case *ast.SelectorExpr:
				if productPackage(pkg) && dllProcedureLookup(n.Sel.Name) {
					// Whatever the receiver is: a variable, a field or a call.
					targetPackage, targetName = windowsProcedure, n.Sel.Name
					break
				}
				if id, ok := n.X.(*ast.Ident); ok {
					switch {
					case cmdReceivers[id.Name]:
						targetPackage, targetName = "os/exec", "Cmd."+n.Sel.Name
					case imports[id.Name] == "os/exec" && n.Sel.Name == "Cmd":
						// A bare exec.Cmd type name launches nothing: the composite
						// literal and the launch methods carry the process reference.
					default:
						targetPackage, targetName = imports[id.Name], n.Sel.Name
					}
				}
			case *ast.Ident:
				if isFunction && n == fn.Name {
					return true
				}
				// Also constrain same-package worker callbacks and stdlib forwards.
				if n.Obj == nil || n.Obj.Kind == ast.Fun {
					targetPackage, targetName = pkg, n.Name
				}
			}
			reference := processReference(targetPackage, targetName) || productPackage(pkg) && dllReference(targetPackage, targetName)
			if reference && pin == "" {
				violation = fmt.Errorf("unreviewed process reference: %s/%s:%s -> %s.%s", pkg, file, function, targetPackage, targetName)
			}
			return true
		})
		if violation != nil {
			return violation
		}
	}
	return nil
}

// execCmdTypeAliases collects file-level aliases of exec.Cmd, so a local
// `type workerCmd = exec.Cmd` cannot rename the type out of the checks below.
// Only a direct alias of the imported type is followed.
func execCmdTypeAliases(parsed *ast.File, imports map[string]string) map[string]bool {
	aliases := map[string]bool{}
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if ok && isExecCmdType(typeSpec.Type, imports, aliases) {
				aliases[typeSpec.Name.Name] = true
			}
		}
	}
	return aliases
}

// isExecCmdType reports whether expr names exec.Cmd or *exec.Cmd, through an
// import name, an import alias, or a file-level alias of it.
func isExecCmdType(expr ast.Expr, imports map[string]string, aliases map[string]bool) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		if t.Sel.Name != "Cmd" {
			return false
		}
		id, ok := t.X.(*ast.Ident)
		return ok && imports[id.Name] == "os/exec"
	case *ast.Ident:
		return aliases[t.Name]
	}
	return false
}

// buildsCmdExpr reports whether expr constructs an exec.Cmd value without going
// through exec.Command or exec.CommandContext, which are process references on
// their own: a composite literal, its address, or new(exec.Cmd).
func buildsCmdExpr(expr ast.Expr, imports map[string]string, aliases map[string]bool) bool {
	switch n := expr.(type) {
	case *ast.CompositeLit:
		return isExecCmdType(n.Type, imports, aliases)
	case *ast.UnaryExpr:
		if lit, ok := n.X.(*ast.CompositeLit); ok && n.Op == token.AND {
			return isExecCmdType(lit.Type, imports, aliases)
		}
	case *ast.CallExpr:
		if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "new" && len(n.Args) == 1 {
			return isExecCmdType(n.Args[0], imports, aliases)
		}
	}
	return false
}

// execCmdReceivers names the identifiers of one declaration that hold an
// *exec.Cmd: parameters and results, declared variables, and variables assigned
// from a hand-built Cmd. The receiver name is what ties Start, Run, Output and
// CombinedOutput back to the process allow-list.
func execCmdReceivers(decl ast.Decl, imports map[string]string, aliases map[string]bool) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(decl, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Field:
			for _, name := range n.Names {
				if isExecCmdType(n.Type, imports, aliases) {
					names[name.Name] = true
				}
			}
		case *ast.ValueSpec:
			for _, name := range n.Names {
				if isExecCmdType(n.Type, imports, aliases) {
					names[name.Name] = true
				}
			}
			if len(n.Names) == 1 && len(n.Values) == 1 && buildsCmdExpr(n.Values[0], imports, aliases) {
				names[n.Names[0].Name] = true
			}
		case *ast.AssignStmt:
			if len(n.Rhs) == 1 && len(n.Lhs) >= 1 && buildsCmdExpr(n.Rhs[0], imports, aliases) {
				if id, ok := n.Lhs[0].(*ast.Ident); ok {
					names[id.Name] = true
				}
			}
		}
		return true
	})
	return names
}
