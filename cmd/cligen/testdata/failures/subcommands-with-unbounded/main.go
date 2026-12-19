package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Root,
	Commands: []*cli.Command{
		{Name: "run", Handler: Run},
	},
}

type RootArgs struct {
	//cli:arg
	//cli:required
	Paths []string
}

func Root(ctx context.Context, args RootArgs) error {
	_, _ = ctx, args
	return nil
}

func Run(ctx context.Context) error {
	_ = ctx
	return nil
}
