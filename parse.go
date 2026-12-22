package cli

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
)

// Parse walks the command tree, parses arguments, and returns the matched command path.
//
// Flags may appear anywhere after the command that defines them, including after a
// subcommand: flags of every command in the matched path are accepted, the nearest
// definition winning; cligen rejects such shadowing in the trees it generates, but a tree
// built by hand may use it, and Help shows only the nearest definition. Positional values are collected around the flags and assigned once
// the command's arguments are exhausted, so a trailing variadic positional never swallows
// flags. "--" ends flag parsing.
//
// Values are resolved once the whole command line has been parsed, in the order they were
// given: Lookup and Open run, values are converted and validated, and path checks, which
// may create a directory, are made. So -h, --version or a usage error in the tokens, such
// as an unknown flag, anywhere on the command line is reported before anything is fetched,
// opened or created; an invalid value is found as it is resolved, after the values given
// before it. Only the values
// that are kept are resolved: a flag given twice resolves its last value, and a slice given
// a [a,b] list resolves the items of the list and those that follow. Defaults are applied
// next, and only to arguments the user did not set; required arguments are checked last.
//
// A command line that ends at a command with subcommands is an error, ErrMissingCommand,
// reported before values are resolved and before missing required arguments, so that the
// help lists the subcommands. A required argument that is not given and has no default
// is also reported before values are resolved.
//
// Parse stores parsed argument values and cleanup handlers on the command tree itself, so
// callers that need an independent parse should build a fresh tree. Values the caller set
// on the tree before the first Parse are kept, in place of defaults; a value set between
// two Parses of the same tree is replaced, like the values of the previous Parse. When
// Parse fails, including with ErrHelp or ErrVersion, it closes what it opened, such as
// io.Reader args, and keeps the cleanups the caller registered.
func (c *Command) Parse(ctx context.Context, args []string) ([]*Command, error) {
	list, err := c.parse(context.WithValue(ctx, stdinUse{}, new(*Arg)), args)
	if err != nil {
		for i := len(list) - 1; i >= 0; i-- {
			_ = list[i].closeParsed()
		}

		// A failed Parse puts the args back to the values they had before the first Parse:
		// what it resolved or took from a default, such as readers it has just closed, is
		// dropped, and so are the values of an earlier Parse.
		// Directories that mkdir created are removed when still empty, children before
		// their parents, which another arg may have created, so that a failed command line
		// leaves nothing behind.
		created := []string{}
		for _, cmd := range list {
			for _, arg := range cmd.Args {
				arg.set = false
				arg.Value = arg.initial
				created = append(created, arg.created...)
				arg.created = nil
			}
		}

		slices.SortFunc(created, func(a, b string) int { return len(b) - len(a) })
		for _, dir := range created {
			_ = os.Remove(dir)
		}
	}

	return list, err
}

