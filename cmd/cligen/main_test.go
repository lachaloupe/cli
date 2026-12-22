package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestExamples(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTELEMETRY", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	tests := []struct {
		name      string
		providers []string
	}{
		{name: "01-minimal"},
		{name: "02-simple"},
		{name: "03-commands"},
		{name: "04-docker"},
		{name: "05-curl"},
		{name: "06-git"},
		{name: "07-cp"},
		{name: "08-head"},
		{name: "09-percentile"},
		{name: "10-sync"},
		{name: "11-aws", providers: []string{"aws"}},
		{name: "12-http"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// As Run does, the file being regenerated is overlaid.
			overlay, err := previousOutput(filepath.Join("testdata", test.name, "main.cli.go"))
			if err != nil {
				t.Fatal(err)
			}

			gen, err := Parse(filepath.Join("testdata", test.name, "main.go"), test.providers, overlay)
			if err != nil {
				t.Fatal(err)
			}

			output := filepath.Join(t.TempDir(), "main.cli.go")
			if err := gen.Generate(output); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFailures(t *testing.T) {
	tests := []struct {
		name      string
		providers []string
		want      string
	}{
		{
			name: "bad-handler-signature",
			want: `/: expecting Handler to be func(context.Context[, args Args]) error or func(context.Context[, args Args]) (context.Context, error)`,
		},
		{
			name: "bad-help",
			want: `/: expected Help: "text"`,
		},
		{
			name: "bad-name",
			want: `/: invalid Name: "$"`,
		},
		{
			name: "bad-template",
			want: `/: expected Template: "text"`,
		},
		{
			name: "duplicate-command-alias",
			want: `/: duplicate command alias "push" for publish and push`,
		},
		{
			name: "duplicate-flag-alias",
			want: `/: duplicate flag alias "x" for one and two`,
		},
		{
			name: "duplicate-help-alias",
			want: `/: duplicate flag alias "help" for help and verbose`,
		},
		{
			name: "empty-commands",
			want: `/: expecting Commands: []*cli.Command{}`,
		},
		{
			name: "empty-command-alias",
			want: `/: alias cannot be empty`,
		},
		{
			name: "slash-name",
			want: `/0: invalid Name: "a/b"`,
		},
		{
			name: "subcommand-without-name",
			want: `/0: a subcommand needs a Name`,
		},
		{
			name: "subcommand-context",
			want: `/list: Context is only used on the root command`,
		},
		{
			name: "new-without-args",
			want: `/: New needs a Handler that takes an args struct`,
		},
		{
			name: "invalid-flag-alias",
			want: `/: invalid alias "out=file" for "Output"`,
		},
		{
			name: "dash-command-alias",
			want: `/: invalid command name "-l"`,
		},
		{
			name: "empty-flag-alias",
			want: `/: alias for "Path" cannot be empty`,
		},
		{
			name: "empty-enum",
			want: `/: enum value for "Format" cannot be empty`,
		},
		{
			name: "embedded-field",
			want: `Args: unsupported field: embedded fields are not supported`,
		},
		{
			name: "handler-missing-error",
			want: `/: expecting Handler to be func(context.Context[, args Args]) error or func(context.Context[, args Args]) (context.Context, error)`,
		},
		{
			name: "handler-pointer-args",
			want: `/: expecting Handler to be func(context.Context[, args Args]) error or func(context.Context[, args Args]) (context.Context, error)`,
		},
		{
			name: "invalid-arg-count",
			want: `/: invalid arg count "nope" for "Path"`,
		},
		{
			name: "missing-command",
			want: `no cli.Command variable found in main.go`,
		},
		{
			name: "multiple-field-names",
			want: `Args: unsupported field: multiple field names are not supported`,
		},
		{
			name: "default-after-strict",
			want: `/: default "vi" for "Editor" is never used, as the default "$EDITOR" before it is always used once reached: write //cli:default?= for one that is skipped when its environment variables are unset or empty`,
		},
		{
			name: "default-not-a-choice",
			want: `/: invalid default "medium" for "Speed": invalid value for argument "speed": default: must be one of: fast, slow`,
		},
		{
			name: "handler-named-like-local",
			want: `/: Handler: cmd is hidden by a variable of the generated code: rename it`,
		},
		{
			name: "args-named-like-local",
			want: `/: the args struct args is hidden by a variable of the generated code: rename it`,
		},
		{
			name: "path-dir-exec",
			want: `/: path directives for "Path" cannot require both dir and exec`,
		},
		{
			name: "path-conflict",
			want: `/: path directives for "Path" cannot require both dir and file`,
		},
		{
			name: "path-directive-on-int",
			want: `/: path directive requires string or []string for "Count"`,
		},
		{
			name: "subcommands-with-varargs",
			want: `/: positional argument "paths" cannot take all remaining values when subcommands are present`,
		},
		{
			name: "unsupported-field",
			want: `Args: unsupported type map[string]string for "Labels": use a native type or a type implementing encoding.TextUnmarshaler`,
		},
		{
			name: "unsupported-path-directive",
			want: `/: unsupported path directive "outside" for "Path"`,
		},
		{
			name: "unknown-directive",
			want: `/: unknown directive "//cli:requried" for "Name"`,
		},
		{
			name: "unknown-command-directive",
			want: `/: unknown directive "//cli:hidden"`,
		},
		{
			name: "missing-text-unmarshaler",
			want: `Args: unsupported type Level for "Level": use a native type or a type implementing encoding.TextUnmarshaler`,
		},
		{
			name: "enum-without-strings",
			want: `Args: //cli:enum requires string to implement Strings() []string for "Format"`,
		},
		{
			name: "subcommand-not-literal",
			want: `/0: subcommands must be cli.Command literals written in place`,
		},
		{
			name: "multiple-unbounded",
			want: `/: only one positional argument can take all remaining values`,
		},
		{
			name: "arg-count-scalar",
			want: `/: arg count 2 for "Pair" requires a slice field`,
		},
		{
			name: "rest-scalar",
			want: `/: rest directive for "Command" requires a slice field`,
		},
		{
			name: "inherited-flag-conflict",
			want: `/run: flag "no-debug" of quiet conflicts with the flag inherited from /`,
		},
		{
			name: "bool-negation-conflict",
			want: `/: duplicate flag alias "no-color" for color and no-color`,
		},
		{
			name: "optional-before-required",
			want: `/: optional positional argument "opt" must come after the required "req"`,
		},
		{
			name: "subcommands-with-unbounded",
			want: `/: positional argument "paths" cannot take all remaining values when subcommands are present`,
		},
		{
			name: "at-file-on-reader",
			want: `/: at-file directive does not apply to io.Reader field "Input"`,
		},
		{
			name: "at-default-without-at-file",
			want: `/: default "@COMMIT_EDITMSG" for "Message" starts with @: add //cli:at-file to read the file, or write @@ for a literal @`,
		},
		{
			name: "at-default-slice-item",
			want: `/: default "@extra.list" for "Files" starts with @: add //cli:at-file to read the file, or write @@ for a literal @`,
		},
		{
			name: "array-field",
			want: `Args: unsupported type [2]int for "Point": use a native type or a type implementing encoding.TextUnmarshaler`,
		},
		{
			name:      "unsupported-provider",
			providers: []string{"gcp"},
			want:      `unsupported provider "gcp"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			root, err := filepath.Abs("../..")
			if err != nil {
				t.Fatal(err)
			}

			source, err := os.ReadFile(filepath.Join("testdata", "failures", test.name, "main.go"))
			if err != nil {
				t.Fatal(err)
			}

			mod := "module example.com/cligenfail\n\n" +
				"go 1.27.5\n\n" +
				"require github.com/lachaloupe/cli v0.0.0\n\n" +
				"replace github.com/lachaloupe/cli => " + filepath.ToSlash(root) + "\n"

			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0644); err != nil {
				t.Fatal(err)
			}

			filename := filepath.Join(dir, "main.go")
			if err := os.WriteFile(filename, source, 0644); err != nil {
				t.Fatal(err)
			}

			_, err = Parse(filename, test.providers, nil)
			if err == nil {
				t.Fatal("expected error")
			}

			got := strings.ReplaceAll(err.Error(), filename, "main.go")
			if got != test.want {
				t.Fatalf("got error:\n%s\nwant:\n%s", got, test.want)
			}
		})
	}
}

// testModule writes a module using the cli runtime from this checkout and returns the path
// of its main.go.
func testModule(t *testing.T, source string) string {
	t.Helper()

	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	mod := "module example.com/cligentest\n\n" +
		"go 1.27.5\n\n" +
		"require github.com/lachaloupe/cli v0.0.0\n\n" +
		"replace github.com/lachaloupe/cli => " + filepath.ToSlash(root) + "\n"

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0644); err != nil {
		t.Fatal(err)
	}

	filename := filepath.Join(dir, "main.go")
	if err := os.WriteFile(filename, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}

	return filename
}

func TestRunBeforeHelperExists(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// The source uses RootArgsFrom, which only exists once generated.
	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler:  Root,
	Commands: []*cli.Command{{Name: "child", Handler: Child}},
}

type RootArgs struct{ Debug bool }

func Root(ctx context.Context, args RootArgs) error { return nil }

func Child(ctx context.Context) error {
	_ = RootArgsFrom(ctx).Debug
	return nil
}

func main() { CLI.Main() }
`)

	if err := Run(context.Background(), Args{Source: source}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(strings.TrimSuffix(source, ".go") + ".cli.go")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(data), "func RootArgsFrom(ctx context.Context) RootArgs {") {
		t.Fatalf("helper not generated:\n%s", data)
	}
}

func TestRunReportsGenerationErrorFirst(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// Both a missing helper (a type error) and a generation error.
	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler:  Root,
	Commands: []*cli.Command{{Name: "child", Handler: Child}},
}

type RootArgs struct {
	//cli:requried
	Debug bool
}

func Root(ctx context.Context, args RootArgs) error { return nil }

func Child(ctx context.Context) error {
	_ = RootArgsFrom(ctx).Debug
	return nil
}

func main() { CLI.Main() }
`)

	err := Run(context.Background(), Args{Source: source})
	if err == nil {
		t.Fatal("expected error")
	}

	first, rest, _ := strings.Cut(err.Error(), "\n")
	if !strings.Contains(first, `unknown directive "//cli:requried"`) || !strings.Contains(rest, "RootArgsFrom") {
		t.Fatalf("got error:\n%s", err)
	}
}

func TestRunKeepsOutputOnFailure(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	//cli:requried
	Name string
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)

	output := strings.TrimSuffix(source, ".go") + ".cli.go"
	previous := "// Code generated by cligen. DO NOT EDIT.\n\npackage main\n\nfunc init() {\n\tCLI.Register(nil)\n}\n"
	if err := os.WriteFile(output, []byte(previous), 0644); err != nil {
		t.Fatal(err)
	}

	if err := Run(context.Background(), Args{Source: source}); err == nil {
		t.Fatal("expected error")
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}

	if string(data) != previous {
		t.Fatalf("output changed after failed generation:\n%s", data)
	}
}

func TestAWSDefaultWithoutAtFile(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	//cli:default=@aws:ssm:/app/db-url
	URL string

	//cli:default=@@aws:literal
	Literal string
}

func Run(ctx context.Context, args Args) error { return nil }
`)

	// The aws provider resolves @aws: before files, so the default is not literal.
	if _, err := Parse(source, []string{"aws"}, nil); err != nil {
		t.Fatalf("with the aws provider: %v", err)
	}

	// Without it, the default would silently become the literal value.
	if _, err := Parse(source, nil, nil); err == nil || !strings.Contains(err.Error(), "starts with @") {
		t.Fatalf("without the aws provider: got %v, want an error about @", err)
	}
}

func TestProjectPackageNamedEncoding(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	for _, test := range []struct {
		name  string
		field string
		want  []string // the names the standard encoding package is imported as
	}{
		{name: "native fields", field: "Debug bool"},
		{name: "text unmarshaler field", field: "Level Level", want: []string{"encoding2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := testModule(t, `package main

import (
	"context"

	"example.com/cligentest/encoding"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run, Renderer: encoding.JSON}

type Level int

func (l *Level) UnmarshalText(b []byte) error { return nil }

type Args struct {
	`+test.field+`
}

func Run(ctx context.Context, args Args) error { return nil }
`)

			dir := filepath.Join(filepath.Dir(source), "encoding")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}

			pkg := "package encoding\n\nimport \"github.com/lachaloupe/cli\"\n\n" +
				"func JSON(cmds []*cli.Command) string { return \"\" }\n"
			if err := os.WriteFile(filepath.Join(dir, "encoding.go"), []byte(pkg), 0644); err != nil {
				t.Fatal(err)
			}

			gen, err := Parse(source, nil, nil)
			if err != nil {
				t.Fatal(err)
			}

			if got := gen.Imports["example.com/cligentest/encoding"]; len(got) != 1 || got[0] != "encoding" {
				t.Errorf("project package imported as %v, want [encoding]", got)
			}

			if got := gen.Imports["encoding"]; !slices.Equal(got, test.want) {
				t.Errorf("standard encoding imported as %v, want %v", got, test.want)
			}
		})
	}
}

func TestAtDefaultWithLookup(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// The command's Lookup runs before files are read, so it may resolve @vault: itself.
	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run, Lookup: vault}

func vault(ctx context.Context, arg *cli.Arg, s string) (string, bool, error) {
	return s, false, nil
}

type Args struct {
	//cli:default=@vault:db/password
	Password string
}

func Run(ctx context.Context, args Args) error { return nil }
`)

	if _, err := Parse(source, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestUnexportedFieldTypeFromOtherPackage(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"github.com/lachaloupe/cli"

	"example.com/cligentest/tasks"
)

var CLI = cli.Command{Handler: tasks.Add}
`)

	dir := filepath.Join(filepath.Dir(source), "tasks")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}

	pkg := `package tasks

import "context"

type priority int

func (p *priority) UnmarshalText(b []byte) error { return nil }

type AddArgs struct {
	Priority priority
}

func Add(ctx context.Context, args AddArgs) error { return nil }
`
	if err := os.WriteFile(filepath.Join(dir, "tasks.go"), []byte(pkg), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := Parse(source, nil, nil)
	want := `tasks.AddArgs: type tasks.priority of "Priority" is not exported, so the generated code cannot refer to it`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %v, want %q", err, want)
	}
}

// writeFile writes a file of the module whose main.go is source, creating its directory.
func writeFile(t *testing.T, source, name, content string) {
	t.Helper()

	path := filepath.Join(filepath.Dir(source), name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// generateAndBuild generates the module whose main.go is source, builds it, and returns
// the generated file.
func generateAndBuild(t *testing.T, source string) string {
	t.Helper()

	if err := Run(context.Background(), Args{Source: source}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(strings.TrimSuffix(source, ".go") + ".cli.go")
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = filepath.Dir(source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s\ngenerated:\n%s", err, out, data)
	}

	return string(data)
}

func TestHelpersForStructsOfTheSameName(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"example.com/cligentest/container"
	img "example.com/cligentest/image"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "image", Handler: img.Run, Commands: []*cli.Command{{Name: "ls", Handler: ImageLs}}},
		{Name: "container", Handler: container.Run, Commands: []*cli.Command{{Name: "ls", Handler: ContainerLs}}},
	},
}

func ImageLs(ctx context.Context) error {
	_ = ImageArgsFrom(ctx).All
	return nil
}

func ContainerLs(ctx context.Context) error {
	_ = ContainerArgsFrom(ctx).All
	return nil
}

func main() { CLI.Main() }
`)

	for _, pkg := range []string{"image", "container"} {
		writeFile(t, source, pkg+"/"+pkg+".go", "package "+pkg+"\n\nimport \"context\"\n\n"+
			"type Args struct{ All bool }\n\nfunc Run(ctx context.Context, args Args) error { return nil }\n")
	}

	generated := generateAndBuild(t, source)
	// Helpers are named after the package, not the import alias.
	for _, want := range []string{"func ImageArgsFrom(ctx context.Context) img.Args {", "func ContainerArgsFrom(ctx context.Context) container.Args {"} {
		if !strings.Contains(generated, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestImportAliasedToLastPathElement(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// The package at example.com/cligentest/foo is declared as foopkg.
	source := testModule(t, `package main

import (
	foo "example.com/cligentest/foo"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: foo.Run}

func main() { CLI.Main() }
`)

	writeFile(t, source, "foo/foo.go", "package foopkg\n\nimport \"context\"\n\n"+
		"func Run(ctx context.Context) error { return nil }\n")

	generated := generateAndBuild(t, source)
	if !strings.Contains(generated, `foo "example.com/cligentest/foo"`) {
		t.Errorf("import not aliased:\n%s", generated)
	}
}

func TestByteAndRuneFields(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	B  byte
	R  rune
	Bs []byte
	Rs []rune
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)

	gen, err := Parse(source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := []string{}
	for _, arg := range gen.Cmds[0].Args {
		got = append(got, arg.Type)
	}

	if want := []string{"uint8", "int32", "[]uint8", "[]int32"}; !slices.Equal(got, want) {
		t.Errorf("got types %v, want %v", got, want)
	}

	generateAndBuild(t, source)
}

func TestStripName(t *testing.T) {
	for _, test := range []struct{ doc, want string }{
		{"Deploy deploys the service.", "Deploys the service."},
		{"Deploy this service to production.", "Deploy this service to production."},
		{"Copy copies files.", "Copies files."},
		{"Apply applies the plan.", "Applies the plan."},
		{"RunDeploy deploys the service.", "Deploys the service."},
		{"Build was split in two.", "Build was split in two."},
		{"Build has two steps.", "Build has two steps."},
		{"Build images for all services.", "Build images for all services."},
		{"Remove stale caches.", "Remove stale caches."},
		{"Remove caches older than a week.", "Caches older than a week."},
		{"RunLs lists.", "Lists."},
		{"RunLs lists\nimages.", "Lists\nimages."},
		{"RunPrune removes, then reports.", "Removes, then reports."},
	} {
		if got := stripName(test.doc, strings.Fields(test.doc)[0]); got != test.want {
			t.Errorf("stripName(%q) = %q, want %q", test.doc, got, test.want)
		}
	}
}

func TestPositionalNamedLikeFlagAlias(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"
	"fmt"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	//cli:alias=src
	Source string

	//cli:arg
	Src string
}

func Run(ctx context.Context, args Args) error {
	fmt.Printf("%s %s\n", args.Source, args.Src)
	return nil
}

func main() { CLI.Main() }
`)

	generateAndBuild(t, source)

	cmd := exec.Command("go", "run", ".", "--source", "a", "b")
	cmd.Dir = filepath.Dir(source)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}

	if got := strings.TrimSpace(string(out)); got != "a b" {
		t.Fatalf("got %q, want %q", got, "a b")
	}
}

func TestHelperUsedButAmbiguous(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	for _, test := range []struct {
		name, source, want string
	}{
		{
			name: "same struct for two commands",
			source: `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "a", Handler: Run, Commands: []*cli.Command{{Name: "ls", Handler: Ls}}},
		{Name: "b", Handler: Run, Commands: []*cli.Command{{Name: "ls", Handler: Ls}}},
	},
}

type Args struct{ All bool }

func Run(ctx context.Context, args Args) error { return nil }

func Ls(ctx context.Context) error {
	_ = ArgsFrom(ctx).All
	return nil
}
`,
			want: "ArgsFrom is not generated, as Args is used by several commands with subcommands: use ctx.Value(cli.Args(path)) instead",
		},
		{
			name: "structs of the same name",
			source: `package main

import (
	"context"

	"example.com/cligentest/image"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "a", Handler: Run, Commands: []*cli.Command{{Name: "ls", Handler: Ls}}},
		{Name: "image", Handler: image.Run, Commands: []*cli.Command{{Name: "ls", Handler: Ls}}},
	},
}

type Args struct{ All bool }

func Run(ctx context.Context, args Args) error { return nil }

func Ls(ctx context.Context) error {
	_ = ArgsFrom(ctx).All
	return nil
}
`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := testModule(t, test.source)
			writeFile(t, source, "image/image.go", "package image\n\nimport \"context\"\n\n"+
				"type Args struct{ All bool }\n\nfunc Run(ctx context.Context, args Args) error { return nil }\n")

			err := Run(context.Background(), Args{Source: source})
			if test.want == "" {
				// The local Args keeps ArgsFrom; image.Args gets ImageArgsFrom.
				if err != nil {
					t.Fatal(err)
				}
				return
			}

			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got error %v, want %q", err, test.want)
			}
		})
	}
}

func TestHelperRenamedAfterGeneration(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// ArgsFrom exists for image.Args until a local Args also needs a helper.
	source := testModule(t, `package main

import (
	"context"

	"example.com/cligentest/image"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "image", Handler: image.Run, Commands: []*cli.Command{{Name: "ls", Handler: Ls}}},
	},
}

