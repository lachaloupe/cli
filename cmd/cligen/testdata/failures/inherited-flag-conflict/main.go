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
	Debug bool
}

type RunArgs struct {
	//cli:alias=no-debug
	Quiet bool
}

func Root(ctx context.Context, args RootArgs) error {
	_, _ = ctx, args
	return nil
}

func Run(ctx context.Context, args RunArgs) error {
	_, _ = ctx, args
	return nil
}