func (c *Command) parse(ctx context.Context, args []string) ([]*Command, error) {
	// What a previous Parse opened and nobody closed is closed now, not leaked. Cleanups
	// the caller registered are kept for the handlers.
	for _, cmd := range c.CommandList() {
		_ = cmd.closeParsed()

		for _, arg := range cmd.Args {
			arg.created = nil
			arg.set = false

			// Values set since the first Parse, by a Parse or by the caller, give way to the
			// value the caller set before the first Parse, if any.
			if arg.seen {
				arg.Value = arg.initial
			} else {
				arg.seen = true
				arg.initial = arg.Value
			}
		}
	}

	list := []*Command{}
	next := c
	q := &queue{pinned: -1}

	for {
		list = append(list, next)

		rest, cmd, err := next.parseArgs(q, list, args)
		if err != nil {
			// An error put off for help asked for later stands, unless help comes.
			if q.deferred != nil && err != ErrHelp && err != ErrVersion {
				return list, q.deferred
			}
			return list, err
		}

		if cmd == nil {
			if q.deferred != nil {
				return list, q.deferred
			}
			break
		}

		// The version subcommand takes the flags of its ancestors, like any subcommand, and
		// no positional values; -h and --help show its help.
		if cmd.version {
			list = append(list, cmd)
			if _, _, err := cmd.parseArgs(q, list, rest); err != nil {
				return list, err
			}

			return list, ErrVersion
		}

		next = cmd
		args = rest
	}

	if leaf := list[len(list)-1]; len(leaf.Commands) != 0 {
		return list, &ParseError{Kind: ErrMissingCommand, Name: leaf.Name}
	}

	// A required argument that is sure to be missing, not given and with no default once
	// its environment variables are expanded, is reported before anything is resolved.
	for _, cmd := range list {
		for _, arg := range cmd.Args {
			if arg.Required && q.missing(arg) {
				return list, &ParseError{Kind: ErrMissingRequired, Name: arg.Name}
			}
		}
	}

	// A slice given on the command line drops what it held, before its values are added.
	for _, cmd := range list {
		for _, arg := range cmd.Args {
			if arg.set && strings.HasPrefix(arg.Type, "[]") {
				arg.Value = nil
			}
		}
	}

	// Args that create a directory are resolved last, defaults included, so that a value
	// that fails leaves nothing behind.
	for _, creating := range []bool{false, true} {
		for _, v := range q.sorted() {
			if createsDir(v.arg) != creating {
				continue
			}

			if err := v.cmd.setArgValue(ctx, v.arg, v.raw, v.s, v.appending); err != nil {
				return list, err
			}
		}

		for _, cmd := range list {
			for _, arg := range cmd.Args {
				if arg.set || createsDir(arg) != creating {
					continue
				}

				if err := cmd.applyDefault(ctx, arg); err != nil {
					// A default is not on the command line, so an invalid one is not a usage
					// error.
					// But one that clashes with stdin the user gave to another arg is theirs to fix.
					var argErr *ArgError
					var taken *stdinTakenError
					if errors.As(err, &argErr) && !(errors.As(err, &taken) && taken.typed) {
						argErr.Err = &defaultError{argErr.Err}
					}

					return list, err
				}
			}
		}

		for _, cmd := range list {
			for _, arg := range cmd.Args {
				if createsDir(arg) == creating && arg.Missing() {
					return list, &ParseError{Kind: ErrMissingRequired, Name: arg.Name}
				}
			}
		}
	}

	return list, nil
}

// pendingValue is a value given on the command line, resolved once the whole command line
// has been parsed.
type pendingValue struct {
	cmd       *Command
	arg       *Arg
	raw, s    string
	appending bool
	order     int // the position of the value on the command line
}

// queue holds the values given on the command line.
type queue struct {
	values []pendingValue
	next   int // the position of the next token read
	pinned int // when not -1, the position of the values added, read earlier

	// deferred is an error of a command put off because help or the version may be asked
	// for later on the line: it is returned unless they are.
	deferred error
}

// reserve returns the position of a token read now whose value is added later, as
// positional values are once the command's arguments are all read.
func (q *queue) reserve() int {
	q.next++
	return q.next - 1
}

// add queues a value of arg, owned by cmd.
func (q *queue) add(cmd *Command, arg *Arg, raw, s string, appending bool) {
	order := q.pinned
	if order == -1 {
		order = q.reserve()
	}

	q.values = append(q.values, pendingValue{cmd: cmd, arg: arg, raw: raw, s: s, appending: appending, order: order})
}

// sorted returns the values in the order they were given.
func (q *queue) sorted() []pendingValue {
	return slices.SortedStableFunc(slices.Values(q.values), func(a, b pendingValue) int { return a.order - b.order })
}

// createsDir reports whether resolving a value of arg may create a directory.
func createsDir(arg *Arg) bool {
	return slices.ContainsFunc(arg.Labels["path"], func(label string) bool {
		return label == "mkdir" || strings.HasPrefix(label, "mkdir:")
	})
}

// drop forgets the values queued for arg, which a later value replaces.
func (q *queue) drop(arg *Arg) {
	q.values = slices.DeleteFunc(q.values, func(v pendingValue) bool { return v.arg == arg })
}

// missing reports whether the required arg is sure to be missing: it was not given on the
// command line and has neither a default nor a value from the caller, or a slice was given
// fewer values than it needs.
func (q *queue) missing(arg *Arg) bool {
	slice := strings.HasPrefix(arg.Type, "[]")
	need := max(1, arg.Positional)

	if !arg.set {
		// A value from the caller takes the place of defaults.
		if arg.Value != nil {
			return slice && reflect.ValueOf(arg.Value).Len() < need
		}

		// A default of the wrong count, as an invalid CSV one, is reported as an invalid
		// default when defaults are applied: it is not the user's to give.
		_, ok := arg.expandDefault()
		return !ok
	}

	if !slice {
		return false
	}

	n := 0
	for _, v := range q.values {
		if v.arg == arg {
			n++
		}
	}

	return n < need
}

