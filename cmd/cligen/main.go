package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lachaloupe/cli"
	"golang.org/x/tools/imports"
)

//go:generate go run . -source main.go -output main.cli.go

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	// Location of the source file with the cli.Command definition.
	//cli:default=$GOFILE
	//cli:required
	//cli:path=exists
	//cli:path=file
	//cli:path=.go
	Source string

	// Output file. Defaults to the source file with a .cli.go suffix.
	Output string

	// Native value resolver provider to include in generated code.
	Provider []string
}

type Generator struct {
	Fset        *token.FileSet
	Cmds        []*Command
	Package     string
	PackagePath string
	TypesInfo   *types.Info
	Providers   map[string]struct{}

	// Scope is the package scope, whose names an import of the generated file cannot take.
	Scope *types.Scope

	// Declared holds the package-level names declared outside the generated file.
	Declared map[string]bool

	// Imports holds, for each imported path, the names it is imported under in the
	// generated file. Names copied from user expressions are kept verbatim, so a path can
	// be imported under several names.
	Imports map[string][]string

	// PackageNames maps imported paths to the names their packages declare, when known, so
	// that an import is only written without a name when it binds that name.
	PackageNames map[string]string

	// SourceImports maps the import names of the source file to their paths.
	SourceImports map[string]string

	// GeneratedRefs maps the names that the package's other files use and that are either
	// undefined or defined by the previously generated file, such as XxxFrom helpers, to the
	// type a previously generated helper returned, or nil.
	GeneratedRefs map[string]types.Type

	// Overlay replaces file contents while loading packages (see Run).
	Overlay map[string][]byte
}

type Command struct {
	ID            string
	Path          string
	Name          string
	Aliases       []string
	Help          string
	Template      string
	Doc           string
	Directives    []string
	RendererExpr  ast.Expr
	HandlerExpr   ast.Expr
	HandlerRef    string
	HandlerResult bool // the handler returns (context.Context, error)
	NewExpr       ast.Expr
	LookupExpr    ast.Expr
	OpenExpr      ast.Expr
	Struct        string
	StructName    string
	StructPath    string
	StructType    types.Type
	Args          []*Arg
	Commands      []*Command

	root bool // a cli.Command variable rather than one of its subcommands
}

type Arg struct {
	Name             string
	Flag             string
	Aliases          []string
	Type             string // the type name the runtime sees, such as []time.Duration
	GoType           string // the type as written in the generated file
	Native           bool   // parsed by the runtime rather than through encoding.TextUnmarshaler
	Help             string
	Doc              string
	Defaults         []string
	DefaultsOptional []bool
	Labels           map[string][]string
	Choices          []string
	Directives       []string
	LookupEnum       bool
	AtFile           bool
	Validate         string
	Validates        []string
	Required         bool
	Positional       int
	Rest             bool
}

func (arg *Arg) HasLabel(kind, value string) bool {
	for _, label := range arg.Labels[kind] {
		if label == value {
			return true
		}

		if name, _, ok := strings.Cut(label, ":"); ok && name == value {
			return true
		}
	}
	return false
}

func (c *Command) CommandList() []*Command {
	p := []*Command{c}

	for _, cmd := range c.Commands {
		p = append(p, cmd.CommandList()...)
	}

	return p
}

// initialismEnd reports whether the capital at s[i], after another capital and before a
// lowercase letter, still belongs to the initialism before it: when the lowercase run that
// follows is a plural s that ends the name, as in UserIDs, or a letter or two before a
// digit, as in IPv6. A word before a digit, as in HTTPClient2, is a word of its own, and
// so is an s before more of the name, as in IDIsSet: a plural there, as in APIsKey, cannot
// be told from Is or As.
func initialismEnd(s []rune, i int) bool {
	j := i + 1
	for j < len(s) && unicode.IsLower(s[j]) {
		j++
	}

	if j < len(s) && unicode.IsDigit(s[j]) && j-(i+1) <= 2 {
		return true
	}

	return string(s[i+1:j]) == "s" && j == len(s)
}

