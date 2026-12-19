package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	Color bool

	NoColor bool
}

func Run(ctx context.Context, args Args) error {
	_, _ = ctx, args
	return nil
}