// versionCommand returns the built-in version subcommand of the root c, or nil when it has
// none: when Version is not set, the root has no subcommands or a version command or flag
// of its own, or a positional of the root would take the "version" token first. It is not
// stored in Commands, so the caller's tree is left as it was declared.
func (c *Command) versionCommand() *Command {
	if _, flag := lookup([]*Command{c}, "version"); Version == "" || len(c.Commands) == 0 || c.command("version") != nil || flag != nil || slices.ContainsFunc(c.Args, func(arg *Arg) bool { return arg.Positional != 0 }) {
		return nil
	}

	if c.builtinVersion == nil {
		c.builtinVersion = &Command{
			Name:    "version",
			Path:    path.Join(c.Path, "version"),
			Help:    "Show version information.",
			version: true,
		}
	}

	return c.builtinVersion
}

// command returns the direct subcommand matching name or one of its aliases.
func (c *Command) command(name string) *Command {
	for _, cmd := range c.Commands {
		if cmd.Name == name || slices.Contains(cmd.Aliases, name) {
			return cmd
		}
	}

	return nil
}

// lookup finds the flag named name in the command path, nearest command first, and
// returns it with the command that owns it. Positional arguments are not flags, so a
// positional of a subcommand does not hide a flag of the same name of an ancestor.
func lookup(chain []*Command, name string) (*Command, *Arg) {
	for i := len(chain) - 1; i >= 0; i-- {
		for _, arg := range chain[i].Args {
			if arg.Positional == 0 && (arg.Name == name || slices.Contains(arg.Aliases, name)) {
				return chain[i], arg
			}
		}
	}

	return nil, nil
}

// isFlag reports whether token should be parsed as a flag rather than as a value.
// A lone "-" is a value (conventionally stdin), and so is a negative number unless a flag
// with that name exists.
func isFlag(chain []*Command, token string) bool {
	if len(token) < 2 || token[0] != '-' {
		return false
	}

	if c := token[1]; c >= '0' && c <= '9' || c == '.' && len(token) > 2 && token[2] >= '0' && token[2] <= '9' {
		name, _, _ := strings.Cut(token[1:], "=")
		_, arg := lookup(chain, name)
		return arg != nil
	}

	return true
}

