package main

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

func (gen *Generator) parseCommand(cmd *Command, lit *ast.CompositeLit) error {
	seen := make(map[string]struct{})

	stringValue := func(value ast.Expr) (string, bool) {
		p, ok := value.(*ast.BasicLit)
		if !ok || p.Kind != token.STRING {
			if gen.TypesInfo == nil {
				return "", false
			}

			tv, ok := gen.TypesInfo.Types[value]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
				return "", false
			}

			return constant.StringVal(tv.Value), true
		}

		s, err := strconv.Unquote(p.Value)
		if err != nil {
			return "", false
		}

		return s, true
	}

	// Subcommands are parsed last, once Name has set the path they are built from.
	var commands ast.Expr

	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return fmt.Errorf("%s: expecting Name: Type", cmd.Path)
		}

		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			return fmt.Errorf("%s: expecting named fields", cmd.Path)
		}

		if _, ok := seen[key.Name]; ok {
			return fmt.Errorf("%s: duplicate field %q", cmd.Path, key.Name)
		}

		seen[key.Name] = struct{}{}

		switch key.Name {
		case "Commands":
			commands = kv.Value
		case "Handler", "Renderer", "New", "Lookup", "Open", "Context":
			// Context is not copied into the generated file: Main reads it from the variable,
			// so a subcommand's would never run.
			if key.Name == "Context" && !cmd.root {
				return fmt.Errorf("%s: Context is only used on the root command", cmd.Path)
			}

			if gen.TypesInfo != nil && key.Name != "Context" {
				var err error
				selected := map[*ast.Ident]bool{} // the names of pkg.Name, qualified
				ast.Inspect(kv.Value, func(node ast.Node) bool {
					if sel, ok := node.(*ast.SelectorExpr); ok {
						selected[sel.Sel] = true
					}

					id, ok := node.(*ast.Ident)
					if !ok || err != nil {
						return err == nil
					}

					// A name of a dot-imported package is not qualified, and the generated
					// file does not import it so.
					if obj := gen.TypesInfo.Uses[id]; !selected[id] && obj != nil && obj.Pkg() != nil && obj.Pkg().Path() != gen.PackagePath && obj.Parent() == obj.Pkg().Scope() {
						err = fmt.Errorf("%s comes from a dot import, which the generated code cannot use: import %s with a name", id.Name, obj.Pkg().Path())
						return false
					}

					// The expression is copied where the generated locals are in scope, so a
					// package-level name it uses must not be one of theirs.
					if obj := gen.TypesInfo.Uses[id]; obj != nil && obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope() && slices.Contains(generatedLocals, id.Name) {
						err = fmt.Errorf("%s is hidden by a variable of the generated code: rename it", id.Name)
						return false
					}

					pkg, ok := gen.TypesInfo.Uses[id].(*types.PkgName)
					if !ok || pkg.Imported() == nil {
						return true
					}

					gen.PackageNames[pkg.Imported().Path()] = pkg.Imported().Name()
					err = gen.useImport(pkg.Imported().Path(), id.Name)
					return err == nil
				})

				if err != nil {
					return fmt.Errorf("%s: %s: %w", cmd.Path, key.Name, err)
				}
			}

			switch key.Name {
			case "Handler":
				cmd.HandlerExpr = kv.Value

				switch expr := kv.Value.(type) {
				case *ast.Ident:
					if gen.TypesInfo != nil {
						if _, ok := gen.TypesInfo.Uses[expr].(*types.Func); ok {
							cmd.HandlerRef = expr.Name
						}
					}
				case *ast.SelectorExpr:
					pkg, ok := expr.X.(*ast.Ident)
					if !ok || gen.TypesInfo == nil {
						break
					}

					if _, ok := gen.TypesInfo.Uses[pkg].(*types.PkgName); !ok {
						break
					}

					if _, ok := gen.TypesInfo.Uses[expr.Sel].(*types.Func); ok {
						cmd.HandlerRef = fmt.Sprintf("%s.%s", pkg.Name, expr.Sel.Name)
					}
				}
			case "Renderer":
				cmd.RendererExpr = kv.Value
			case "New":
				cmd.NewExpr = kv.Value
			case "Lookup":
				cmd.LookupExpr = kv.Value
			case "Open":
				cmd.OpenExpr = kv.Value
			}
		case "Name":
			value, ok := stringValue(kv.Value)
			if !ok || value == "" {
				return fmt.Errorf("%s: expected Name: \"name\"", cmd.Path)
			}

			for _, c := range value {
				if !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '_' && c != '-' && c != '.' {
					return fmt.Errorf("%s: invalid Name: %q", cmd.Path, value)
				}
			}

			// A name of dots would give the command the path of an ancestor.
			if strings.Trim(value, ".") == "" {
				return fmt.Errorf("%s: invalid Name: %q", cmd.Path, value)
			}

			cmd.Path = path.Join(path.Dir(cmd.Path), value)
			cmd.Name = value
		case "Help":
			value, ok := stringValue(kv.Value)
			if !ok || value == "" {
				return fmt.Errorf("%s: expected Help: \"text\"", cmd.Path)
			}

			cmd.Help = value
		case "Aliases":
			lit, ok := kv.Value.(*ast.CompositeLit)
			if !ok {
				return fmt.Errorf("%s: expected Aliases: []string{\"alias\"}", cmd.Path)
			}

			for _, elt := range lit.Elts {
				value, ok := stringValue(elt)
				if !ok {
					return fmt.Errorf("%s: expected Aliases: []string{\"alias\"}", cmd.Path)
				}

				if value == "" {
					return fmt.Errorf("%s: alias cannot be empty", cmd.Path)
				}

				cmd.Aliases = append(cmd.Aliases, value)
			}
		case "Template":
			value, ok := stringValue(kv.Value)
			if !ok {
				return fmt.Errorf("%s: expected Template: \"text\"", cmd.Path)
			}

			cmd.Template = value
		default:
			return fmt.Errorf("%s: field %q of cli.Command cannot be set in a generated command tree", cmd.Path, key.Name)
		}
	}

	if commands != nil {
		return gen.parseSubcommands(cmd, commands)
	}

	return nil
}

func (gen *Generator) parseSubcommands(cmd *Command, value ast.Expr) error {
	lit, ok := value.(*ast.CompositeLit)
	if !ok || !gen.isCommandSlice(lit) {
		return fmt.Errorf("%s: expecting Commands: []*cli.Command{}", cmd.Path)
	}

	for i, elt := range lit.Elts {
		p := path.Join(cmd.Path, fmt.Sprintf("%d", i))

		if u, ok := elt.(*ast.UnaryExpr); ok && u.Op == token.AND {
			elt = u.X
		}

		sub, ok := elt.(*ast.CompositeLit)
		if !ok || !gen.isCommand(sub) {
			return fmt.Errorf("%s: subcommands must be cli.Command literals written in place", p)
		}

		child := &Command{Path: p}

		if err := gen.parseCommand(child, sub); err != nil {
			return err
		}

		if child.Name == "" {
			return fmt.Errorf("%s: a subcommand needs a Name", p)
		}

		cmd.Commands = append(cmd.Commands, child)
	}

	if len(cmd.Commands) == 0 {
		return fmt.Errorf("%s: expecting Commands: []*cli.Command{}", cmd.Path)
	}

	return nil
}