func Ls(ctx context.Context) error {
	_ = ArgsFrom(ctx).All
	return nil
}

func main() { CLI.Main() }
`)
	writeFile(t, source, "image/image.go", "package image\n\nimport \"context\"\n\n"+
		"type Args struct{ All bool }\n\nfunc Run(ctx context.Context, args Args) error { return nil }\n")

	generateAndBuild(t, source)

	writeFile(t, source, "local.go", `package main

import "context"

type Args struct{ All bool }

func Run(ctx context.Context, args Args) error { return nil }
`)

	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}

	updated := strings.Replace(string(data), `Commands: []*cli.Command{
		{Name: "image"`, `Commands: []*cli.Command{
		{Name: "local", Handler: Run, Commands: []*cli.Command{{Name: "ls", Handler: Ls}}},
		{Name: "image"`, 1)
	if err := os.WriteFile(source, []byte(updated), 0644); err != nil {
		t.Fatal(err)
	}

	err = Run(context.Background(), Args{Source: source})
	want := "ArgsFrom no longer returns image.Args, as several structs are named Args: use ImageArgsFrom instead"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %v, want %q", err, want)
	}
}

func TestHelperRemovedAfterGeneration(t *testing.T) {
	for _, marker := range []bool{true, false} {
		t.Run(map[bool]string{true: "marker", false: "no-marker"}[marker], func(t *testing.T) { helperRemovedAfterGeneration(t, marker) })
	}
}

func helperRemovedAfterGeneration(t *testing.T, marker bool) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// ArgsFrom exists while the root has subcommands.
	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler:  Run,
	Commands: []*cli.Command{{Name: "ls", Handler: Ls}},
}

type Args struct{ All bool }

func Run(ctx context.Context, args Args) error { return nil }

func Ls(ctx context.Context) error {
	_ = ArgsFrom(ctx).All
	return nil
}

func main() { CLI.Main() }
`)

	generateAndBuild(t, source)

	// A generated file edited by hand may have lost its marker.
	if !marker {
		output := strings.TrimSuffix(source, ".go") + ".cli.go"
		generated, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(output, []byte(strings.Replace(string(generated), "\nfunc init() {", "\nfunc init(){", 1)), 0644); err != nil {
			t.Fatal(err)
		}
	}

	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}

	updated := strings.Replace(string(data), `
	Commands: []*cli.Command{{Name: "ls", Handler: Ls}},`, "", 1)
	if err := os.WriteFile(source, []byte(updated), 0644); err != nil {
		t.Fatal(err)
	}

	err = Run(context.Background(), Args{Source: source})
	want := "ArgsFrom is no longer generated"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %v, want %q", err, want)
	}
}