func (c *Command) parseArgs(q *queue, chain []*Command, args []string) ([]string, *Command, error) {
	positionals := []*Arg{}
	capacity := 0
	required := 0 // values the required positionals need
	unbounded := false
	rest := -1 // the number of values before the first value of a Rest positional, if any

	for _, arg := range c.Args {
		if arg.Rest && arg.Positional >= 0 {
			return nil, nil, fmt.Errorf("%s: only a positional argument that takes all remaining values can take the rest of the command line, as %q does", c.Path, arg.Name)
		}

		for _, name := range append([]string{arg.Name}, arg.Aliases...) {
			if arg.Positional != 0 {
				break
			}

			if negatable(arg, name) {
				if _, other := lookup(chain, "no-"+name); other != nil {
					return nil, nil, fmt.Errorf("flag %q conflicts with --no-%s (bool negation)", "no-"+name, name)
				}
			}

			// A flag no-X of a subcommand would also hide the negation of a bool X of an ancestor.
			if base, ok := strings.CutPrefix(name, "no-"); ok {
				if _, other := lookup(chain, base); negatable(other, base) {
					return nil, nil, fmt.Errorf("flag %q conflicts with --no-%s (bool negation)", name, base)
				}
			}
		}

		if arg.Positional != 0 {
			positionals = append(positionals, arg)
		}

		if arg.Positional < 0 {
			if unbounded {
				return nil, nil, fmt.Errorf("%s: only one positional argument can take all remaining values", c.Path)
			}

			// An optional fixed-count positional before it would take its first value.
			if arg.Required && capacity > required {
				return nil, nil, fmt.Errorf("%s: an optional positional argument cannot come before the required %q", c.Path, arg.Name)
			}

			// It would take the subcommand names too.
			if len(c.Commands) != 0 {
				return nil, nil, fmt.Errorf("%s: a command with subcommands cannot have a positional argument that takes all remaining values", c.Path)
			}
			unbounded = true
			if arg.Rest {
				rest = capacity
			}
		} else {
			// The required values are the first ones; an optional positional before a
			// required one would take the value meant for it.
			if arg.Positional > 0 && arg.Required && capacity > required {
				return nil, nil, fmt.Errorf("%s: an optional positional argument cannot come before the required %q", c.Path, arg.Name)
			}

			capacity += arg.Positional
			if arg.Required {
				required += arg.Positional
			}
		}
	}

	// Positional values keep the position of their token, to be resolved in order.
	values := []positionalValue{}

	literal := -1 // the index of the first value given after --, if any
	for len(args) != 0 {
		token := args[0]

		if token == "-h" || token == "--help" {
			return nil, nil, ErrHelp
		}

		if token == "--" {
			literal = len(values)
			for _, value := range args[1:] {
				values = append(values, positionalValue{value, q.reserve()})
			}
			args = nil
			break
		}

		if isFlag(chain, token) {
			rest, err := parseFlag(q, chain, token, args[1:])
			if err != nil {
				return nil, nil, err
			}

			args = rest
			continue
		}

		// A subcommand name is a subcommand once the required positionals are filled, so
		// that optional positionals do not hide the subcommands; other values go to the
		// positionals until they are full.
		cmd := c.command(token)
		if v := c.versionCommand(); cmd == nil && len(chain) == 1 && v != nil && token == v.Name {
			cmd = v
		}

		if len(c.Commands) != 0 && !unbounded && (cmd != nil && len(values) >= required || len(values) >= capacity) {
			if cmd == nil {
				// Help or the version asked for later on the line wins over the mistyped
				// subcommand, as it does over an extra value of a command without any.
				if err := helpAhead(chain, args[1:]); err != nil {
					return nil, nil, err
				}

				// A value an optional positional took may be the mistyped subcommand, as may
				// this one: both are named.
				if len(values) > required {
					return nil, nil, &ParseError{Kind: ErrMissingCommand, Name: c.Name, Value: values[required].s, other: token}
				}

				return nil, nil, &ParseError{Kind: ErrUnexpectedArg, Value: token}
			}

			if err := c.assignPositionals(q, positionals, values); err != nil {
				// Help or the version asked for later on the line wins, as it does after a
				// mistyped subcommand: the subcommand reads the rest and gets to it. The
				// error stands if it does not.
				if helpAhead(append(chain[:len(chain):len(chain)], cmd), args[1:]) != nil {
					if q.deferred == nil {
						q.deferred = err
					}
					return args[1:], cmd, nil
				}

				return nil, nil, err
			}

			return args[1:], cmd, nil
		}

		// The first value of a Rest positional ends the flags: it and all that follows are
		// values, as after --.
		if rest >= 0 && len(values) >= rest {
			for _, value := range args {
				values = append(values, positionalValue{value, q.reserve()})
			}
			args = nil
			break
		}

		values = append(values, positionalValue{token, q.reserve()})
		args = args[1:]
	}

	if literal < 0 {
		literal = len(values)
	}

	// The command line ends without a subcommand: a value that names one, taken by a
	// required positional, was most likely meant as the subcommand, so the positional is
	// what is missing. Values after -- are what the user meant.
	if len(c.Commands) != 0 && len(values) <= required {
		builtin := c.versionCommand()
		for i, v := range values[:literal] {
			if c.command(v.s) == nil && (len(chain) != 1 || builtin == nil || v.s != builtin.Name) {
				continue
			}

			n := 0
			for _, arg := range positionals {
				if n += arg.Positional; i < n {
					return nil, nil, &ParseError{Kind: ErrMissingRequired, Name: arg.Name}
				}
			}
		}
	}

	// A value taken by an optional positional may be a mistyped subcommand: the error
	// for the missing subcommand names it.
	if len(c.Commands) != 0 && required < literal {
		return nil, nil, &ParseError{Kind: ErrMissingCommand, Name: c.Name, Value: values[required].s}
	}

	if err := c.assignPositionals(q, positionals, values); err != nil {
		return nil, nil, err
	}

	return nil, nil, nil
}

