package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	//cli:default=$EDITOR
	//cli:default=vi
	Editor string
}

func Run(ctx context.Context, args Args) error {
	return nil
}

func main() {
	CLI.Main()
}
