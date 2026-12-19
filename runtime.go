package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// Register installs the generated invocation function for the command.
func (c *Command) Register(f func(ctx context.Context, args []string) ([]*Command, error)) {
	c.invoke = f
}

// Get returns the argument that matches the provided name or alias.
func (c *Command) Get(name string) *Arg {
	for i := range c.Args {
		if arg := c.Args[i]; arg.Name == name {
			return arg
		}

		if slices.Contains(c.Args[i].Aliases, name) {
			return c.Args[i]
		}
	}

	return nil
}

// CommandList returns a flattened list of all commands in the tree rooted at c.
func (c *Command) CommandList() []*Command {
	list := []*Command{c}

	for _, cmd := range c.Commands {
		list = append(list, cmd.CommandList()...)
	}

	return list
}

// RunVersion prints the configured CLI version, or (devel) when it is not set, followed by the Go version and platform
// the binary was built with.
func RunVersion(ctx context.Context) error {
	w := Stdout(ctx)

	// A handler may return ErrVersion when Version is not set.
	version := Version
	if version == "" {
		version = "(devel)"
	}
	fmt.Fprintln(w, version)
	fmt.Fprintf(w, "%s %s/%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return nil
}

// Run executes the command tree against the provided command-line arguments. When help or
// the version is requested, Run prints nothing and returns ErrHelp or ErrVersion with the
// parsed command path; Main prints them, and so must other callers that want the output.
func (c *Command) Run(ctx context.Context, args []string) ([]*Command, error) {
	f := c.invoke

	if f == nil {
		panic(fmt.Sprintf("expected cli.Register to be called for %s", c.Name))
	}

	return f(ctx, args)
}

// Main runs the command with process arguments and handles help and error output.
func (c *Command) Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if c.Context != nil {
		ctx = c.Context(ctx)
	}

	cmds, err := c.Run(ctx, os.Args[1:])
	if err == nil {
		return
	}

	// Close resources opened during Parse if the handlers never got called.
	for i := len(cmds) - 1; i >= 0; i-- {
		cmds[i].Cleanup()
	}

	// A handler's ErrHelp or ErrVersion is joined with the errors of the cleanups that ran
	// after it: it is honored, then they are reported.
	if first, rest, split := splitLeading(err); split {
		switch first {
		case ErrHelp:
			fmt.Fprint(Stdout(ctx), Help(cmds))
			err = rest
		case ErrVersion:
			RunVersion(ctx)
			err = rest
		}

		if err == nil {
			return
		}
	}

	switch {
	// Parse returns these as they are; a handler error that only wraps one is an error.
	case err == ErrHelp:
		fmt.Fprint(Stdout(ctx), Help(cmds))
	case err == ErrVersion:
		RunVersion(ctx)
	case isMissingCommand(err):
		fmt.Fprintf(Stderr(ctx), "error: %s\n\n%s", err, Help(cmds))
		stop()
		os.Exit(2)
	default:
		w := Stderr(ctx)
		fmt.Fprintf(w, "error: %s\n", err)

		code := 1
		if isUsageError(err) {
			fmt.Fprintf(w, "Run '%s --help' for usage.\n", commandLine(cmds))
			code = 2
		}

		stop()
		os.Exit(code)
	}
}

// joinType is the type of the errors errors.Join makes.
var joinType = reflect.TypeOf(errors.Join(errors.New("a"), errors.New("b")))

// splitLeading splits an error made by errors.Join into its first error and the others, and
// reports whether it did; it returns other errors as they are. Errors that wrap several in
// another way, such as one made by fmt.Errorf with two %w, are a single error. It never
// compares errors, whose types may not be comparable.
func splitLeading(err error) (error, error, bool) {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok || reflect.TypeOf(err) != joinType {
		return err, nil, false
	}

	errs := joined.Unwrap()
	if len(errs) == 0 {
		return err, nil, false
	}

	first, rest, _ := splitLeading(errs[0])
	return first, errors.Join(append([]error{rest}, errs[1:]...)...), true
}

// isMissingCommand reports whether err is the missing subcommand error of Parse itself; a
// handler error that wraps one is an error like any other.
func isMissingCommand(err error) bool {
	parseErr, ok := err.(*ParseError)
	return ok && parseErr.Kind == ErrMissingCommand
}

// isUsageError reports whether err comes from invalid command-line input, also when a
// handler returns a ParseError or ArgError to report it, rather than from a handler or from
// reading a value, such as a file or URL that cannot be read. Main exits with status 2 for
// usage errors and 1 for other errors.
func isUsageError(err error) bool {
	var parseErr *ParseError
	if errors.As(err, &parseErr) {
		return true
	}

	var argErr *ArgError
	if !errors.As(err, &argErr) {
		return false
	}

	var defaultErr *defaultError
	if errors.As(argErr.Err, &defaultErr) {
		return false
	}

	// Content read from a file, a URL or Lookup is not what the user typed, even when it
	// is invalid as a value.
	var fetchedErr *fetchedError
	if errors.As(argErr.Err, &fetchedErr) {
		return false
	}

	var resolveErr *resolveError
	var invalidErr *invalidValueError
	return !errors.As(argErr.Err, &resolveErr) || errors.As(resolveErr, &invalidErr)
}

// commandLine returns the program name followed by the names of the commands in cmds.
func commandLine(cmds []*Command) string {
	if len(cmds) == 0 {
		return programName(&Command{})
	}

	names := []string{programName(cmds[0])}
	for _, cmd := range cmds[1:] {
		names = append(names, cmd.Name)
	}

	return strings.Join(names, " ")
}

// closeParsed closes what Parse opened, such as io.Reader args, leaving Cleanups alone.
func (c *Command) closeParsed() error {
	var err error
	for i := len(c.opened) - 1; i >= 0; i-- {
		err = errors.Join(err, c.opened[i]())
	}

	c.opened = nil
	return err
}

// Cleanup runs all registered cleanup handlers in reverse order, then closes what Parse
// opened, such as io.Reader args.
//
// Cleanup also forgets the handlers, so calling it again is a no-op: Main relies on this to
// close what Parse opened when Run fails, whether or not invoke already closed it.
func (c *Command) Cleanup() error {
	var err error
	for i := len(c.Cleanups) - 1; i >= 0; i-- {
		err = errors.Join(err, c.Cleanups[i]())
	}

	c.Cleanups = nil
	return errors.Join(err, c.closeParsed())
}