// parseFlag parses one flag token, consuming its value from args when needed, and returns
// the remaining arguments.
func parseFlag(q *queue, chain []*Command, token string, args []string) ([]string, error) {
	name := strings.TrimPrefix(token[1:], "-")

	value, inline := "", false
	if lhs, rhs, ok := strings.Cut(name, "="); ok {
		name, value, inline = lhs, rhs, true
	}

	owner, arg := lookup(chain, name)
	if arg == nil {
		if base, ok := strings.CutPrefix(name, "no-"); ok {
			if owner, neg := lookup(chain, base); negatable(neg, base) {
				if inline {
					return nil, &ArgError{Arg: name, Value: value, Err: errors.New("negated flag does not take a value")}
				}

				return args, owner.setArg(q, neg, "false")
			}
		}

		// A version command of the CLI's own replaces the built-in --version too; the
		// built-in version command is never in Commands.
		if name == "version" && Version != "" && chain[0].command("version") == nil {
			if inline {
				return nil, &ArgError{Arg: name, Value: value, Err: errors.New("flag does not take a value")}
			}

			return nil, ErrVersion
		}

		// -h and --help are matched as tokens before; --h and -help mean the same.
		if name == "help" || name == "h" {
			if inline {
				return nil, &ArgError{Arg: name, Value: value, Err: errors.New("flag does not take a value")}
			}

			return nil, ErrHelp
		}

		return nil, &ParseError{Kind: ErrUnknownFlag, Name: name}
	}

	if inline {
		return args, owner.setArg(q, arg, value)
	}

	if arg.Type == "bool" {
		// A following "true" or "false" is the flag's value: "-v false". Other spellings
		// that strconv.ParseBool accepts, such as "1" or "t", are too likely to be
		// positional values, and must be written inline: "-v=1".
		//
		// Known limitation, kept on purpose: a positional value "true" or "false" right
		// after a bool flag is taken by the flag, so "-n false" with a positional <word>
		// reports <word> missing. Write "-n=true false" or put the value first; see
		// DOMAIN.md.
		if len(args) != 0 && (args[0] == "true" || args[0] == "false") {
			return args[1:], owner.setArg(q, arg, args[0])
		}

		return args, owner.setArg(q, arg, "true")
	}

	// A known flag or -- after one that takes a value means its value was forgotten: taking
	// it as the value would drop it without a word. Write --name=--flag for such a value.
	//
	// Known limitation, kept on purpose: any other token, unknown flags included, is the
	// value, so --output --verbsoe sets output to "--verbsoe" without an error. Rejecting
	// every dash token would make values such as -h or -x need --name=-x; see DOMAIN.md.
	if len(args) == 0 || args[0] == "--" || isFlag(chain, args[0]) && knownFlag(chain, args[0]) {
		return nil, &ParseError{Kind: ErrMissingValue, Name: name}
	}

	return args[1:], owner.setArg(q, arg, args[0])
}

// positionalValue is a positional value and the position of its token.
type positionalValue struct {
	s     string
	order int
}

// helpAhead returns ErrHelp or ErrVersion when args, up to --, ask for help or for the
// version, and nil at the first error before. It reads the flags with parseFlag, so that
// it agrees with it, on a queue of its own, and leaves the args as they were.
func helpAhead(chain []*Command, args []string) error {
	// parseFlag marks the args it sets: they are put back, as the caller may go on.
	set := map[*Arg]bool{}
	for _, cmd := range chain {
		for _, arg := range cmd.Args {
			set[arg] = arg.set
		}
	}
	defer func() {
		for arg, was := range set {
			arg.set = was
		}
	}()

	q := &queue{pinned: -1}
	for len(args) != 0 {
		token := args[0]
		args = args[1:]

		switch {
		case token == "-h" || token == "--help":
			return ErrHelp
		case token == "--":
			return nil
		case !isFlag(chain, token):
			continue
		}

		rest, err := parseFlag(q, chain, token, args)
		if err == ErrHelp || err == ErrVersion {
			return err
		}
		if err != nil {
			return nil
		}

		args = rest
	}

	return nil
}