func TestRegenerateWithPackageNamedCli(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// A previously generated helper returns a type of a project package named cli.
	source := testModule(t, `package main

import (
	"context"

	app "example.com/cligentest/cli"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "app", Handler: app.Run, Commands: []*cli.Command{{Name: "ls", Handler: Ls}}},
	},
}

func Ls(ctx context.Context) error {
	_ = ArgsFrom(ctx).All
	return nil
}

func main() { CLI.Main() }
`)
	writeFile(t, source, "cli/cli.go", "package cli\n\nimport \"context\"\n\n"+
		"type Args struct{ All bool }\n\nfunc Run(ctx context.Context, args Args) error { return nil }\n")

	generateAndBuild(t, source)
	generated := generateAndBuild(t, source)

	if !strings.Contains(generated, `"github.com/lachaloupe/cli"`) || strings.Contains(generated, `cli2 "github.com/lachaloupe/cli"`) {
		t.Fatalf("runtime not imported as cli:\n%s", generated)
	}
}

func TestMissingSubcommandBeforeRequired(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler:  Root,
	Commands: []*cli.Command{{Name: "run", Handler: Child}},
}

type RootArgs struct {
	//cli:required
	Token string
}

func Root(ctx context.Context, args RootArgs) error { return nil }

func Child(ctx context.Context) error { return nil }

