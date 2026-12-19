package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	// Without //cli:at-file this would be the literal "@COMMIT_EDITMSG".
	//cli:default=@COMMIT_EDITMSG
	Message string
}

func Run(ctx context.Context, args Args) error {
	_, _ = ctx, args
	return nil
}
