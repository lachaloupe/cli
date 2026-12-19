package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

// nativeTypes lists the types the runtime parses itself, with the package that declares
// them ("" for predeclared types).
var nativeTypes = map[string]string{
	"bool":             "",
	"int8":             "",
	"int16":            "",
	"int32":            "",
	"int64":            "",
	"int":              "",
	"uint8":            "",
	"uint16":           "",
	"uint32":           "",
	"uint64":           "",
	"uint":             "",
	"float32":          "",
	"float64":          "",
	"complex64":        "",
	"complex128":       "",
	"string":           "",
	"time.Duration":    "time",
	"net.HardwareAddr": "net",
	"net.IPNet":        "net",
	"url.URL":          "net/url",
	"mail.Address":     "net/mail",
	"io.Reader":        "io",
}

// textUnmarshaler is encoding.TextUnmarshaler.
var textUnmarshaler = types.NewInterfaceType([]*types.Func{
	types.NewFunc(token.NoPos, nil, "UnmarshalText", types.NewSignatureType(nil, nil, nil,
		types.NewTuple(types.NewVar(token.NoPos, nil, "text", types.NewSlice(types.Typ[types.Byte]))),
		types.NewTuple(types.NewVar(token.NoPos, nil, "", types.Universe.Lookup("error").Type())),
		false)),
}, nil).Complete()

// stringser is the interface //cli:enum discovers choices from.
var stringser = types.NewInterfaceType([]*types.Func{
	types.NewFunc(token.NoPos, nil, "Strings", types.NewSignatureType(nil, nil, nil, nil,
		types.NewTuple(types.NewVar(token.NoPos, nil, "", types.NewSlice(types.Typ[types.String]))),
		false)),
}, nil).Complete()

func (gen *Generator) parseStructs(pkgs []*packages.Package, root *Command) error {
	for _, cmd := range root.CommandList() {
		if cmd.Struct == "" {
			continue
		}

		pkg, err := gen.loadPackage(pkgs, cmd.StructPath)
		if err != nil {
			return err
		}

		fields := structFields(pkg, cmd.StructName)
		if fields == nil {
			return fmt.Errorf("%s: struct not found or not declared as a struct type literal: %q", cmd.Path, cmd.Struct)
		}

		for _, field := range fields.List {
			if len(field.Names) == 0 {
				return fmt.Errorf("%s: unsupported field: embedded fields are not supported", cmd.Struct)
			}
			if len(field.Names) != 1 {
				return fmt.Errorf("%s: unsupported field: multiple field names are not supported", cmd.Struct)
			}

			ident := field.Names[0]
			if ident.Name == "_" {
				continue
			}

			obj, ok := pkg.TypesInfo.Defs[ident].(*types.Var)
			if !ok {
				return fmt.Errorf("%s: unsupported field: %q", cmd.Struct, ident.Name)
			}

			if cmd.StructPath != "" && !obj.Exported() {
				return fmt.Errorf("%s: field %q must be exported to be set from package %s", cmd.Struct, ident.Name, gen.Package)
			}

			arg := &Arg{Name: ident.Name, Flag: ident.Name}

			if cg := field.Doc; cg != nil {
				arg.Doc = strings.TrimSuffix(cg.Text(), "\n")

				for _, line := range cg.List {
					if d, ok := strings.CutPrefix(line.Text, "//cli:"); ok {
						arg.Directives = append(arg.Directives, d)
					}
				}
			}

			if err := gen.fieldType(cmd, arg, obj.Type()); err != nil {
				return err
			}

			cmd.Args = append(cmd.Args, arg)
		}
	}

	return nil
}

// structFields returns the fields of the struct type named name declared in pkg.
func structFields(pkg *packages.Package, name string) *ast.FieldList {
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			g, ok := decl.(*ast.GenDecl)
			if !ok || g.Tok != token.TYPE {
				continue
			}

			for _, item := range g.Specs {
				ts, ok := item.(*ast.TypeSpec)
				if !ok || ts.Name == nil || ts.Name.Name != name {
					continue
				}

				if s, ok := ts.Type.(*ast.StructType); ok {
					return s.Fields
				}
			}
		}
	}

	return nil
}