func main() { CLI.Main() }
`)

	generateAndBuild(t, source)

	// go run reports any failure as status 1, so run the binary itself.
	// On Windows, exec only finds a program by its full path with an extension.
	app := filepath.Join(filepath.Dir(source), "app")
	if runtime.GOOS == "windows" {
		app += ".exe"
	}
	build := exec.Command("go", "build", "-o", app, ".")
	build.Dir = filepath.Dir(source)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	cmd := exec.Command(app)
	out, err := cmd.CombinedOutput()

	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 {
		t.Fatalf("got %v, want exit status 2\n%s", err, out)
	}

	if !strings.Contains(string(out), "Subcommands:") || strings.Contains(string(out), "missing required") {
		t.Fatalf("want the help with subcommands, got:\n%s", out)
	}
}

func TestDotCommandName(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{{Name: "..", Handler: Run}},
}

func Run(ctx context.Context) error { return nil }
`)

	_, err := Parse(source, nil, nil)
	if err == nil || !strings.Contains(err.Error(), `invalid Name: ".."`) {
		t.Fatalf("got %v, want an invalid name error", err)
	}
}

func TestPackageNamedLikeGeneratedLocal(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"example.com/cligentest/cmd"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: cmd.Serve}
`)
	writeFile(t, source, "cmd/cmd.go", "package cmd\n\nimport \"context\"\n\nfunc Serve(ctx context.Context) error { return nil }\n")

	_, err := Parse(source, nil, nil)
	want := `package "example.com/cligentest/cmd" is imported as "cmd", which the generated code uses as a local name: import it under another name`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want %q", err, want)
	}
}

func TestCommandsBeforeName(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Commands: []*cli.Command{{Name: "run", Handler: Run}}, Name: "container"},
	},
}

func Run(ctx context.Context) error { return nil }
`)

	gen, err := Parse(source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := gen.Cmds[0].Commands[0].Commands[0].Path; got != "/container/run" {
		t.Fatalf("got path %q, want /container/run", got)
	}
}

