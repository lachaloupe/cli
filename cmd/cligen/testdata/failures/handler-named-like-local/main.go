package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var CLI = cli.Command{
	Handler: cmd,
}

func cmd(ctx context.Context) error {
	return nil
}

func main() {
	CLI.Main()
}
