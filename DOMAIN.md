# Domain

## Goals

- Go sources (handlers/structs/fields/comments) as the source of truth for CLI surfaces.
- Reduce the burden of implementing common CLI patterns.
- No magic, no runtime dependencies, no manual duplication.

## Glossary

- **cligen**: code generator that reads a `cli.Command` tree and emits `*.cli.go` glue.
- **runtime**: the `github.com/lachaloupe/cli` library consumed by generated code.
- **directive**: `//cli:` comment annotations on struct fields that shape generated CLI behavior.
- **hook**: runtime callbacks (`Context`, `New`, `Lookup`, `Open`) that customize lifecycle.
- **provider**: opt-in generation flavor (e.g. `--provider aws`) that installs hooks and adds dependencies on the consumer side.

## Architecture

- Struct fields become flags/positionals; comments become help text.
- Directives and comments cover common use-cases; hooks and explicit fields on `cli.Command`/`cli.Arg` are the escape hatch and always take precedence over generated values.
- Runtime has zero external dependencies; providers add dependencies on the CLI user's side.
- Command trees can span multiple packages.
- Panics for programmatic misuses; errors for user input.

## Testing

- End-to-end golden tests (`cmd/cligen/testdata`) are the primary coverage tool.
- Parser and help behavior have table-driven unit tests in the runtime package (`parse_test.go`).
- Unit tests only where isolation is needed.
- `make test` runs everything with local Go or, without it, in a `golang` container.

## Invariants

- `Parse` mutates the command tree in place.
  Callers needing independent parses must build a fresh tree.
- Generated code builds a fresh tree on every run, so the user's `cli.Command` value is only a declaration.
- Anything the generator can check (directives, field types, flag conflicts, positional shapes) fails at generation time rather than at run time.

## Parser Behavior

- Flags and positional values mix freely; positional values are collected and assigned once a command's arguments end, so a variadic positional never swallows flags.
  Except a `Rest` one (`//cli:rest`): its first value ends the flags, as `--` does, so that a command it runs gets its own flags; the flags before that value are still the command line's.
  `--` ends flag parsing; a lone `-` and negative numbers are values unless a flag has that name.
- A flag that takes a value takes the next token, unless it is `--` or a flag the command path defines, which reports the value as missing.
  Known limitation, kept on purpose: an unknown token that starts with a dash is the value, so a mistyped flag such as `--output --verbsoe` is taken as the value without an error. Rejecting it would make every value that starts with a dash, such as `--s -h`, need `--s=-h`.
- Flags are inherited: a flag is accepted anywhere after the command that declares it, nearest declaration first.
  The generator rejects a flag, alias or `no-` form that shadows an ancestor's.
- Defaults are applied after the whole path is parsed, only to arguments not given, so they replace nothing and have no side effects when overridden.
  A required argument sure to be missing, not given and with no default, is reported before any value is resolved; the others are checked after defaults.
- Bool flags are implicitly `true` when specified without a value.
  Only a following `true` or `false` is consumed as the flag value; other `strconv.ParseBool` spellings (`0`, `1`, `t`, ...) stay positional values.
  Known limitation, kept on purpose: a positional value `true` or `false` right after a bool flag is taken by it, so `-n false` with a positional `<word>` reports `<word>` missing; write `-n=true false`.
  `--flag=value` takes any valid bool spelling.
- `--[no-]flag`: bool flags automatically support negation, through their name or a long alias, as help shows them; `--no-flag=value` is rejected.
  A single-letter alias has no negation: it stands for the flag's short form.
  Conflict detection prevents user-defined args named `no-X` when `X` is a bool.
- Positionals are consumed before subcommand matching, so a command with subcommands only takes fixed-count positionals (enforced by the generator); a subcommand name is matched once the required ones are filled.
- A command with subcommands invoked alone prints an error and its help to stderr and exits with status 2; its handler runs before its subcommands' handlers, and may return a context for them.
- `@path` reads a file only on `//cli:at-file` fields.
- `--version`, and a `version` subcommand on a root with subcommands and no positionals, are built in when `cli.Version` is set; they bypass all handlers.

## Known Issues

- Help text from doc comments drops the function name prefix (Go convention) only when it is followed by a third-person verb ("RunLs lists images." becomes "Lists images."); other comments are used as is.
  Use explicit `Help` field to override.