func TestStructPackageNamedLikeGeneratedLocal(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// The struct of the handler comes from a package imported as s, like the generated
	// struct variable; Context, which is not copied, may use any name.
	source := testModule(t, `package main

import (
	"context"

	s "example.com/cligentest/settings"
	v "example.com/cligentest/vlog"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run, Context: v.With}

func Run(ctx context.Context, args s.Args) error { return nil }

func main() { CLI.Main() }
`)
	writeFile(t, source, "settings/settings.go", "package settings\n\ntype Level int\n\nfunc (l *Level) UnmarshalText(b []byte) error { return nil }\n\ntype Args struct{ Level Level }\n")
	writeFile(t, source, "vlog/vlog.go", "package vlog\n\nimport \"context\"\n\nfunc With(ctx context.Context) context.Context { return ctx }\n")

	generateAndBuild(t, source)
}

// generateAWSAndBuild generates the module whose main.go is source with the aws provider,
// with the AWS SDK requirements of the aws example so that the build needs no download,
// builds it, and returns the generated file.
func generateAWSAndBuild(t *testing.T, source string) string {
	t.Helper()

	mod, err := os.ReadFile(filepath.Join("testdata", "11-aws", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}

	requires := []string{}
	for line := range strings.Lines(string(mod)) {
		if strings.HasPrefix(line, "\tgithub.com/aws/") {
			requires = append(requires, strings.TrimSuffix(strings.TrimSpace(line), " // indirect"))
		}
	}

	dir := filepath.Dir(source)
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}

	data = append(data, []byte("\nrequire (\n\t"+strings.Join(requires, "\n\t")+"\n)\n")...)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), data, 0644); err != nil {
		t.Fatal(err)
	}

	sum, err := os.ReadFile(filepath.Join("testdata", "11-aws", "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, source, "go.sum", string(sum))

	if err := Run(context.Background(), Args{Source: source, Provider: []string{"aws"}}); err != nil {
		t.Fatal(err)
	}

	generated, err := os.ReadFile(strings.TrimSuffix(source, ".go") + ".cli.go")
	if err != nil {
		t.Fatal(err)
	}

	build := exec.Command("go", "build", "./...")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s\ngenerated:\n%s", err, out, generated)
	}

	return string(generated)
}