// fieldType sets the runtime and Go types of arg from the field type t, and checks that the
// generated code can parse it.
func (gen *Generator) fieldType(cmd *Command, arg *Arg, t types.Type) error {
	prefix := ""
	elem := types.Unalias(t)

	if slice, ok := elem.(*types.Slice); ok {
		prefix = "[]"
		elem = types.Unalias(slice.Elem())
	}

	// byte and rune are aliases of uint8 and int32, but types prints them by their alias
	// names; use the type names the runtime parses.
	if basic, ok := elem.(*types.Basic); ok {
		elem = types.Typ[basic.Kind()]
	}

	if named, ok := elem.(*types.Named); ok {
		if obj := named.Obj(); obj.Pkg() != nil && obj.Pkg().Path() != gen.PackagePath && !obj.Exported() {
			return fmt.Errorf("%s: type %s.%s of %q is not exported, so the generated code cannot refer to it", cmd.Struct, obj.Pkg().Name(), obj.Name(), arg.Name)
		}

		if obj := named.Obj(); obj.Pkg() != nil && !canImport(gen.PackagePath, obj.Pkg().Path()) {
			return fmt.Errorf("%s: type %s.%s of %q is in internal package %q, which the generated package cannot import", cmd.Struct, obj.Pkg().Name(), obj.Name(), arg.Name, obj.Pkg().Path())
		}

		if obj := named.Obj(); obj.Pkg() != nil && obj.Pkg().Path() == gen.PackagePath && slices.Contains(generatedLocals, obj.Name()) {
			return fmt.Errorf("%s: type %s of %q is hidden by a variable of the generated code: rename it", cmd.Struct, obj.Name(), arg.Name)
		}
	}

	name := types.TypeString(elem, func(p *types.Package) string {
		if p.Path() == gen.PackagePath {
			return ""
		}
		return p.Name()
	})

	arg.Type = prefix + name

	if path, ok := nativeTypes[name]; ok && declaredIn(elem, path) {
		arg.Native = true
		arg.GoType = prefix + types.TypeString(elem, gen.qualifier)
	} else {
		// The runtime handles an arg by its type name: one that reads like a native type or
		// io.Reader, such as a type Reader of a package named io, is named by its import path.
		if _, clash := nativeTypes[name]; clash {
			arg.Type = prefix + types.TypeString(elem, (*types.Package).Path)
		}

		if !types.Implements(types.NewPointer(elem), textUnmarshaler) {
			return fmt.Errorf("%s: unsupported type %s for %q: use a native type or a type implementing encoding.TextUnmarshaler", cmd.Struct, arg.Type, arg.Name)
		}

		arg.GoType = prefix + types.TypeString(elem, gen.qualifier)
		gen.qualify("encoding", "encoding")
	}

	for _, d := range arg.Directives {
		if d == "enum" && !types.Implements(types.NewPointer(elem), stringser) {
			return fmt.Errorf("%s: //cli:enum requires %s to implement Strings() []string for %q", cmd.Struct, name, arg.Name)
		}
	}

	return nil
}

// canImport reports whether the package at path from may import the package at path to, by
// the rule for internal packages: only from the tree rooted at the parent of internal.
func canImport(from, to string) bool {
	parts := strings.Split(to, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "internal" {
			continue
		}

		// The last internal element is the most restrictive. One at the start is that of
		// the standard library, which no other package may import.
		parent := strings.Join(parts[:i], "/")
		return parent != "" && (from == parent || strings.HasPrefix(from, parent+"/"))
	}

	return true
}

// declaredIn reports whether t is a predeclared type (path "") or a named type declared in
// the package with the given path.
func declaredIn(t types.Type, path string) bool {
	switch t := t.(type) {
	case *types.Basic:
		return path == ""
	case *types.Named:
		return t.Obj().Pkg() != nil && t.Obj().Pkg().Path() == path
	}

	return false
}
