package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

// Run does nothing.
//
//cli:hidden
func Run(ctx context.Context) error {
	_ = ctx
	return nil
}
