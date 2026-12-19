// Package tasks holds handlers and argument types used by a command tree declared in
// another package.
package tasks

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/lachaloupe/cli"
)

// Priority is a named type declared outside the package of the command tree.
type Priority int

var priorities = []string{"low", "normal", "high"}

func (Priority) Strings() []string { return priorities }

func (p *Priority) UnmarshalText(text []byte) error {
	i := slices.Index(priorities, string(text))
	if i < 0 {
		return fmt.Errorf("unknown priority %q", text)
	}

	*p = Priority(i)
	return nil
}

func (p Priority) String() string { return priorities[p] }

type RootArgs struct {
	// Project to work on.
	//cli:default=inbox
	Project string

	// Print more details.
	//cli:alias=v
	Verbose bool

	// User running the command.
	//cli:default=nobody
	User string

	// File of tasks to import, read by subcommands.
	Import io.Reader
}

type userKey struct{}

// Root runs before any subcommand and hands the user to it through the context.
func Root(ctx context.Context, args RootArgs) (context.Context, error) {
	return context.WithValue(ctx, userKey{}, args.User), nil
}

// User returns the user stored by Root.
func User(ctx context.Context) string {
	user, _ := ctx.Value(userKey{}).(string)
	return user
}

type AddArgs struct {
	// Task title.
	//cli:arg
	//cli:required
	Title string

	// Task priority.
	//cli:enum
	//cli:default=normal
	Priority Priority

	// Task notes, or @file to read them from a file.
	//cli:at-file
	Notes string

	// Labels for the task.
	//cli:alias=l
	Labels []string
}

// Add adds a task to the project.
func Add(ctx context.Context, args AddArgs) error {
	root := ctx.Value(cli.Args("/")).(RootArgs)
	fmt.Fprintf(cli.Stdout(ctx), "add project=%s verbose=%t user=%s title=%q priority=%s notes=%q labels=%s\n",
		root.Project, root.Verbose, User(ctx), args.Title, args.Priority, strings.TrimSpace(args.Notes), strings.Join(args.Labels, ","))
	return nil
}
