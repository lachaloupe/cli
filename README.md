# cli

[![Go Reference](https://pkg.go.dev/badge/github.com/lachaloupe/cli.svg)](https://pkg.go.dev/github.com/lachaloupe/cli)
[![Go Report Card](https://goreportcard.com/badge/github.com/lachaloupe/cli)](https://goreportcard.com/report/github.com/lachaloupe/cli)
[![CI](https://github.com/lachaloupe/cli/actions/workflows/test.yml/badge.svg)](https://github.com/lachaloupe/cli/actions/workflows/test.yml)

Generate command-line interfaces from Go code.

`cligen` reads a `cli.Command`, infers the CLI surface from your handler signature, and writes the generated glue into `*.cli.go`.
Handlers and subcommands can live in the same package as the root command or in imported packages.

## Install

```bash
# runtime dependency used by the generated CLI
go get github.com/lachaloupe/cli@v0.3.0

# tool-only dependency used by go generate
go get -tool github.com/lachaloupe/cli/cmd/cligen@v0.3.0
```

`cligen` can also be installed as a standalone binary with `go install github.com/lachaloupe/cli/cmd/cligen@<version>`.

## Quick start

```go
package main

import (
	"context"
	"fmt"

	"github.com/lachaloupe/cli"
)

//go:generate go tool cligen

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	Name string
}

func Run(ctx context.Context, args Args) error {
	fmt.Println("hello", args.Name)
	return nil
}

func main() {
	CLI.Main()
}
```

```bash
# generate app.cli.go
go generate ./...

# build the binary
go build

# run it
./app --name alice
```

See [01-minimal](./cmd/cligen/testdata/01-minimal).

## How it works

Start with a `cli.Command` and a handler.
If the handler takes an argument struct, `cligen` inspects that struct and turns its fields into flags or positional arguments.
Comments become help text.
A handler's doc comment that follows the Go convention loses the handler name: `// Remove removes files.` becomes `Removes files.`, but so can an imperative one, when the word after the name reads as a verb: `// Remove stale caches.` is kept, while `// Remove caches older than a week.` becomes `Caches older than a week.`; set `Help:` on the command to word it yourself.
Then `CLI.Main()` runs the generated parser and calls your handler.

The generator resolves handler symbols across imported packages too, which makes it easy to split larger CLIs into modules without giving up generated parsing.

```go
import (
	"example.com/myapp/image"
	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{
			Name:    "image",
			Handler: image.RunLs,
		},
	},
}
```

## From Go fields to CLI UX

This:

```go
type Args struct {
	// Pattern to search for.
	//cli:required
	//cli:arg
	Pattern string

	// Files or directories to search in.
	//cli:arg
	Paths []string

	// Match case-insensitively.
	//cli:alias=i
	IgnoreCase bool

	// Stop after this many matches.
	//cli:alias=m
	//cli:default=10
	MaxCount uint
}
```

becomes a CLI like:

```bash
# pattern and paths are positional
./app error ./cmd ./internal

# flags come from the other fields
./app error . -i -m 25

# generated help reflects comments and defaults
./app --help
```

This is the core model:

- any struct fields become CLI typed inputs, unexported ones too when the struct is in the package of the generated file (from another package, only exported fields can be set)
- field names become kebab-case flags: `DryRun` is `--dry-run`, `HTTPServer` is `--http-server`, and an initialism keeps a plural or version suffix, as in `UserIDs` (`--user-ids`) and `IPv6` (`--ipv6`)
- fields can be made positional by using the `//cli:arg` directive
- comments become help text

See [02-simple](./cmd/cligen/testdata/02-simple).

## Directives

These directives shape the generated CLI.

### Core directives

| Directive | Meaning |
| --- | --- |
| `//cli:arg` | Make the field positional. A scalar consumes one value. A slice consumes the remaining values. |
| `//cli:arg=N` | Make the field positional and consume exactly `N` values; an optional one may be left out, but not given fewer. |
| `//cli:arg=-1` | For slice fields, consume all remaining positional values. |
| `//cli:rest` | For a slice field, consume all remaining positional values, and end the flags at its first value: it and every token after it are its values, as after `--`, so `app run IMAGE sh -c 'echo hi'` passes `-c` on, as `docker run` does. |
| `//cli:required` | Require the argument to be present. |
| `//cli:alias=x` | Add a short or alternate name. On command handlers, it adds a command alias. |
| `//cli:default=value` | Set a default value. Multiple defaults are allowed and are tried in order. |
| `//cli:default?=value` | Optional default. Like `//cli:default=` but skips when any referenced environment variable is unset or empty. |
| `//cli:enum` | Discover enum choices from `Strings() []string`. |
| `//cli:enum=value` | Add an allowed enum choice. |
| `//cli:path=...` | Apply path validation to `string` and `[]string` fields. |
| `//cli:at-file` | Accept `@path` to read the value from a file (`@@` passes a literal `@`). |

Unknown directives are rejected by `cligen`, so a typo such as `//cli:requried` fails generation instead of being ignored.

### Path directives

| Directive | Meaning |
| --- | --- |
| `//cli:path=exists` | Path must exist. |
| `//cli:path=not-exists` | Path must not exist. |
| `//cli:path=dir` | Path must be a directory. |
| `//cli:path=file` | Path must be a regular file. |
| `//cli:path=mkdir` | Create the parent directory once the other path checks pass. With `dir`, create the directory itself, before the checks. A command line that fails removes the empty directories it created. Mode defaults to 755. |
| `//cli:path=mkdir:700` | Same as `mkdir` with a custom octal permission mode. |
| `//cli:path=symlink` | Path must be a symlink. |
| `//cli:path=abs` | Path must be absolute. |
| `//cli:path=rel` | Path must be relative. |
| `//cli:path=exec` | Path must be an executable file, not a directory. |
| `//cli:path=clean` | Path must not backtrack outside its lexical root. |
| `//cli:path=empty` | Path must be an empty directory. |
| `//cli:path=glob` | Value must be a valid glob pattern. |
| `//cli:path=.ext` | Path must use one of the allowed file extensions. The case is ignored on purpose, so `.jpg` accepts a camera's `IMG_0001.JPG` on every system, and `.c` accepts `main.C` too; an extension may have several dots, as `.tar.gz`. |

See [07-cp](./cmd/cligen/testdata/07-cp).

## Enums

Enum handling is opt-in.

- add `//cli:enum` to discover choices from `Strings() []string`
- non-native types can supply choices by implementing `Strings() []string`
- add one or more `//cli:enum=value` directives to define or extend the choice list

This works well with named types that already implement `encoding.TextUnmarshaler`.

```go
type Mode string

func (Mode) Strings() []string { return []string{"fast", "safe"} }

func (m *Mode) UnmarshalText(text []byte) error { ... }

type Args struct {
	//cli:enum
	Mode Mode

	//cli:enum=text
	//cli:enum=json
	Format string
}
```

See [06-git](./cmd/cligen/testdata/06-git).

## Native type parsing

Built-in scalar types are parsed automatically, and so are slices of those types.
Types supporting the `encoding.TextUnmarshaler` interface are supported too, which makes common standard-library types work out of the box.

For generated CLIs, that `encoding.TextUnmarshaler` path is the expected extension point for non-native field types.
`cligen` rejects a field whose type is neither native nor implements `encoding.TextUnmarshaler` (on its pointer), so this is caught at generation time.
Such types may be declared in any package, including the package of an args struct imported from elsewhere.

Examples include:

- `time.Duration`
- `url.URL`
- `mail.Address`
- `net.IPNet`
- `net.HardwareAddr`

```bash
./app --timeout 5s --proxy http://proxy.internal:8080 --url https://example.com/upload
```

See [05-curl](./cmd/cligen/testdata/05-curl).

## Slices

Slices are first-class CLI inputs.

- slice flags append one value per occurrence
- the first value given on the command line replaces the slice default
- a slice flag value in brackets is a CSV list that replaces the values given before it: `--tag '[b,c]'`, or `--tag '[]'` to clear the slice; positional values are always taken literally
- slice positional arguments can consume the remaining values
- slice defaults use CSV syntax

```bash
./app --percentiles 90 --percentiles 99 120 150 180 300
```

See [09-percentile](./cmd/cligen/testdata/09-percentile).

## Parser behavior

Common forms are supported:

```bash
./app --name alice
./app --name=alice
./app -v
./app -v=false
./app --no-v
./app -- -dash-file.txt
```

- Flags and positional values can be mixed in any order: `./app pattern . -i` works even when the last positional takes all remaining values.
- `--` stops flag parsing, which is useful when positional values start with `-`.
- A lone `-` is a value (conventionally stdin), and so is a negative number such as `-5`, unless a flag with that name exists.
- A positional argument is not a flag: before v0.2.0, `--src in.txt` set a positional `src`; now it is an unknown flag, and the value goes in its position.
- A flag that takes a value takes the next token as its value, unless that token is `--` or one of the command's flags, which reports the value as missing. Any other token is the value, even one that starts with a dash: `--output -x` sets output to `-x`, so a mistyped flag after it, as in `--output --verbsoe`, is not reported. Write `--output=--x` to make such a value explicit.
- A bool flag takes a following `true` or `false` as its value (`-v false`). Other bool spellings such as `1` or `t` are left as positional values, so write them inline (`-v=1`); an inline value must be a valid bool.
- Values are resolved only once the whole command line has been parsed, in the order they were given: files and URLs are read, `Lookup` and `Open` run, values are converted and validated, and `//cli:path=mkdir` creates directories. So `-h`, `--version`, a missing subcommand or required argument, or a usage error such as an unknown flag anywhere on the line is reported before anything is fetched, opened or created, and before an invalid value earlier on the line. An invalid value, such as `abc` for an int, is only found as it is resolved: values given before it have been resolved by then, except those of `//cli:path=mkdir` args, which are resolved last, after the defaults of other args, so that no directory is created for a command line that fails.
- Only the values that are kept are resolved: a flag given twice resolves its last value only, and a bracketed slice list resolves only its own items and the values after it.
- `--help`/`-h` print help to stdout; `--version` prints the version when `cli.Version` is set.
- A command that has subcommands, run without one, prints an error and the help to stderr and exits with status 2, before any value is resolved. A subcommand name is taken as the subcommand once the required positional values are given, so optional positionals do not hide the subcommands.

## Commands and handler shapes

Commands are declared as a tree.
A handler may take only `context.Context`, or `context.Context` plus an args struct, and returns an `error`, or a `context.Context` and an `error` to pass a context on to its subcommands (see [Parent handlers](#parent-handlers)).

```go
var CLI = cli.Command{
	Commands: []*cli.Command{
		{
			Name:    "login",
			Handler: RunLogin,
		},
		{
			Name:    "logout",
			Handler: RunLogout,
		},
	},
}

func RunLogin(ctx context.Context, args LoginArgs) error { ... }
func RunLogout(ctx context.Context) error { ... }
```

That gives you a command tree such as:

```bash
./app login --user alice --password secret
./app logout
```

Parent command flags are inherited: they are accepted anywhere after the command that defines them, including after a subcommand, so `./app login --verbose` works for a `--verbose` flag declared on the root.
A child cannot declare a flag (or alias, or `--no-` form) that an ancestor already declares; `cligen` reports the conflict.
Help lists inherited flags under "Options (global)" or "Options (from <command>)".

Command aliases come from `//cli:alias=` on the handler or from an `Aliases` field on the command literal.

See [03-commands](./cmd/cligen/testdata/03-commands).

### Parent handlers

A command with subcommands is never the command that runs: invoking it alone prints an error and its help to stderr and exits with status 2.
Its handler, if it has one, runs before the handler of the subcommand, for every command along the matched path.
Use it for shared setup or validation.

A parent handler can also return a context, which is passed on to its subcommands, for example to hand them a client or logger:

```go
func Root(ctx context.Context, args RootArgs) (context.Context, error) {
	return context.WithValue(ctx, userKey{}, args.User), nil
}
```

See [13-modules](./cmd/cligen/testdata/13-modules).

Command trees can be split across packages too.
For example, a root command in `main` can wire subcommands to handlers such as `image.RunLs` or `container.RunRm`, and `cligen` will load the arg structs from those imported packages.

See [04-docker](./cmd/cligen/testdata/04-docker).

## Context values

Handlers always receive a `context.Context`.
The generated code uses it for two things:

- `cli.Parent{}` stores the current command path
- `cli.Args(path)` stores the parsed args for a command path

That means a subcommand can reach back to any parent's args.

When a command has both an args struct and subcommands, `cligen` generates a typed helper:

```go
// DockerArgsFrom returns the parsed DockerArgs of the / command.
func DockerArgsFrom(ctx context.Context) DockerArgs {
	return ctx.Value(cli.Args("/")).(DockerArgs)
}
```

Subcommand handlers use it directly:

```go
func RunImageLs(ctx context.Context, args image.LsArgs) error {
	root := DockerArgsFrom(ctx)
	if root.Debug {
		// ...
	}
	return nil
}
```

The helper is named after the struct and generated in the package of the command tree, also when the struct comes from another package (`RootArgsFrom` returning `tasks.RootArgs`).
When structs of the same name from different packages both need a helper, each helper from another package is also named after its package (`ImageArgsFrom` for `image.Args`, `ContainerArgsFrom` for `container.Args`).
It is not generated when the same struct is used by several commands with subcommands, as it would be ambiguous; use `ctx.Value(cli.Args(path))` there.
Code may use a helper before it is first generated: `cligen` tolerates the resulting type errors.
If code uses a helper that is not generated, or that now returns another struct after a struct of the same name was added, `cligen` reports which name to use instead.

See [04-docker](./cmd/cligen/testdata/04-docker) and [13-modules](./cmd/cligen/testdata/13-modules).

## Standard IO

Functions `cli.Stdout`, `cli.Stderr`, and `cli.Stdin` get the standard IO streams from context.
When no value is set, they fall back to `os.Stdout`, `os.Stderr`, and `os.Stdin`.

```go
func Run(ctx context.Context, args Args) error {
	w := cli.Stdout(ctx)
	fmt.Fprintln(w, "hello")
	return nil
}
```

In tests, override them to capture output:

```go
var out bytes.Buffer
ctx = cli.WithStdout(ctx, &out)
cmds, err := cmd.Run(ctx, []string{"--name", "alice"})
```

Unlike `Main`, `Run` prints neither help nor the version: it returns `cli.ErrHelp` or `cli.ErrVersion`, and the caller prints `cli.Help(cmds)` or calls `cli.RunVersion(ctx)` itself.

See [08-head](./cmd/cligen/testdata/08-head).

## Defaults

Defaults live next to the field.

Defaults apply only when the argument is not given on the command line, so a default has no side effect (file reads, `//cli:path=mkdir`) when it is overridden.

You can provide more than one default directive.
They are evaluated in order: a strict `//cli:default=` is always used once reached, while an optional `//cli:default?=` is skipped when an environment variable it references is unset or empty. So only the last default may be strict: cligen rejects a default after a strict one, which would never be used.
This is mainly useful for environment-based fallbacks.

For example:

```go
//cli:default?=$XDG_DATA_HOME/my-app
//cli:default=$HOME/.local/share/my-app
DataDir string
```

If `XDG_DATA_HOME` is set and not empty, it wins.
Otherwise `HOME` is used.
A default that expands to an empty string is not applied.

### Strict vs optional expansion

`//cli:default=` is strict: a default is always used regardless of whether referenced environment variables are empty or unset.

`//cli:default?=` is optional: a default is skipped when any referenced environment variable is unset or empty.

```go
// Strict: always used. Produces "/commit" even when GIT_SCOPE is empty.
//cli:default=$GIT_SCOPE/commit

// Optional: skipped when GIT_SCOPE is unset or empty.
//cli:default?=$GIT_SCOPE/commit
```

Use strict defaults when the value should always apply.
Use optional defaults when a missing environment variable means the default should be skipped in favor of the next one.

Slice defaults use CSV syntax:

```go
//cli:default=50,95,99
Percentiles []float64
```

At the command line:

```bash
# append values
./app --percentiles 90 --percentiles 99

# replace the whole slice
./app --percentiles "[90,99]"

# clear the slice
./app --percentiles "[]"
```

See [09-percentile](./cmd/cligen/testdata/09-percentile).

## Value resolution

Before parsing, raw values can be resolved:

- `//cli:default=$NAME` expands an environment variable; `$$` is a literal `$`
- with `//cli:at-file`, `@path` reads the value from a file

For fields other than free-form strings (other types, enums and validated values such as paths), one trailing newline is removed from the file contents, so `echo 5 > n.txt` works with `--count @n.txt`.

Reading `@path` is opt-in per field, so values such as `@alice` or `@types/node` are passed through unchanged elsewhere.
A default starting with `@` on a field without `//cli:at-file` is rejected by `cligen`; write `@@` for a literal `@`, as in `//cli:default=@@here`, which gives `@here` without turning on file reads. On a command with its own `Lookup`, the default reaches it as written, `@@here`, as a typed value would. On an `//cli:at-file` field, `@@` gives a literal `@` too.
`cligen` cannot see a `@` that a default takes from the environment, such as `//cli:default=$TOKEN` with `TOKEN=@/run/secrets/token`: before v0.2.0 it read the file, and now it is a literal value unless the field has `//cli:at-file`.

```go
//cli:default?=$GIT_MESSAGE
//cli:default=@COMMIT_EDITMSG
//cli:at-file
Message string
```

This makes flows like these possible:

```bash
# read the request body from a file
./app --data @payload.txt https://example.com/upload

# use env first, then fall back to a file
./app commit
```

Note: on an `//cli:at-file` field, use `@@value` to pass a literal leading `@`.

See [06-git](./cmd/cligen/testdata/06-git).

## `io.Reader` inputs

`io.Reader` is a native argument type.
Values can point to:

- a local file
- `-` for stdin, which only one argument may read: a second `-` is a usage error when the user typed the first, and an error in the CLI's declarations, exit status 1, when two defaults clash
- `file://`, `http://`, or `https://` URLs
- `s3://` URLs when generated with the AWS provider

```bash
./app app.log worker.log
./app -
./app https://example.com/file.txt
```

HTTP downloads fail when the response headers, or then any read of the body, take more than 30 seconds.

Readers are closed once the last handler in the command path returns, so a subcommand can read a parent's `io.Reader` arg through `XxxFrom(ctx)`.

See [08-head](./cmd/cligen/testdata/08-head).

## AWS provider

Generate provider-aware code with:

```go
//go:generate go tool cligen --provider aws
```

That enables AWS-backed native values such as:

```bash
./app @aws:ssm:/my-app/config
./app @aws:secret:my-app/api-key
./app s3://my-bucket/object.txt
```

The generated code imports AWS SDK packages, so the consuming module must add those dependencies.

See [11-aws](./cmd/cligen/testdata/11-aws).

## Runtime hooks

The generated CLI is still just a `cli.Command`, so you can customize runtime behavior when needed.
Hook values may be plain function names, function literals, or expressions that evaluate to the expected function type.
`Command.Parse` also mutates the tree in place by storing parsed values and cleanup handlers on the command nodes, so build a fresh tree when you need independent parses.

| Hook | Purpose |
| --- | --- |
| `Context` | Transform the context before parsing and handler execution. |
| `New` | Build the initial args value before defaults and user input are applied. |
| `Lookup` | Rewrite raw string values before built-in resolution and parsing. |
| `Open` | Rewrite raw values for `io.Reader` fields before file or URL resolution. |

`Main` exits with status 2 for invalid command-line input and 1 for other errors, including values that cannot be read, such as a missing file or a failed HTTP request, invalid content read from a file, a URL or `Lookup`, and invalid defaults, such as one taken from an environment variable that holds a bad value.
A handler can report invalid input the same way, such as flags that cannot be combined, by returning a `*cli.ArgError` or `*cli.ParseError`; wrap any other error it gets from parsing so that it is not taken for one.
A handler that returns `cli.ErrHelp` itself, unwrapped, makes `Main` print the help of the command and exit with status 0.
An error from `Lookup` or `Open` counts as a failure to read the value; return `cli.InvalidValue(err)` for invalid input instead, such as a malformed reference.
A value that `Lookup` replaces counts as fetched; return it with `cli.ErrTyped` when it stands for what the user typed, such as an escaped literal, so that an invalid one is a usage error.

### `Context`

`Context` transforms the context before parsing runs.
Use it to attach values that must be available during the entire command lifecycle, including when errors happen before a handler is called.

```go
var CLI = cli.Command{
	Context: func(ctx context.Context) context.Context {
		h := slog.NewTextHandler(cli.Stderr(ctx), nil)
		return WithLogger(ctx, slog.New(h))
	},
	Commands: []*cli.Command{
		{Name: "login", Handler: RunLogin},
	},
}

func RunLogin(ctx context.Context, args LoginArgs) error {
	Logger(ctx).Info("login", "user", args.User)
	return nil
}
```

See [03-commands](./cmd/cligen/testdata/03-commands).

### `New`

`New` seeds the initial args value before defaults and user input are applied.

```go
var CLI = cli.Command{
	Handler: RunHead,
	New:     NewArgs,
}

func NewArgs() Args {
	return Args{
		Files: []io.Reader{os.Stdin},
	}
}
```

In [08-head](./cmd/cligen/testdata/08-head), this makes standard input the default when no files are passed.

The same hook can also come from an expression when you want to configure a reusable handler:

```go
var mux = func() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(http.ResponseWriter, *http.Request) {})
	return mux
}()

var CLI = cli.Command{
	Commands: []*cli.Command{
		{
			Name:    "serve",
			Handler: cli.MakeServeHTTP(mux),
		},
	},
}
```

`cli.MakeServeHTTP` uses the built-in [`cli.ServeHTTPArgs`](./serve_http.go) type, which gives the command an `--addr` flag with a default bind address.

See [12-http](./cmd/cligen/testdata/12-http).

### `Lookup`

`Lookup` rewrites raw string values before built-in parsing runs.
In practice, this is a string value provider hook.

The built-in resolver already handles `@path` file reads on `//cli:at-file` fields.
`Lookup` exists for cases where the raw value should come from somewhere else before it is parsed into the target Go type.

The main shipped example is the AWS provider.
When you generate with `--provider aws`, `cligen` installs a resolver under the hood so values like these are turned into plain strings before parsing:

```bash
./app --db-url @aws:ssm:/my-app/db-url
./app --api-key @aws:secret:my-app/api-key
```

Provider-generated lookup hooks are installed on every command in the generated tree, so subcommands get the same behavior as the root command.
They resolve `@aws:` on every argument, with or without `//cli:at-file`; write `@@aws:` for a literal `@aws:` value.

See [11-aws](./cmd/cligen/testdata/11-aws).

### `Open`

`Open` rewrites raw values for `io.Reader` fields before built-in reader handling runs.
In practice, this is a reader provider hook.

By default, `io.Reader` already understands:

- `-`
- local file paths
- `file://`
- `http://`
- `https://`

`Open` exists for cases where a value should produce a reader through another transport or container format first, such as S3 objects, compressed inputs, or archive entries.

The main shipped example is again the AWS provider.
When generated with `--provider aws`, `cligen` installs a reader resolver so this works:

```bash
./app s3://my-bucket/object.txt
```

See [11-aws](./cmd/cligen/testdata/11-aws).

### `Arg.Parse`

`Arg.Parse` is a lower-level runtime hook for manual `cli.Command` definitions.
Use it when a value should parse into a custom type or syntax that the built-in parser does not know about.

For example, to parse a date in `YYYY-MM-DD` form:

```go
cmd := cli.Command{
	Args: []*cli.Arg{
		{
			Name: "day",
			Type: "time.Time",
			Parse: func(s string) (any, error) {
				return time.Parse("2006-01-02", s)
			},
		},
	},
}
```

### `Arg.Validate`

`Arg.Validate` is the matching lower-level validation hook.
It runs after parsing and is useful for domain checks that go beyond type conversion.

For example, to require an AWS ARN shape:

```go
cmd := cli.Command{
	Args: []*cli.Arg{
		{
			Name: "role-arn",
			Type: "string",
			Validate: func(arg *cli.Arg, s string) error {
				if !strings.HasPrefix(s, "arn:aws:") {
					return fmt.Errorf("%s must be an AWS ARN", arg.Name)
				}
				return nil
			},
		},
	},
}
```

## Built-in version

If `cli.Version` is set, generated CLIs accept `--version`, and a root with subcommands and no positional arguments also gets a `version` subcommand.

It is meant to be injected at build time:

```bash
go build -ldflags="-X github.com/lachaloupe/cli.Version=v1.2.3"
```

Then:

```bash
./app --version
./app version     # when the root has subcommands and no positionals
```

prints:

```text
v1.2.3
go1.27.5 darwin/arm64
```

The version is printed without running any handler.
If `cli.Version` is empty, neither is added.
If your CLI already defines its own `version` flag or command, that one is kept; with its own `version` command, `--version` is not added either.

See [01-minimal](./cmd/cligen/testdata/01-minimal).

## Help templates

Help output is rendered by `cli.Help`, which uses the nearest `Renderer` in the matched command path.
If no command defines one, it calls `cli.DefaultRenderer`.
The default renderer is `cli.TemplateHelp`, which renders with Go's `text/template`.

The built-in template is exported as `cli.DefaultTemplate`, and you can override it per command with `Template`. If a command does not set `Template`, it reuses the nearest parent template; if no parent defines one, `cli.DefaultTemplate` is used.

Templates receive:

- `.Usage` for the rendered usage line
- `.Command` for the current command definition
- `.Commands` for the matched command path
- `.Current` for the current command's arguments
- `.Sections` for the argument sections from leaf to root; ancestor sections only list their options, which are inherited
- `.Subcommands` for the current command's subcommands
- `.Width` for the width of the label column

Argument sections expose `.Command`, `.Current`, `.Global`, `.Args`, `.Positionals`, and `.Options`. Arguments expose `.Name`, `.Label` (such as `-v, --[no-]verbose` or `[<paths>...]`), `.Aliases`, `.Type`, `.Help`, `.Defaults`, `.Choices`, `.Labels`, `.Required`, `.Option`, and `.Arg` for the original argument definition. Subcommands expose `.Name`, `.Label` (with aliases), `.Help` (the first sentence), and `.Command`.

```go
const serveTemplate = `{{define "argDetail"}}{{.Help}} ({{.Type}}{{if .Defaults}}, default: {{range $i, $default := .Defaults}}{{if $i}} | {{end}}{{$default}}{{end}}{{end}}{{if .Choices}}, choices: {{range $i, $choice := .Choices}}{{if $i}}, {{end}}{{$choice}}{{end}}{{end}}){{end}}{{.Usage}}{{if .Command.Help}}

{{.Command.Help}}{{end}}{{if .Current.Options}}

Options:
{{range $i, $arg := .Current.Options}}{{if $i}}{{"\n"}}{{end}}{{printf "  --%-14s " .Name}}{{template "argDetail" .}}{{end}}{{end}}

Routes:
  GET /healthz
  GET /readyz
`

var CLI = cli.Command{
	Commands: []*cli.Command{
		{
			Name:     "serve",
			Help:     "Run the HTTP server",
			Template: serveTemplate,
			Handler:  cli.MakeServeHTTP(Mux),
		},
	},
}
```

See [12-http](./cmd/cligen/testdata/12-http).

For complete control, replace the default renderer or set one on a command:

```go
func init() {
	cli.DefaultRenderer = func(cmds []*cli.Command) string {
		return "custom help\n"
	}
}

var CLI = cli.Command{
	Renderer: func(cmds []*cli.Command) string {
		return cli.TemplateHelp(cmds)
	},
}
```

## Example suite

The examples under [cmd/cligen/testdata](./cmd/cligen/testdata) are also golden tests.
Their checked-in `main.cli.go` files must match freshly generated output.

| Example | What it showcases |
| --- | --- |
| [01-minimal](./cmd/cligen/testdata/01-minimal) | Smallest generated CLI, help text, built-in `--version` flag |
| [02-simple](./cmd/cligen/testdata/02-simple) | Positional arguments, required values, aliases, defaults |
| [03-commands](./cmd/cligen/testdata/03-commands) | Subcommands, command aliases, `Context` hook with `slog` |
| [04-docker](./cmd/cligen/testdata/04-docker) | Larger command tree, inherited root flags, fixed and trailing positionals |
| [05-curl](./cmd/cligen/testdata/05-curl) | Native type parsing, durations, URLs, path validation |
| [06-git](./cmd/cligen/testdata/06-git) | Value resolution from env and files, command nesting |
| [07-cp](./cmd/cligen/testdata/07-cp) | Path directives, globs, relative and absolute path constraints |
| [08-head](./cmd/cligen/testdata/08-head) | `New`, `io.Reader`, `cli.Stdout`, stdin defaults |
| [09-percentile](./cmd/cligen/testdata/09-percentile) | Slice flags, slice defaults, numeric parsing |
| [10-sync](./cmd/cligen/testdata/10-sync) | Rich path validation across many path labels |
| [11-aws](./cmd/cligen/testdata/11-aws) | AWS provider, S3-backed readers |
| [12-http](./cmd/cligen/testdata/12-http) | Expression-based `Handler` hook with built-in HTTP serving |
| [13-modules](./cmd/cligen/testdata/13-modules) | Handlers and types from another package, renamed `cli` import, inherited flags, context-returning parent handler, `//cli:at-file` |

Run the end-to-end example suite with:

```bash
cd cmd/cligen
go test -run TestUsingExamples -v
```

## Development

The `Makefile` runs everything with the local Go toolchain, or in a `golang` container matching `go.mod` when Go is not installed, so Docker is enough to work on this repository:

```bash
make test       # all tests
make golden     # rewrite golden files and testdata *.cli.go after an intended change
make generate   # regenerate cmd/cligen/main.cli.go
make lint       # go vet and staticcheck
make vuln       # govulncheck
make coverage   # write coverage.html
make shell      # a shell in the Go container
```

Set `DOCKER=1` to use the container even when Go is installed.
The container runs as your user and shares the module and build caches with a local Go install (`~/go/pkg/mod`, `~/.cache/go-build`).