// knownFlag reports whether the flag token names a flag of the chain or its negation. The
// built-in -h and --version are not counted, so that they can be values, as in --s -h.
func knownFlag(chain []*Command, token string) bool {
	name := strings.TrimPrefix(token[1:], "-")
	name, _, _ = strings.Cut(name, "=")

	if _, arg := lookup(chain, name); arg != nil {
		return true
	}

	if base, ok := strings.CutPrefix(name, "no-"); ok {
		if _, arg := lookup(chain, base); negatable(arg, base) {
			return true
		}
	}

	return false
}

// negatable reports whether --no-name negates arg, found by name: a bool, through its name
// or a long alias, as help shows it. A single-letter alias stands for its flag's short
// form, which has no negation.
func negatable(arg *Arg, name string) bool {
	return arg != nil && arg.Type == "bool" && (name == arg.Name || len([]rune(name)) != 1)
}

// assignPositionals distributes values over the positional arguments in order: fixed
// positionals take up to their count and an unbounded one takes what the fixed positionals
// after it leave.
func (c *Command) assignPositionals(q *queue, positionals []*Arg, values []positionalValue) error {
	defer func() { q.pinned = -1 }()

	for i, arg := range positionals {
		n := arg.Positional

		if n < 0 {
			reserved := 0
			for _, next := range positionals[i+1:] {
				reserved += max(0, next.Positional)
			}

			// When the values do not fill what is held for the fixed ones after it, or leave
			// none to a required one, the optional fixed ones, which come last, give up
			// theirs: the last first, each all of its count, as it takes all or nothing.
			need := 0
			if arg.Required {
				need = 1
			}
			for j := len(positionals) - 1; len(values)-reserved < need && j > i; j-- {
				if next := positionals[j]; !next.Required && next.Positional > 0 {
					reserved -= next.Positional
				}
			}

			n = max(0, len(values)-reserved)
		} else {
			n = min(n, len(values))

			// An optional one may be left out, but takes exactly its count when given; a
			// required one short of values is reported missing.
			if !arg.Required && n > 0 && n < arg.Positional {
				return &ArgError{Arg: arg.Name, Value: values[0].s, Err: InvalidValue(fmt.Errorf("%d values, but the argument takes %d", n, arg.Positional))}
			}
		}

		for _, pv := range values[:n] {
			value := pv.s
			q.pinned = pv.order

			// Positional values are taken literally: the [a,b] list syntax is for flags, so
			// that a value such as a file named [draft] can be passed.
			if !strings.HasPrefix(arg.Type, "[]") {
				if err := c.setArg(q, arg, value); err != nil {
					return err
				}
				continue
			}

			if !arg.set {
				arg.set = true
				q.drop(arg)
			}

			q.add(c, arg, value, value, true)
		}

		values = values[n:]
	}

	if len(values) != 0 {
		return &ParseError{Kind: ErrUnexpectedArg, Value: values[0].s}
	}

	return nil
}

func (c *Command) applyDefault(ctx context.Context, arg *Arg) error {
	// A value the caller set takes the place of defaults.
	if arg.Value != nil {
		return nil
	}

	value, ok := arg.expandDefault()
	if !ok {
		return nil
	}

	if !strings.HasPrefix(arg.Type, "[]") {
		return c.setArgValue(ctx, arg, value, value, false)
	}

	r := csv.NewReader(strings.NewReader(value))

	lines, err := r.ReadAll()
	if err != nil {
		return &ArgError{Arg: arg.Name, Value: value, Err: fmt.Errorf("invalid CSV: %w", err)}
	}

	if len(lines) != 1 {
		return &ArgError{Arg: arg.Name, Value: value, Err: errors.New("expected a single CSV line")}
	}

	if arg.Positional > 0 && len(lines[0]) != arg.Positional {
		return &ArgError{Arg: arg.Name, Value: value, Err: fmt.Errorf("%d values, but the argument takes %d", len(lines[0]), arg.Positional)}
	}

	arg.Value = nil

	for _, item := range lines[0] {
		if err := c.setArgValue(ctx, arg, value, item, true); err != nil {
			return err
		}
	}

	return nil
}

