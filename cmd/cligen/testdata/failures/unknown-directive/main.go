package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	// Typo in required.
	//cli:requried
	Name string
}

func Run(ctx context.Context, args Args) error {
	_, _ = ctx, args
	return nil
}
