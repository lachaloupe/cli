package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{{Name: "a/b", Handler: List}},
}

// List lists things.
func List(context.Context) error {
	return nil
}
