package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"

	"golang.org/x/tools/go/packages"
)

const cliPath = "github.com/lachaloupe/cli"

func Parse(filename string, providers []string, overlay map[string][]byte) (*Generator, error) {
	filename, err := filepath.Abs(filename)
	if err != nil {
		return nil, err
	}

	pkgs, err := packages.Load(&packages.Config{
		Mode:    packages.NeedSyntax | packages.NeedName | packages.NeedFiles | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps,
		Dir:     filepath.Dir(filename),
		Overlay: overlay,
	}, ".")
	if err != nil {
		return nil, err
	}

	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no package found in %s", filepath.Dir(filename))
	}

	// The package may not type-check before generation, for example when it uses an
	// XxxFrom helper that does not exist yet. Generate anyway, and only report these
	// errors if generation fails, after the error that made it fail.
	var loadErr error
	for _, err := range pkgs[0].Errors {
		loadErr = errors.Join(loadErr, err)
	}

	fail := func(err error) (*Generator, error) {
		return nil, errors.Join(err, loadErr)
	}

	gen := &Generator{
		Fset:          pkgs[0].Fset,
		Imports:       map[string][]string{},
		PackageNames:  map[string]string{},
		Package:       pkgs[0].Name,
		PackagePath:   pkgs[0].PkgPath,
		SourceImports: map[string]string{},
		TypesInfo:     pkgs[0].TypesInfo,
		Providers:     map[string]struct{}{},
		Overlay:       overlay,
		GeneratedRefs: generatedRefs(pkgs[0], overlay),
	}

	if pkgs[0].Types != nil {
		gen.Scope = pkgs[0].Types.Scope()

		// Only the file being regenerated, overlaid, does not count: another file cligen
		// generated in the package declares its names as much as a source file does.
		generatedFiles := map[string]bool{}
		for name := range overlay {
			generatedFiles[name] = true
		}

		gen.Declared = map[string]bool{}
		for _, name := range gen.Scope.Names() {
			if file := pkgs[0].Fset.File(gen.Scope.Lookup(name).Pos()); file != nil && !generatedFiles[file.Name()] {
				gen.Declared[name] = true
			}
		}
	}

	// The generated code refers to these packages by these names, so they are reserved
	// before anything else is imported. imports.Process drops the unused ones. encoding is
	// only reserved by fieldType when a field needs it, so that a project package of that
	// name can be used otherwise.
	for _, path := range []string{"context", cliPath, "errors"} {
		name := pathpkg.Base(path)
		if got := gen.qualify(path, name); got != name {
			return fail(fmt.Errorf("the package declares %s, which the generated code uses for package %q: rename it", name, path))
		}
	}

	for _, provider := range providers {
		switch provider {
		case "aws":
		default:
			return fail(fmt.Errorf("unsupported provider %q", provider))
		}

		gen.Providers[provider] = struct{}{}
	}

	// Syntax follows CompiledGoFiles, which may differ from GoFiles with cgo, so match the
	// source file by the name its syntax was parsed from.
	for _, f := range pkgs[0].Syntax {
		path, err := filepath.Abs(pkgs[0].Fset.File(f.Pos()).Name())
		if err != nil || path != filename {
			continue
		}

		gen.SourceImports = importsNames(f, pkgs[0].TypesInfo)

		// The source file's import names go to their packages before anything else picks a
		// name, so that an expression copied from any of its commands keeps them. Unused
		// imports are dropped from the generated file.
		for _, name := range slices.Sorted(maps.Keys(gen.SourceImports)) {
			path := gen.SourceImports[name]
			if slices.Contains(generatedLocals, name) || slices.Contains(gen.Imports[path], name) {
				continue
			}

			if !slices.ContainsFunc(slices.Collect(maps.Values(gen.Imports)), func(names []string) bool { return slices.Contains(names, name) }) {
				gen.Imports[path] = append(gen.Imports[path], name)
			}
		}

		for _, decl := range f.Decls {
			g, ok := decl.(*ast.GenDecl)
			if !ok || g.Tok != token.VAR {
				continue
			}

			for _, spec := range g.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}

				for i, value := range vs.Values {
					if u, ok := value.(*ast.UnaryExpr); ok && u.Op == token.AND {
						value = u.X
					}

					lit, ok := value.(*ast.CompositeLit)
					if !ok || !gen.isCommand(lit) {
						continue
					}

					// The generated code registers the tree through its variable.
					if vs.Names[i].Name == "_" {
						return fail(errors.New("a command tree declared as _ cannot be registered: give its variable a name"))
					}

					cmd := &Command{
						ID:   vs.Names[i].Name,
						Path: "/",
						root: true,
					}

					if err := gen.parseCommand(cmd, lit); err != nil {
						return fail(err)
					}

					if err := gen.parseFunctions(pkgs, cmd); err != nil {
						return fail(err)
					}

					if err := gen.parseStructs(pkgs, cmd); err != nil {
						return fail(err)
					}

					if err := cmd.Process(); err != nil {
						return fail(err)
					}

					if err := gen.checkDefaults(cmd); err != nil {
						return fail(err)
					}

					gen.Cmds = append(gen.Cmds, cmd)
				}
			}
		}
	}

	if len(gen.Cmds) == 0 {
		return fail(fmt.Errorf("no cli.Command variable found in %s", filename))
	}

	// The provider's packages are imported once the user's expressions have taken their
	// names, under a free variant of their usual name where one is taken.
	if _, ok := gen.Providers["aws"]; ok {
		for _, path := range awsImports {
			gen.qualify(path, awsImportName(path))
		}
	}

	return gen, nil
}

