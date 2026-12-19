package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: run,
}

type args struct {
	Verbose bool
}

func run(ctx context.Context, a args) error {
	return nil
}

func main() {
	CLI.Main()
}