func TestAWSProviderWithProjectPackageNamedConfig(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"github.com/lachaloupe/cli"

	"example.com/cligentest/config"
)

var CLI = cli.Command{
	Handler: config.Run,
}

func main() { CLI.Main() }
`)
	writeFile(t, source, "config/config.go", "package config\n\nimport \"context\"\n\n"+
		"type Args struct{ Name string }\n\nfunc Run(ctx context.Context, args Args) error { return nil }\n")

	if generated := generateAWSAndBuild(t, source); !strings.Contains(generated, "config2.LoadDefaultConfig") {
		t.Errorf("the AWS config package is not renamed:\n%s", generated)
	}
}

func TestAWSProviderWithPackageLevelConfig(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var config = "settings.toml"

var CLI = cli.Command{Handler: Run}

func Run(ctx context.Context) error {
	_ = config
	return nil
}

func main() { CLI.Main() }
`)

	if generated := generateAWSAndBuild(t, source); !strings.Contains(generated, "config2.LoadDefaultConfig") {
		t.Errorf("the AWS config package is not renamed:\n%s", generated)
	}
}

func TestPackageDeclaresReservedName(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import "github.com/lachaloupe/cli"

var errors = 0

var CLI = cli.Command{}

func main() { CLI.Main() }
`)

	_, err := Parse(source, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "the package declares errors") {
		t.Fatalf("got %v, want a reserved name error", err)
	}
}

func TestCanImport(t *testing.T) {
	for _, test := range []struct {
		from, to string
		want     bool
	}{
		{"example.com/m", "example.com/m/internal/x", true},
		{"example.com/m/cmd", "example.com/m/internal/x", true},
		{"example.com/m", "example.com/m/tasks/internal/level", false},
		{"example.com/m/tasks/sub", "example.com/m/tasks/internal/level", true},
		{"example.com/mx", "example.com/m/internal/x", false},
		{"example.com/m", "internal/poll", false},
		{"example.com/m", "example.com/other/pkg", true},
	} {
		if got := canImport(test.from, test.to); got != test.want {
			t.Errorf("canImport(%q, %q) = %t, want %t", test.from, test.to, got, test.want)
		}
	}
}

func TestEmptyListClearsSliceFromNew(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"
	"fmt"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
	New:     func() Args { return Args{Tags: []string{"a"}} },
}

type Args struct{ Tags []string }

func Run(ctx context.Context, args Args) error {
	fmt.Println(len(args.Tags))
	return nil
}

func main() { CLI.Main() }
`)

	generateAndBuild(t, source)

	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, "1"},
		{[]string{"--tags", "[]"}, "0"},
	} {
		cmd := exec.Command("go", append([]string{"run", "."}, test.args...)...)
		cmd.Dir = filepath.Dir(source)
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != test.want {
			t.Errorf("%v: got %q, %v; want %s", test.args, out, err, test.want)
		}
	}
}

func TestInvalidStaticDefault(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	for _, test := range []struct{ field, want string }{
		{"//cli:default=ten\n\tCount int", `invalid default "ten" for "Count"`},
		{"//cli:arg=2\n\t//cli:default=a,b,c\n\tPair []string", `invalid default "a,b,c" for "Pair"`},
	} {
		source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	`+test.field+`
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)

		_, err := Parse(source, nil, nil)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("got %v, want %q", err, test.want)
		}
	}
}

func TestTypeNamedLikeNative(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"

	"example.com/cligentest/io"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	In io.Reader
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)
	writeFile(t, source, "io/io.go", "package io\n\ntype Reader struct{ S string }\n\n"+
		"func (r *Reader) UnmarshalText(b []byte) error { r.S = string(b); return nil }\n")

	generated := generateAndBuild(t, source)
	if !strings.Contains(generated, `Type: "example.com/cligentest/io.Reader"`) {
		t.Errorf("the type is not named by its import path:\n%s", generated)
	}
}

func TestImportNamesAcrossCommandVariables(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	// A's args struct has a field of example.com/cligentest/x/util, which main.go does not
	// import; B's handler is in example.com/cligentest/y/util, imported as util.
	source := testModule(t, `package main

import (
	"github.com/lachaloupe/cli"

	"example.com/cligentest/a"
	"example.com/cligentest/y/util"
)

var A = cli.Command{Handler: a.Run}

var B = cli.Command{Handler: util.Do}

func main() { A.Main() }
`)
	writeFile(t, source, "x/util/util.go", "package util\n\ntype T struct{ S string }\n\n"+
		"func (t *T) UnmarshalText(b []byte) error { t.S = string(b); return nil }\n")
	writeFile(t, source, "y/util/util.go", "package util\n\nimport \"context\"\n\nfunc Do(context.Context) error { return nil }\n")
	writeFile(t, source, "a/a.go", "package a\n\nimport (\n\t\"context\"\n\n\t\"example.com/cligentest/x/util\"\n)\n\n"+
		"type Args struct{ V util.T }\n\nfunc Run(ctx context.Context, args Args) error { return nil }\n")

	generateAndBuild(t, source)
}

