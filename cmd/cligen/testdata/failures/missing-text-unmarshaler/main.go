package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Level int

type Args struct {
	Level Level
}

func Run(ctx context.Context, args Args) error {
	_, _ = ctx, args
	return nil
}