// kebab converts a Go field name to a flag name.
func kebab(name string) string {
	w := strings.Builder{}

	s := []rune(name)
	for i, c := range s {
		switch {
		case unicode.IsUpper(c):
			if i > 0 {
				last := s[i-1]
				down := i+1 < len(s) && unicode.IsLower(s[i+1])
				if unicode.IsLower(last) || unicode.IsDigit(last) || (unicode.IsUpper(last) && down && !initialismEnd(s, i)) {
					w.WriteByte('-')
				}
			}

			w.WriteRune(unicode.ToLower(c))
		case unicode.IsDigit(c):
			w.WriteRune(c)
		case c == '_' || c == '-':
			w.WriteByte('-')
		default:
			// A plural s ending the name stays with the digit before it: IPv6s, Int64s.
			if i > 0 && unicode.IsDigit(s[i-1]) && !(c == 's' && i == len(s)-1) {
				w.WriteByte('-')
			}

			w.WriteRune(unicode.ToLower(c))
		}
	}

	return w.String()
}

// Process applies directives and validates the command tree rooted at c.
func (c *Command) Process() error {
	return c.process(nil)
}

// process applies directives and validates c and its subcommands. inherited maps the flag
// names of c's ancestors, which are accepted after c on the command line, to the path of
// the command that defines them.
func (c *Command) process(inherited map[string]string) error {
	// New builds the args struct of the handler; without one it would never run.
	if c.NewExpr != nil && c.Struct == "" {
		return fmt.Errorf("%s: New needs a Handler that takes an args struct", c.Path)
	}

	for _, d := range c.Directives {
		value, ok := strings.CutPrefix(d, "alias=")
		if !ok {
			return fmt.Errorf("%s: unknown directive %q", c.Path, "//cli:"+d)
		}

		if value == "" {
			return fmt.Errorf("%s: alias cannot be empty", c.Path)
		}

		c.Aliases = append(c.Aliases, value)
	}

	unbounded := 0

	for _, arg := range c.Args {
		arg.Flag = kebab(arg.Name)

		if err := c.processDirectives(arg); err != nil {
			return err
		}

		// rest makes a slice take all that follows its first value: it is the positional
		// that takes all remaining values.
		if arg.Rest {
			if !strings.HasPrefix(arg.Type, "[]") {
				return fmt.Errorf("%s: rest directive for %q requires a slice field", c.Path, arg.Name)
			}
			if arg.Positional > 0 {
				return fmt.Errorf("%s: rest directive for %q takes all remaining values, not %d", c.Path, arg.Name, arg.Positional)
			}
			arg.Positional = -1
		}

		if arg.Positional < 0 {
			unbounded++
		}

		if len(arg.Labels["path"]) != 0 {
			arg.Validates = append(arg.Validates, "cli.PathValidate")
		}

		if arg.LookupEnum || len(arg.Choices) != 0 {
			arg.Validates = append(arg.Validates, "cli.EnumValidate")
		}
	}

	if unbounded > 1 {
		return fmt.Errorf("%s: only one positional argument can take all remaining values", c.Path)
	}

	names := map[string]string{
		"h":    "help",
		"help": "help",
	}

	for _, arg := range c.Args {
		if arg.Positional != 0 {
			continue
		}

		for _, name := range append([]string{arg.Flag}, arg.Aliases...) {
			if name == "" {
				continue
			}

			// As the runtime negates a bool: through its name or a long alias, not a
			// single-letter one.
			keys := []string{name}
			if arg.Type == "bool" && (name == arg.Flag || utf8.RuneCountInString(name) != 1) {
				keys = append(keys, "no-"+name)
			}

			for _, key := range keys {
				if other, ok := names[key]; ok {
					return fmt.Errorf("%s: duplicate flag alias %q for %s and %s", c.Path, key, other, arg.Flag)
				}

				if path, ok := inherited[key]; ok {
					return fmt.Errorf("%s: flag %q of %s conflicts with the flag inherited from %s", c.Path, key, arg.Flag, path)
				}

				names[key] = arg.Flag
			}
		}
	}

	// Values go to the positionals in order, so an optional fixed-count positional before a
	// required one would take the value meant for it.
	optional := ""
	for _, arg := range c.Args {
		if arg.Positional > 0 && !arg.Required {
			optional = arg.Flag
		} else if arg.Positional != 0 && arg.Required && optional != "" {
			return fmt.Errorf("%s: optional positional argument %q must come after the required %q", c.Path, optional, arg.Flag)
		}
	}

	if len(c.Commands) != 0 {
		// An optional fixed-count positional is fine after the required ones: a subcommand
		// name is matched once the required positionals are filled.
		for _, arg := range c.Args {
			if arg.Positional < 0 {
				return fmt.Errorf("%s: positional argument %q cannot take all remaining values when subcommands are present", c.Path, arg.Flag)
			}
		}

		children := make(map[string]string, len(inherited)+len(names))
		for name, path := range inherited {
			children[name] = path
		}

		for name, flag := range names {
			if flag != "help" {
				children[name] = c.Path
			}
		}

		for _, cmd := range c.Commands {
			if err := cmd.process(children); err != nil {
				return err
			}
		}

		names := make(map[string]string)

		for _, cmd := range c.Commands {
			for _, name := range append([]string{cmd.Name}, cmd.Aliases...) {
				if name == "" {
					continue
				}

				// The parser takes a token starting with - as a flag, and splits on spaces.
				if strings.HasPrefix(name, "-") || strings.IndexFunc(name, unicode.IsSpace) >= 0 {
					return fmt.Errorf("%s: invalid command name %q", c.Path, name)
				}

				if other, ok := names[name]; ok {
					return fmt.Errorf("%s: duplicate command alias %q for %s and %s", c.Path, name, other, cmd.Name)
				}

				names[name] = cmd.Name
			}
		}
	}

	return nil
}

