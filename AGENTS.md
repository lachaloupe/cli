# Releases

* Update `go.mod` in `cmd/cligen` so it references the next release version, and the version-specific `replace` in `go.work` to that same version (until it is tagged, the workspace cannot otherwise resolve it). `cmd/cligen/go.mod` must not have `replace` directives, or `go install` refuses it.
* Use the latest installed version of Go in all `go.mod` files.
* Update all direct dependencies to their latest versions and run `go mod tidy`.
* Regenerate `cmd/cligen/main.cli.go` with `make generate` (`go generate ./cmd/cligen`).
* Run tests with `UPDATE_GOLDEN=1` (`make golden`) to regenerate golden files and testdata `main.cli.go` files.
* Update the version in `README.md` install instructions.
* Update the `cmd/cligen` version in all testdata `go.mod` files.
* Last, with everything else committed, run `make sum` and commit `cmd/cligen/go.sum`. It writes the go.sum lines of `github.com/lachaloupe/cli` at the new version, computed from `HEAD`, which `go install` of `cmd/cligen` at the tag needs. Both tags point at the same commit, so the lines cannot come from the proxy; they can be computed first, because the root module's zip leaves out `cmd/cligen`. Re-run it after any later change to the root module. CI fails the tag check when they are missing, but it does not stop the cligen tag from being created.
* The `cmd/cligen/vX.Y.Z` tag is created by CI after the main tag is pushed.

# Development

* Use the `Makefile` targets (`make test`, `make golden`, `make generate`, `make lint`, `make vuln`); they run in a `golang` container when Go is not installed.
