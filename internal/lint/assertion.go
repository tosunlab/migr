package lint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
)

// ifacePkgSuffixes maps an import-path (or directory) suffix to the package tag the rule tracks.
var ifacePkgSuffixes = map[string]string{
	"internal/driver":  "driver",
	"internal/history": "history",
}

// knownIfaces holds the optional interface names declared by the driver and history packages, keyed by tag.
type knownIfaces map[string]map[string]bool

// collectIfaces gathers the driver and history interface names declared anywhere below the given roots.
func collectIfaces(roots ...string) (knownIfaces, error) {
	known := knownIfaces{"driver": {}, "history": {}}

	for _, root := range roots {
		if err := collectInto(root, known); err != nil {
			return nil, err
		}
	}

	return known, nil
}

// collectInto walks one root and records the interface names declared in the driver and history packages.
func collectInto(root string, known knownIfaces) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() {
			return dirAction(path, entry.Name())
		}

		tag := pkgTag(filepath.ToSlash(filepath.Dir(path)))
		if tag == "" || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}

		return recordInterfaces(path, tag, known)
	})
}

// recordInterfaces parses one package file and records every interface type it declares under the tag.
func recordInterfaces(path, tag string, known knownIfaces) error {
	fset := token.NewFileSet()

	file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("parsing %s: %w", path, err)
	}

	for _, name := range interfaceNames(file) {
		known[tag][name] = true
	}

	return nil
}

// interfaceNames returns the names of every interface type declared at the top level of a file.
func interfaceNames(file *ast.File) []string {
	var names []string

	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}

		for _, spec := range gen.Specs {
			ts := spec.(*ast.TypeSpec)
			if _, isIface := ts.Type.(*ast.InterfaceType); isIface {
				names = append(names, ts.Name.Name)
			}
		}
	}

	return names
}

// pkgTag returns the tracked tag for an import path or directory, or "" when it is neither package.
func pkgTag(path string) string {
	for suffix, tag := range ifacePkgSuffixes {
		if path == suffix || strings.HasSuffix(path, "/"+suffix) {
			return tag
		}
	}

	return ""
}

// assertionFindings reports every type assertion to a driver or history interface outside the driver package.
func assertionFindings(path string, known knownIfaces) ([]Finding, error) {
	slash := filepath.ToSlash(path)
	if strings.Contains(slash, "internal/driver/") || strings.HasSuffix(slash, "/internal/driver") ||
		strings.HasSuffix(path, "_test.go") {
		return nil, nil
	}

	fset := token.NewFileSet()

	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}

	aliases := assertionAliases(file)
	if len(aliases) == 0 {
		return nil, nil
	}

	return scanAssertions(fset, file, aliases, known), nil
}

// assertionAliases maps each in-file name bound to the driver or history package to its tag.
func assertionAliases(file *ast.File) map[string]string {
	aliases := map[string]string{}

	for _, imp := range file.Imports {
		tag := pkgTag(strings.Trim(imp.Path.Value, `"`))
		if tag == "" {
			continue
		}

		aliases[importName(imp, tag)] = tag
	}

	return aliases
}

// importName returns the local name an import is bound to, from its alias or its path's last element.
func importName(imp *ast.ImportSpec, tag string) string {
	if imp.Name != nil {
		return imp.Name.Name
	}

	return tag
}

// scanAssertions walks a file and reports every assertion or type-switch case naming a tracked interface.
func scanAssertions(fset *token.FileSet, file *ast.File, aliases map[string]string, known knownIfaces) []Finding {
	var findings []Finding

	report := func(expr ast.Expr) {
		if f, ok := assertionFinding(fset, expr, aliases, known); ok {
			findings = append(findings, f)
		}
	}

	ast.Inspect(file, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.TypeAssertExpr:
			if x.Type != nil {
				report(x.Type)
			}
		case *ast.TypeSwitchStmt:
			for _, stmt := range x.Body.List {
				for _, e := range stmt.(*ast.CaseClause).List {
					report(e)
				}
			}
		}

		return true
	})

	sortFindings(findings)

	return findings
}

// assertionFinding reports a finding when a type expression names a tracked driver or history interface.
func assertionFinding(fset *token.FileSet, expr ast.Expr, aliases map[string]string, known knownIfaces) (Finding, bool) {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return Finding{}, false
	}

	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return Finding{}, false
	}

	tag := aliases[ident.Name]
	if tag == "" || !known[tag][sel.Sel.Name] {
		return Finding{}, false
	}

	msg := fmt.Sprintf("type assertion to the optional interface %s.%s; use driver.As[%s.%s] so a plugin "+
		"proxy can answer it per plugin", ident.Name, sel.Sel.Name, ident.Name, sel.Sel.Name)

	return newFinding(fset, expr.Pos(), msg), true
}
