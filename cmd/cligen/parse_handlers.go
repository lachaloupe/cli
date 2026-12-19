package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/packages"
)

const handlerShape = "func(context.Context[, args Args]) error or func(context.Context[, args Args]) (context.Context, error)"

func (gen *Generator) parseFunctions(pkgs []*packages.Package, root *Command) error {
	for _, cmd := range root.CommandList() {
		if cmd.HandlerExpr == nil {
			continue
		}

		if cmd.HandlerRef != "" {
			pkg, name := pkgs[0], cmd.HandlerRef

			if alias, item, ok := strings.Cut(cmd.HandlerRef, "."); ok {
				if alias == "" || item == "" || strings.Contains(item, ".") {
					return fmt.Errorf("%s: missing handler %q", cmd.Path, cmd.HandlerRef)
				}

				path := gen.SourceImports[alias]
				if path == "" {
					return fmt.Errorf("%s: missing import for %q", cmd.Path, alias)
				}

				loaded, err := gen.loadPackage(pkgs, path)
				if err != nil {
					return err
				}

				pkg, name = loaded, item
			}

			func() {
				for _, file := range pkg.Syntax {
					for _, decl := range file.Decls {
						fn, ok := decl.(*ast.FuncDecl)
						if !ok || fn.Name == nil || fn.Recv != nil || fn.Name.Name != name {
							continue
						}

						if doc := fn.Doc; doc != nil {
							cmd.Doc = stripName(strings.TrimSuffix(doc.Text(), "\n"), name)
							for _, line := range doc.List {
								if d, ok := strings.CutPrefix(line.Text, "//cli:"); ok {
									cmd.Directives = append(cmd.Directives, d)
								}
							}
						}

						return
					}
				}
			}()
		}

		arg, ok := gen.handlerArgs(cmd)
		if !ok {
			return fmt.Errorf("%s: expecting Handler to be %s", cmd.Path, handlerShape)
		}

		if arg == nil {
			continue
		}

		cmd.StructName = arg.Obj().Name()
		cmd.Struct = types.TypeString(arg, gen.qualifier)
		cmd.StructType = arg

		// The generated code names a type of the package unqualified, where its locals
		// are in scope.
		if pkg := arg.Obj().Pkg(); pkg != nil && pkg.Path() == gen.PackagePath && slices.Contains(generatedLocals, cmd.StructName) {
			return fmt.Errorf("%s: the args struct %s is hidden by a variable of the generated code: rename it", cmd.Path, cmd.StructName)
		}

		if pkg := arg.Obj().Pkg(); pkg != nil && pkg.Path() != gen.PackagePath {
			cmd.StructPath = pkg.Path()

			// The generated code names the struct, so it must be able to.
			if !arg.Obj().Exported() {
				return fmt.Errorf("%s: the args struct %s of the handler is not exported, so the generated code cannot refer to it", cmd.Path, cmd.Struct)
			}

			if !canImport(gen.PackagePath, pkg.Path()) {
				return fmt.Errorf("%s: the args struct %s of the handler is in internal package %q, which the generated package cannot import", cmd.Path, cmd.Struct, pkg.Path())
			}
		}
	}

	return nil
}

// handlerArgs checks the handler signature of cmd and returns its args struct type, nil
// when the handler takes only a context.
func (gen *Generator) handlerArgs(cmd *Command) (*types.Named, bool) {
	if gen.TypesInfo == nil {
		return nil, false
	}

	t := gen.TypesInfo.TypeOf(cmd.HandlerExpr)
	if t == nil {
		return nil, false
	}

	sig, ok := types.Unalias(t).Underlying().(*types.Signature)
	if !ok || sig.Params() == nil || sig.Results() == nil {
		return nil, false
	}

	if sig.Params().Len() == 0 || sig.Params().Len() > 2 {
		return nil, false
	}

	results := sig.Results()
	switch {
	case results.Len() == 1 && isError(results.At(0).Type()):
	case results.Len() == 2 && isContext(results.At(0).Type()) && isError(results.At(1).Type()):
		cmd.HandlerResult = true
	default:
		return nil, false
	}

	if !isContext(sig.Params().At(0).Type()) {
		return nil, false
	}

	if sig.Params().Len() == 1 {
		return nil, true
	}

	arg, ok := types.Unalias(sig.Params().At(1).Type()).(*types.Named)
	if !ok {
		return nil, false
	}

	if _, ok := arg.Underlying().(*types.Struct); !ok {
		return nil, false
	}

	return arg, arg.Obj() != nil
}

func isError(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

func isContext(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}

	obj := named.Obj()
	return obj != nil && obj.Name() == "Context" && obj.Pkg() != nil && obj.Pkg().Path() == "context"
}

// stripName drops the function name that Go doc comments conventionally start with when
// it is followed by a third-person verb, so that "RunLs lists images." becomes "Lists
// images.". A comment like "Run a command" is left alone.
//
// Known limitation, kept on purpose: an imperative comment whose second word is a plural
// noun reads the same as the Go convention, so "List projects in the workspace." becomes
// "Projects in the workspace." unless the noun is listed below. Stripping only on a sure
// verb would keep the name in "List prints the tasks.", the convention most Go code
// follows; Help on the command words the text exactly. The README says so.
func stripName(doc, name string) string {
	rest, ok := strings.CutPrefix(doc, name+" ")
	if !ok {
		return doc
	}

	// The comment may wrap right after the verb.
	verb := ""
	if fields := strings.Fields(rest); len(fields) != 0 {
		verb = fields[0]
	}
	verb = strings.TrimRight(verb, ".,;:!?")
	if len(verb) < 3 || !strings.HasSuffix(verb, "s") || strings.ContainsFunc(verb, func(r rune) bool { return !unicode.IsLower(r) }) {
		return doc
	}

	// Words ending in s that are not verbs in the third person, as in "Deploy this service",
	// and plural nouns that commonly follow an imperative, as in "Build images".
	switch verb {
	case "this", "was", "has", "its", "his", "hers", "ours", "yours", "theirs", "less", "thus", "plus", "across", "always", "perhaps", "unless", "towards", "whereas", "afterwards", "sometimes",
		"args", "arguments", "assets", "branches", "buckets", "changes", "commands", "commits", "containers", "credentials", "details", "dependencies", "documents", "entries", "events", "files", "images", "items", "jobs", "keys", "logs", "messages", "metrics", "modules", "nodes", "options", "packages", "pages", "params", "parameters", "paths", "permissions", "records", "releases", "requests", "resources", "results", "rules", "secrets", "services", "settings", "status", "tables", "tags", "tasks", "tests", "tokens", "users", "values", "versions", "volumes":
		return doc
	}

	r, size := utf8.DecodeRuneInString(rest)
	return string(unicode.ToUpper(r)) + rest[size:]
}
