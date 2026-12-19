package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	mycli "github.com/lachaloupe/cli"

	"example.com/testcli/tasks"
)

//go:generate go tool cligen

// The cli package may be imported under any name, and commands may be pointers.
var CLI = &mycli.Command{
	Help:    "Track tasks across projects.",
	Handler: tasks.Root,
	Commands: []*mycli.Command{
		&mycli.Command{
			Name:    "add",
			Aliases: []string{"new"},
			Handler: tasks.Add,
		},
		{
			Name:    "list",
			Handler: List,
		},
	},
}

// List prints the tasks of the project.
func List(ctx context.Context) error {
	root := RootArgsFrom(ctx)
	if root.Project == "archive" {
		return fmt.Errorf("project %q is read-only", root.Project)
	}

	fmt.Fprintf(mycli.Stdout(ctx), "list project=%s verbose=%t user=%s\n", root.Project, root.Verbose, tasks.User(ctx))

	// The reader of the parent stays open until this handler returns.
	if root.Import != nil {
		data, err := io.ReadAll(root.Import)
		if err != nil {
			return err
		}

		fmt.Fprintf(mycli.Stdout(ctx), "import %q\n", strings.TrimSpace(string(data)))
	}

	return nil
}

func main() {
	CLI.Main()
}