// processDirectives applies the //cli: directives of a field.
func (c *Command) processDirectives(arg *Arg) error {
	for _, d := range arg.Directives {
		switch d {
		case "arg":
			if strings.HasPrefix(arg.Type, "[]") {
				arg.Positional = -1
			} else {
				arg.Positional = 1
			}

			continue
		case "required":
			arg.Required = true
			continue
		case "rest":
			arg.Rest = true
			continue
		case "enum":
			arg.LookupEnum = true
			continue
		case "at-file":
			if strings.TrimPrefix(arg.Type, "[]") == "io.Reader" {
				return fmt.Errorf("%s: at-file directive does not apply to io.Reader field %q", c.Path, arg.Name)
			}

			arg.AtFile = true
			continue
		}

		if count, ok := strings.CutPrefix(d, "arg="); ok {
			n, err := strconv.Atoi(count)
			if err != nil || n == 0 || n < -1 {
				return fmt.Errorf("%s: invalid arg count %q for %q", c.Path, count, arg.Name)
			}

			if n != 1 && !strings.HasPrefix(arg.Type, "[]") {
				return fmt.Errorf("%s: arg count %d for %q requires a slice field", c.Path, n, arg.Name)
			}

			arg.Positional = n
			continue
		}

		if value, ok := strings.CutPrefix(d, "default?="); ok {
			arg.Defaults = append(arg.Defaults, value)
			arg.DefaultsOptional = append(arg.DefaultsOptional, true)
			continue
		}

		if value, ok := strings.CutPrefix(d, "default="); ok {
			arg.Defaults = append(arg.Defaults, value)
			arg.DefaultsOptional = append(arg.DefaultsOptional, false)
			continue
		}

		if value, ok := strings.CutPrefix(d, "enum="); ok {
			if value == "" {
				return fmt.Errorf("%s: enum value for %q cannot be empty", c.Path, arg.Name)
			}

			arg.Choices = append(arg.Choices, value)
			continue
		}

		if value, ok := strings.CutPrefix(d, "path="); ok {
			if err := applyPathDirective(c, arg, value); err != nil {
				return err
			}
			continue
		}

		if value, ok := strings.CutPrefix(d, "alias="); ok {
			if value == "" {
				return fmt.Errorf("%s: alias for %q cannot be empty", c.Path, arg.Name)
			}

			// The parser strips the dashes of a flag token and splits it at =.
			if strings.HasPrefix(value, "-") || strings.ContainsRune(value, '=') || strings.IndexFunc(value, unicode.IsSpace) >= 0 {
				return fmt.Errorf("%s: invalid alias %q for %q", c.Path, value, arg.Name)
			}

			arg.Aliases = append(arg.Aliases, value)
			continue
		}

		return fmt.Errorf("%s: unknown directive %q for %q", c.Path, "//cli:"+d, arg.Name)
	}

	return nil
}