func TestContextAfterNameOnRoot(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Name:    "app",
	Context: func(ctx context.Context) context.Context { return ctx },
	Handler: Run,
}

func Run(context.Context) error { return nil }

func main() { CLI.Main() }
`)

	if _, err := Parse(source, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAWSLiteralEscape(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct{ Text string }

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)
	generateAWSAndBuild(t, source)

	writeFile(t, source, "escape_test.go", `package main

import (
	"context"
	"testing"

	"github.com/lachaloupe/cli"
)

func TestEscape(t *testing.T) {
	got, ok, err := resolveNativeValue(context.Background(), &cli.Arg{Name: "text"}, "@@aws:ssm:/x")
	if got != "@aws:ssm:/x" || !ok || err != cli.ErrTyped {
		t.Errorf("plain arg: got %q, %t, %v", got, ok, err)
	}

	got, ok, err = resolveNativeValue(context.Background(), &cli.Arg{Name: "text", AtFile: true}, "@@aws:ssm:/x")
	if got != "@@aws:ssm:/x" || ok || err != nil {
		t.Errorf("at-file arg: got %q, %t, %v", got, ok, err)
	}
}
`)

	test := exec.Command("go", "test", "./...")
	test.Dir = filepath.Dir(source)
	if out, err := test.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestOptionalPositionalWithSubcommands(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler:  Run,
	Commands: []*cli.Command{{Name: "sub", Handler: RunSub}},
}

type Args struct {
	//cli:arg
	Target string
}

func Run(ctx context.Context, args Args) error { return nil }

func RunSub(ctx context.Context) error { return nil }

func main() { CLI.Main() }
`)

	if _, err := Parse(source, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTypeSwitchVariableNamedLikeHelper(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "a", Handler: Run, Commands: []*cli.Command{{Name: "b", Handler: RunB}}},
		{Name: "c", Handler: Run, Commands: []*cli.Command{{Name: "d", Handler: RunB}}},
	},
}

type Args struct{ Name string }

func Run(ctx context.Context, args Args) error { return nil }

func RunB(ctx context.Context) error { return nil }

func kind(v any) string {
	switch ArgsFrom := v.(type) {
	case string:
		return ArgsFrom
	}
	return ""
}

func main() { CLI.Main(); _ = kind }
`)

	if err := Run(context.Background(), Args{Source: source}); err != nil {
		t.Fatal(err)
	}
}

func TestSeveralCommandsInOneSpec(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var Foo, Bar = cli.Command{Handler: Run}, cli.Command{Handler: Run}

func Run(ctx context.Context) error { return nil }

func main() { Foo.Main(); Bar.Main() }
`)

	if err := Run(context.Background(), Args{Source: source}); err != nil {
		t.Fatal(err)
	}

	generated, err := os.ReadFile(strings.TrimSuffix(source, ".go") + ".cli.go")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"Foo.Register(invokeFoo)", "Bar.Register(invokeBar)"} {
		if !strings.Contains(string(generated), want) {
			t.Errorf("missing %s:\n%s", want, generated)
		}
	}
}

func TestUnexportedArgsStruct(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"github.com/lachaloupe/cli"

	"example.com/cligentest/tasks"
)

var CLI = cli.Command{Handler: tasks.Add}

func main() { CLI.Main() }
`)
	writeFile(t, source, "tasks/tasks.go", "package tasks\n\nimport \"context\"\n\n"+
		"type addArgs struct{ Name string }\n\nfunc Add(ctx context.Context, args addArgs) error { return nil }\n")

	_, err := Parse(source, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "is not exported") {
		t.Fatalf("got %v, want an error about the unexported args struct", err)
	}
}

func TestHelperDeclaredByPackage(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler:  Run,
	Commands: []*cli.Command{{Name: "ls", Handler: Ls}},
}

type Args struct{ All bool }

func Run(ctx context.Context, args Args) error { return nil }

func Ls(ctx context.Context) error { return nil }

func ArgsFrom() {}

func main() { CLI.Main() }
`)

	err := Run(context.Background(), Args{Source: source})
	if err == nil || !strings.Contains(err.Error(), "ArgsFrom is declared by the package") {
		t.Fatalf("got %v, want an error about ArgsFrom", err)
	}
}

