package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
	New:     func() Args { return Args{} },
}

type Args struct{ Name string }

func Run(context.Context) error {
	return nil
}
