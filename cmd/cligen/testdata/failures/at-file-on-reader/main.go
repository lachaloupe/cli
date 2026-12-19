package main

import (
	"context"
	"io"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	//cli:at-file
	Input io.Reader
}

func Run(ctx context.Context, args Args) error {
	_, _ = ctx, args
	return nil
}
