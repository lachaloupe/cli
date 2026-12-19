package main

import (
	"context"

	"github.com/lachaloupe/cli"
)

var login = &cli.Command{Name: "login", Handler: Run}

var CLI = cli.Command{
	Commands: []*cli.Command{
		login,
	},
}

func Run(ctx context.Context) error {
	_ = ctx
	return nil
}