// expandDefault returns the default of arg with its environment variables expanded, and
// whether there is one. A default of only spaces, such as an environment variable set to
// " ", is a value for a string; for other types, and for a slice, it is no default.
func (arg *Arg) expandDefault() (string, bool) {
	value := ""
	for i, text := range arg.Defaults {
		isOptional := i < len(arg.DefaultsOptional) && arg.DefaultsOptional[i]
		skip := false
		// $$ is a literal $, which os.Expand would take for a variable.
		parts := strings.Split(text, "$$")
		for j, part := range parts {
			parts[j] = os.Expand(part, func(name string) string {
				v, ok := os.LookupEnv(name)
				if isOptional && (!ok || v == "") {
					skip = true
				}
				return v
			})
		}
		value = strings.Join(parts, "$")

		// An optional default of only spaces is no value for a type other than string, so
		// the next default is tried.
		if isOptional && arg.Type != "string" && strings.TrimSpace(value) == "" {
			skip = true
		}

		if skip {
			value = ""
			continue
		}

		break
	}

	if value == "" || arg.Type != "string" && strings.TrimSpace(value) == "" {
		return "", false
	}

	return value, true
}

// setArg queues a value given on the command line. The first value given for a slice
// replaces whatever the slice held before.
func (c *Command) setArg(q *queue, arg *Arg, s string) error {
	raw := s

	if !strings.HasPrefix(arg.Type, "[]") {
		arg.set = true
		q.drop(arg)
		q.add(c, arg, raw, s, false)
		return nil
	}

	if !arg.set {
		arg.set = true
		q.drop(arg)
	}

	if !(strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")) {
		q.add(c, arg, raw, s, true)
		return nil
	}

	q.drop(arg)

	line := strings.TrimSpace(s[1 : len(s)-1])
	if line == "" {
		return nil
	}

	r := csv.NewReader(strings.NewReader(line))

	lines, err := r.ReadAll()
	if err != nil {
		return &ArgError{Arg: arg.Name, Value: raw, Err: err}
	}

	if len(lines) != 1 {
		return &ArgError{Arg: arg.Name, Value: raw, Err: fmt.Errorf("expected a single CSV line")}
	}

	for _, item := range lines[0] {
		q.add(c, arg, raw, item, true)
	}

	return nil
}

func (c *Command) setArgValue(ctx context.Context, arg *Arg, raw, s string, appending bool) error {
	kind := arg.Type
	if appending {
		kind = strings.TrimPrefix(kind, "[]")
	}

	if kind == "io.Reader" {
		// The value is validated as given, before anything is opened or fetched.
		if arg.Validate != nil {
			if err := arg.Validate(arg, s); err != nil {
				return &ArgError{Arg: arg.Name, Value: raw, Err: err}
			}
		}

		r, err := c.openReader(ctx, arg, s)
		if err != nil {
			return &ArgError{Arg: arg.Name, Value: raw, Err: &resolveError{err}}
		}

		if !appending {
			arg.Value = r
			return nil
		}

		if arg.Value == nil {
			arg.Value = []io.Reader{}
		}

		arg.Value = append(arg.Value.([]io.Reader), r)
		return nil
	}

	resolved, fetched, err := c.lookupValue(ctx, arg, s)
	if err != nil {
		return &ArgError{Arg: arg.Name, Value: raw, Err: &resolveError{err}}
	}

	// Invalid content that was read from somewhere is not something the user typed, so
	// it is not a usage error either.
	wrap := func(err error) error { return err }
	s = resolved

	// What was read may be a secret, so an error that would print it does not.
	if fetched {
		wrap = func(err error) error { return &fetchedError{err: err, value: resolved} }
	}

	val, err := arg.parse(s, kind)
	if err != nil {
		return &ArgError{Arg: arg.Name, Value: raw, Err: wrap(err)}
	}

	if arg.Validate != nil {
		if err := arg.Validate(arg, s); err != nil {
			return &ArgError{Arg: arg.Name, Value: raw, Err: wrap(err)}
		}
	}

	if !appending {
		arg.Value = val
		return nil
	}

	if arg.Value == nil {
		arg.Value = reflect.MakeSlice(reflect.SliceOf(reflect.TypeOf(val)), 0, 1).Interface()
	}

	arg.Value = reflect.Append(reflect.ValueOf(arg.Value), reflect.ValueOf(val)).Interface()
	return nil
}