// checkDefaults reports defaults of c and its subcommands that start with @ in fields
// without //cli:at-file. Before v0.2.0 every value read "@path" as the contents of a file;
// now only //cli:at-file fields do, so such a default would silently become literal. A
// provider's native values, such as @aws:ssm:/name, are resolved before files and are
// accepted, and so is any default of a command with its own Lookup, which may resolve it.
func (gen *Generator) checkDefaults(c *Command) error {
	_, aws := gen.Providers["aws"]

	for _, arg := range c.Args {
		// A strict default is always used once reached, even when it expands to nothing, so
		// a default after it would never be. Readers pick their default the same way.
		for i := range len(arg.Defaults) - 1 {
			if i < len(arg.DefaultsOptional) && !arg.DefaultsOptional[i] {
				return fmt.Errorf("%s: default %q for %q is never used, as the default %q before it is always used once reached: write //cli:default?= for one that is skipped when its environment variables are unset or empty", c.Path, arg.Defaults[i+1], arg.Name, arg.Defaults[i])
			}
		}

		// A reader's default is a source to open, not a value to check here.
		if strings.TrimPrefix(arg.Type, "[]") == "io.Reader" {
			continue
		}

		// A Lookup may resolve any @ default, and at-file reads one: neither is literal.
		// A Lookup may rewrite any value too, so its command's defaults are not probed.
		resolved := c.LookupExpr != nil || arg.AtFile

		for i, value := range arg.Defaults {
			// A slice default is a CSV line whose items are resolved one by one.
			slice := false
			items := []string{value}
			if strings.HasPrefix(arg.Type, "[]") {
				if records, err := csv.NewReader(strings.NewReader(value)).ReadAll(); err == nil && len(records) == 1 {
					items, slice = records[0], true
				}
			}

			native, unescaped := true, false
			for j, item := range items {
				if !strings.HasPrefix(item, "@") {
					continue
				}

				// The provider resolves @aws: on every arg, and gives @@aws: as a literal.
				if aws && (strings.HasPrefix(item, "@aws:") || strings.HasPrefix(item, "@@aws:")) {
					native = false
					continue
				}

				// @@ is a literal @, which the runtime is given as is: without at-file, it
				// would not unescape it. A Lookup sees a default as written, like a value the
				// user typed, so @@ is its to unescape: this is deliberate, so that a default
				// and a typed value look the same to it.
				if !arg.AtFile && c.LookupExpr == nil && strings.HasPrefix(item, "@@") {
					items[j], unescaped = item[1:], true
					continue
				}

				if resolved {
					native = false
					continue
				}

				return fmt.Errorf("%s: default %q for %q starts with @: add //cli:at-file to read the file, or write @@ for a literal @", c.Path, item, arg.Name)
			}

			if unescaped {
				value = items[0]
				if slice {
					var b strings.Builder
					w := csv.NewWriter(&b)
					if err := w.Write(items); err != nil {
						return err
					}
					w.Flush()
					value = strings.TrimSuffix(b.String(), "\n")
				}
				arg.Defaults[i] = value
			}

			// A default that does not depend on the environment or a provider is checked as
			// the runtime would apply it, so that it fails now rather than on every run.
			if arg.Native && native && c.LookupExpr == nil && !strings.Contains(value, "$") {
				probe := &cli.Command{Args: []*cli.Arg{{Name: arg.Flag, Type: arg.Type, Positional: arg.Positional, Defaults: []string{value}}}}
				if len(arg.Choices) != 0 && !arg.LookupEnum {
					probe.Args[0].Choices = arg.Choices
					probe.Args[0].Validate = cli.EnumValidate
				}
				if _, err := probe.Parse(context.Background(), nil); err != nil {
					return fmt.Errorf("%s: invalid default %q for %q: %v", c.Path, value, arg.Name, err)
				}
			}
		}
	}

	for _, sub := range c.Commands {
		if err := gen.checkDefaults(sub); err != nil {
			return err
		}
	}

	return nil
}

