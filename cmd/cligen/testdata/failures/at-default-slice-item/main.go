package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	// Without //cli:at-file the second item would be the literal "@extra.list".
	//cli:default=base.txt,@extra.list
	Files []string
}

func Run(ctx context.Context, args Args) error {
	_, _ = ctx, args
	return nil
}