// isCommandType reports whether t is cli.Command or *cli.Command.
func isCommandType(t types.Type) bool {
	t = types.Unalias(t)

	// Elided literals in a []*cli.Command are recorded with the pointer type.
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}

	named, ok := t.(*types.Named)
	if !ok {
		return false
	}

	obj := named.Obj()
	return obj.Name() == "Command" && obj.Pkg() != nil && obj.Pkg().Path() == cliPath
}

// isCommand reports whether lit is a cli.Command literal, whatever name the cli package
// is imported under.
func (gen *Generator) isCommand(lit *ast.CompositeLit) bool {
	return gen.TypesInfo != nil && isCommandType(gen.TypesInfo.TypeOf(lit))
}

// isCommandSlice reports whether lit is a []*cli.Command literal.
func (gen *Generator) isCommandSlice(lit *ast.CompositeLit) bool {
	if gen.TypesInfo == nil {
		return false
	}

	slice, ok := types.Unalias(gen.TypesInfo.TypeOf(lit)).(*types.Slice)
	if !ok {
		return false
	}

	_, ok = types.Unalias(slice.Elem()).(*types.Pointer)
	return ok && isCommandType(slice.Elem())
}

// generatedLocals are the variable and parameter names of the generated code, in scope
// where user expressions such as Handler or Open are copied.
var generatedLocals = []string{"arg", "args", "cleanupErr", "cmd", "cmds", "ctx", "err", "i", "ok", "p", "prevLookup", "prevOpen", "root", "s", "v", "value"}

// useImport records that the generated file refers to path by name, as a user expression
// copied verbatim does.
func (gen *Generator) useImport(path, name string) error {
	if path == "" {
		return nil
	}

	// The expression is copied where these local names of the generated code would hide
	// the package.
	if slices.Contains(generatedLocals, name) {
		return fmt.Errorf("package %q is imported as %q, which the generated code uses as a local name: import it under another name", path, name)
	}

	if slices.Contains(gen.Imports[path], name) {
		return nil
	}

	for other, names := range gen.Imports {
		if slices.Contains(names, name) {
			return fmt.Errorf("package %q is imported as %q, which the generated code uses for %q: import it under another name", path, name, other)
		}
	}

	gen.Imports[path] = append(gen.Imports[path], name)
	return nil
}

// qualify returns the name the generated file uses to refer to path, importing it under
// name, or under a free variant of name, when it is not imported yet.
func (gen *Generator) qualify(path, name string) string {
	if path == "" {
		return ""
	}

	if names := gen.Imports[path]; len(names) != 0 {
		return names[0]
	}

	// A local name of the generated code would hide the package where it is in scope.
	taken := func(name string) bool {
		if slices.Contains(generatedLocals, name) {
			return true
		}

		// An import cannot take a name the package declares.
		if gen.Scope != nil && gen.Scope.Lookup(name) != nil {
			return true
		}

		for other, names := range gen.Imports {
			if other != path && slices.Contains(names, name) {
				return true
			}
		}
		return false
	}

	candidate := name
	for i := 2; taken(candidate); i++ {
		candidate = fmt.Sprintf("%s%d", name, i)
	}

	gen.Imports[path] = []string{candidate}
	return candidate
}