func applyPathDirective(cmd *Command, arg *Arg, value string) error {
	conflicts := func(value string) []string {
		value, _, _ = strings.Cut(value, ":")

		switch value {
		case "dir":
			return []string{"dir", "file", "not-exists", "glob", "exec"}
		case "file":
			return []string{"file", "dir", "empty", "not-exists", "glob"}
		case "empty":
			return []string{"empty", "file", "not-exists", "glob", "exec"}
		case "mkdir":
			return []string{"mkdir", "not-exists", "glob", "symlink"}
		case "not-exists":
			return []string{"not-exists", "exists", "dir", "file", "empty", "symlink", "exec", "mkdir"}
		case "exists":
			return []string{"exists", "not-exists", "glob"}
		case "symlink":
			return []string{"symlink", "not-exists", "mkdir", "glob"}
		case "exec":
			return []string{"exec", "not-exists", "glob", "dir", "empty"}
		case "glob":
			return []string{"glob", "exists", "not-exists", "dir", "file", "empty", "mkdir", "symlink", "exec"}
		case "abs":
			return []string{"abs", "rel"}
		case "rel":
			return []string{"rel", "abs"}
		default:
			return []string{value}
		}
	}

	if base := strings.TrimPrefix(arg.Type, "[]"); base != "string" {
		return fmt.Errorf("%s: path directive requires string or []string for %q", cmd.Path, arg.Name)
	}

	switch value {
	case "exists", "not-exists", "dir", "file", "empty", "mkdir", "symlink", "abs", "rel", "exec", "clean", "glob":
	default:
		if after, ok := strings.CutPrefix(value, "mkdir:"); ok {
			if _, err := strconv.ParseUint(after, 8, 32); err != nil {
				return fmt.Errorf("%s: invalid mkdir mode %q for %q", cmd.Path, after, arg.Name)
			}

			break
		}

		if !strings.HasPrefix(value, ".") {
			return fmt.Errorf("%s: unsupported path directive %q for %q", cmd.Path, value, arg.Name)
		}
	}

	for i, other := range conflicts(value) {
		if !arg.HasLabel("path", other) {
			continue
		}

		if i == 0 {
			return fmt.Errorf("%s: duplicate path directive %q for %q", cmd.Path, value, arg.Name)
		}

		return fmt.Errorf("%s: path directives for %q cannot require both %s and %s", cmd.Path, arg.Name, value, other)
	}

	if arg.Labels == nil {
		arg.Labels = make(map[string][]string)
	}

	arg.Labels["path"] = append(arg.Labels["path"], value)
	return nil
}

// Run generates the CLI glue for the requested source file.
func Run(ctx context.Context, args Args) error {
	_ = ctx

	gofile := args.Source

	// The path check of -source ignores case, but Go loads only files named *.go.
	if filepath.Ext(gofile) != ".go" {
		return fmt.Errorf("source %s is not a Go file: Go loads only files named *.go", gofile)
	}

	output := args.Output
	if output == "" {
		output = strings.TrimSuffix(gofile, ".go") + ".cli.go"
	}

	overlay, err := previousOutput(output)
	if err != nil {
		return err
	}

	g, err := Parse(gofile, args.Provider, overlay)
	if err != nil {
		return err
	}

	if err := g.Generate(output); err != nil {
		return err
	}

	return nil
}

// previousOutput returns a package-loading overlay that replaces a previously generated
// file with its declarations before init, the part other files may depend on (the
// generated XxxFrom helpers). The rest refers to the command tree as it was and may no
// longer compile, which would keep the package from loading. The file on disk is left
// untouched, so a failed generation does not damage it.
func previousOutput(output string) (map[string][]byte, error) {
	data, err := os.ReadFile(output)
	if err != nil {
		return nil, nil
	}

	path, err := filepath.Abs(output)
	if err != nil {
		return nil, err
	}

	// Without the marker, as in a file edited by hand, only its imports and helpers are
	// kept, so that a helper no longer generated is still recognized.
	i := strings.Index(string(data), "\nfunc init() {")
	if i < 0 {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, data, parser.SkipObjectResolution)
		if err != nil {
			return nil, nil
		}

		f.Decls = slices.DeleteFunc(f.Decls, func(decl ast.Decl) bool {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				return fn.Recv != nil || !strings.HasSuffix(fn.Name.Name, "From")
			}

			g, ok := decl.(*ast.GenDecl)
			return !ok || g.Tok != token.IMPORT
		})

		f.Comments = nil

		var buf bytes.Buffer
		if err := format.Node(&buf, fset, f); err != nil {
			return nil, nil
		}

		data = append(buf.Bytes(), '\n')
		i = len(data) - 1
	}

	trimmed, err := imports.Process(path, data[:i+1], nil)
	if err != nil {
		trimmed = data[:i+1]
	}

	return map[string][]byte{path: trimmed}, nil
}

func main() {
	CLI.Main()
}
