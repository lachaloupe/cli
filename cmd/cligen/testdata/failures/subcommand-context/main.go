package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Commands: []*cli.Command{{Name: "list", Context: withValue, Handler: List}},
}

func withValue(ctx context.Context) context.Context { return ctx }

// List lists things.
func List(context.Context) error {
	return nil
}