// qualifier returns the name to use for pkg in the generated file: none for the
// generated package itself, otherwise preferably the name the source file imports it as.
func (gen *Generator) qualifier(pkg *types.Package) string {
	if pkg.Path() == gen.PackagePath {
		return ""
	}

	gen.PackageNames[pkg.Path()] = pkg.Name()

	// A package imported under several names gets the first of them in sorted order, so that
	// the generated file is the same from one run to the next.
	name := pkg.Name()
	for _, alias := range slices.Sorted(maps.Keys(gen.SourceImports)) {
		if gen.SourceImports[alias] == pkg.Path() {
			name = alias
			break
		}
	}

	return gen.qualify(pkg.Path(), name)
}

func (gen *Generator) loadPackage(pkgs []*packages.Package, path string) (*packages.Package, error) {
	if path == "" || path == gen.PackagePath {
		return pkgs[0], nil
	}

	loaded, err := packages.Load(&packages.Config{
		Mode:    packages.NeedSyntax | packages.NeedName | packages.NeedFiles | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:     filepath.Dir(pkgs[0].GoFiles[0]),
		Overlay: gen.Overlay,
	}, path)

	if err != nil {
		return nil, err
	}

	if len(loaded) == 0 {
		return nil, fmt.Errorf("no package found for %q", path)
	}

	if len(loaded[0].Errors) > 0 {
		errs := make([]error, len(loaded[0].Errors))
		for i, err := range loaded[0].Errors {
			errs[i] = err
		}

		return nil, errors.Join(errs...)
	}

	return loaded[0], nil
}

func importsNames(file *ast.File, info *types.Info) map[string]string {
	names := make(map[string]string, len(file.Imports))

	for _, spec := range file.Imports {
		if spec.Path == nil {
			continue
		}

		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path == "" {
			continue
		}

		if spec.Name != nil {
			if spec.Name.Name == "_" || spec.Name.Name == "." {
				continue
			}

			names[spec.Name.Name] = path
			continue
		}

		if info != nil {
			if name, ok := info.Implicits[spec].(*types.PkgName); ok {
				names[name.Name()] = path
				continue
			}
		}

		names[pathpkg.Base(path)] = path
	}

	return names
}

// generatedRefs returns the names that the files of pkg, other than the previously
// generated one in overlay, use and that are undefined or defined in the generated file,
// with the type a function defined there returns.
func generatedRefs(pkg *packages.Package, overlay map[string][]byte) map[string]types.Type {
	inGenerated := func(pos token.Pos) bool {
		file := pkg.Fset.File(pos)
		if file == nil {
			return false
		}
		_, ok := overlay[file.Name()]
		return ok
	}

	refs := map[string]types.Type{}
	for _, f := range pkg.Syntax {
		if inGenerated(f.Pos()) {
			continue
		}

		// The selected name of x.Name is a field or method, never a helper, even when x's
		// type failed to check and the name is unresolved.
		selected := map[*ast.Ident]bool{}
		ast.Inspect(f, func(node ast.Node) bool {
			if sel, ok := node.(*ast.SelectorExpr); ok {
				selected[sel.Sel] = true
			}
			return true
		})

		ast.Inspect(f, func(node ast.Node) bool {
			id, ok := node.(*ast.Ident)
			if !ok || pkg.TypesInfo == nil || selected[id] {
				return true
			}

			// Defs holds the package name and type switch variables with a nil object, so
			// only an identifier missing from both is unresolved.
			obj := pkg.TypesInfo.Uses[id]
			_, defined := pkg.TypesInfo.Defs[id]
			switch {
			case obj == nil && !defined:
				refs[id.Name] = nil
			case obj != nil && inGenerated(obj.Pos()):
				refs[id.Name] = nil
				if sig, ok := obj.Type().(*types.Signature); ok && sig.Results().Len() == 1 {
					refs[id.Name] = sig.Results().At(0).Type()
				}
			}
			return true
		})
	}

	return refs
}

// importLine renders one import of the generated file. The name is left out only when the
// import binds it anyway: the declared package name if known, else the last path element,
// which is the name of the standard and AWS packages the generated code imports.
func (gen *Generator) importLine(path, name string) string {
	declared, ok := gen.PackageNames[path]
	if !ok {
		declared = pathpkg.Base(path)
	}

	if name == declared {
		return strconv.Quote(path)
	}

	return name + " " + strconv.Quote(path)
}