func TestKebab(t *testing.T) {
	for name, want := range map[string]string{
		"Name":        "name",
		"DryRun":      "dry-run",
		"HTTPServer":  "http-server",
		"IPv6":        "ipv6",
		"IPv6s":       "ipv6s",
		"Int64s":      "int64s",
		"Int64Max":    "int64-max",
		"V2beta":      "v2-beta",
		"HTTPClient2": "http-client2",
		"DBName2":     "db-name2",
		"OAuth2":      "o-auth2",
		"UserIDs":     "user-ids",
		"URLs":        "urls",
		"IDIsSet":     "id-is-set",
		"JSONAsText":  "json-as-text",
		"HTTPSProxy":  "https-proxy",
		"Port2":       "port2",
		"S3Bucket":    "s3-bucket",
		"snake_case":  "snake-case",
	} {
		if got := kebab(name); got != want {
			t.Errorf("kebab(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestOldGeneratedHeaderNotDeclared(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler:  Run,
	Commands: []*cli.Command{{Name: "ls", Handler: Ls}},
}

type Args struct{ All bool }

func Run(ctx context.Context, args Args) error { return nil }

func Ls(ctx context.Context) error { return nil }

func main() { CLI.Main() }
`)
	// The output being regenerated, generated before v0.2.0, whose header has no period:
	// overlaid as Run does, its helper is not one the package declares.
	writeFile(t, source, "main.cli.go", "// Code generated by cligen DO NOT EDIT\n\npackage main\n\nfunc ArgsFrom() {}\n")
	output := filepath.Join(filepath.Dir(source), "main.cli.go")

	overlay, err := previousOutput(output)
	if err != nil {
		t.Fatal(err)
	}

	gen, err := Parse(source, nil, overlay)
	if err != nil {
		t.Fatal(err)
	}

	if err := gen.Generate(output); err != nil {
		t.Fatal(err)
	}
}

func TestGeneratedNameDeclaredByPackage(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

func Run(ctx context.Context) error { return nil }

func invokeCLI() {}

func main() { CLI.Main() }
`)

	gen, err := Parse(source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	err = gen.Generate(filepath.Join(t.TempDir(), "main.cli.go"))
	if err == nil || !strings.Contains(err.Error(), "invokeCLI is declared by the package") {
		t.Fatalf("got %v, want an error about invokeCLI", err)
	}
}

func TestLiteralAtDefault(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	//cli:default=@@here
	Mention string

	//cli:default=a,@@b
	Tags []string
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)

	gen, err := Parse(source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string][]string{}
	for _, arg := range gen.Cmds[0].Args {
		got[arg.Flag] = arg.Defaults
	}
	if !slices.Equal(got["mention"], []string{"@here"}) || !slices.Equal(got["tags"], []string{"a,@b"}) {
		t.Errorf("got %v, want the literal @ defaults", got)
	}
}

func TestUnresolvedSelectorNotAHelper(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "a", Handler: Run, Commands: []*cli.Command{{Name: "b", Handler: RunB}}},
		{Name: "c", Handler: Run, Commands: []*cli.Command{{Name: "d", Handler: RunB}}},
	},
}

type Args struct{ Name string }

func Run(ctx context.Context, args Args) error { return nil }

func RunB(ctx context.Context) error { return nil }

func use(v undefined) { _ = v.ArgsFrom }

func main() { CLI.Main() }
`)

	gen, err := Parse(source, nil, nil)
	if err != nil {
		t.Skipf("the package does not load with a type error: %v", err)
	}

	if err := gen.Generate(filepath.Join(t.TempDir(), "main.cli.go")); err != nil {
		t.Fatal(err)
	}
}

func TestReaderDefaultAfterStrict(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"
	"io"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	//cli:default=$INPUT
	//cli:default=-
	Input io.Reader
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)

	if _, err := Parse(source, nil, nil); err == nil || !strings.Contains(err.Error(), "never used") {
		t.Errorf("got %v, want the unreachable default reported", err)
	}
}

func TestDefaultsWithLookupAndAtFile(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	module := func(field string) string {
		return testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run, Lookup: lookup}

func lookup(ctx context.Context, arg *cli.Arg, s string) (string, bool, error) { return s, false, nil }

type Args struct {
`+field+`
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)
	}

	gen, err := Parse(module("\t//cli:default=@@handle\n\tName string"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The Lookup sees the default as written, as it would a typed value.
	if got := gen.Cmds[0].Args[0].Defaults; !slices.Equal(got, []string{"@@handle"}) {
		t.Errorf("with a Lookup: got %v, want @@handle as written", got)
	}

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	//cli:at-file
	//cli:default=abc
	Count int
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)
	if _, err := Parse(source, nil, nil); err == nil || !strings.Contains(err.Error(), "invalid default") {
		t.Errorf("at-file: got %v, want the invalid default reported", err)
	}
}

func TestNamesOfAnotherGeneratedFile(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct{ Name string }

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)

	other := filepath.Join(filepath.Dir(source), "other.cli.go")
	if err := os.WriteFile(other, []byte("// Code generated by cligen. DO NOT EDIT.\n\npackage main\n\nfunc resolveNativeValue() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gen, err := Parse(source, []string{"aws"}, nil)
	if err == nil {
		err = gen.Generate(filepath.Join(filepath.Dir(source), "main.cli.go"))
	}
	if err == nil || !strings.Contains(err.Error(), "resolveNativeValue") {
		t.Errorf("got %v, want resolveNativeValue reported", err)
	}
}

func TestBlankCommandVariable(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var _ = cli.Command{Handler: Run}

func Run(ctx context.Context) error { return nil }

func main() {}
`)

	if _, err := Parse(source, nil, nil); err == nil || !strings.Contains(err.Error(), "declared as _") {
		t.Errorf("got %v, want the blank variable reported", err)
	}
}

func TestUpperCaseSourceExtension(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

func Run(ctx context.Context) error { return nil }

func main() { CLI.Main() }
`)
	upper := strings.TrimSuffix(source, ".go") + ".GO"
	if err := os.Rename(source, upper); err != nil {
		t.Fatal(err)
	}

	// Go does not load it: reported up front, rather than as no file to write.
	if err := Run(context.Background(), Args{Source: upper}); err == nil || !strings.Contains(err.Error(), "not a Go file") {
		t.Errorf("got %v, want the source reported as not a Go file", err)
	}
}

func TestDotImportedHandler(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"github.com/lachaloupe/cli"

	. "example.com/cligentest/handlers"
)

var CLI = cli.Command{Handler: Run}

func main() { CLI.Main() }
`)
	writeFile(t, source, "handlers/handlers.go", "package handlers\n\nimport \"context\"\n\nfunc Run(ctx context.Context) error { return nil }\n")

	if _, err := Parse(source, nil, nil); err == nil || !strings.Contains(err.Error(), "dot import") {
		t.Errorf("got %v, want the dot import reported", err)
	}
}

func TestShortAliasNegationNotReserved(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	source := testModule(t, `package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{Handler: Run}

type Args struct {
	//cli:alias=v
	Verbose bool
	NoV     string
}

func Run(ctx context.Context, args Args) error { return nil }

func main() { CLI.Main() }
`)

	if _, err := Parse(source, nil, nil); err != nil {
		t.Fatal(err)
	}
}
