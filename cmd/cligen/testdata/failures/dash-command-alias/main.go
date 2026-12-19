package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{
		{Name: "list", Aliases: []string{"-l"}, Handler: List},
	},
}

// List lists things.
func List(context.Context) error {
	return nil
}
