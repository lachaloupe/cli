module example.com/testcli

go 1.27.5

replace github.com/lachaloupe/cli => ../../../..

replace github.com/lachaloupe/cli/cmd/cligen => ../..

require github.com/lachaloupe/cli v0.2.0

require (
	github.com/lachaloupe/cli/cmd/cligen v0.2.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
)

tool github.com/lachaloupe/cli/cmd/cligen
