package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: Run,
}

type Args struct {
	//cli:enum=fast
	//cli:enum=slow
	//cli:default=medium
	Speed string
}

func Run(ctx context.Context, args Args) error {
	return nil
}

func main() {
	CLI.Main()
}
