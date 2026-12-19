# Every target runs with the local Go toolchain when `go` is installed and in a
# golang container otherwise, so contributors only need one of Go or Docker.
#
#   make test        run all tests
#   make golden      run tests and rewrite golden files and testdata *.cli.go
#   make generate    regenerate cmd/cligen/main.cli.go
#   make sum         write the go.sum lines of the release into cmd/cligen/go.sum
#   make lint        go vet and staticcheck
#   make vuln        govulncheck
#   make coverage    write coverage.html
#   make shell       open a shell in the Go container
#
# Set DOCKER=1 to use the container even when Go is installed.

GO_VERSION := $(shell awk '/^go /{print $$2; exit}' go.mod)
GO_IMAGE ?= golang:$(GO_VERSION)
STATICCHECK ?= honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK ?= golang.org/x/vuln/cmd/govulncheck@v1.10.0

# Host directories shared with the container; these are the default locations
# a local Go install uses, so caches are shared if Go is installed later.
GO_MOD_CACHE ?= $(HOME)/go/pkg/mod
GO_BUILD_CACHE ?= $(HOME)/.cache/go-build

ifeq ($(DOCKER),)
ifeq ($(shell command -v go 2>/dev/null),)
DOCKER := 1
endif
endif

ifeq ($(DOCKER),1)
DOCKER_RUN = mkdir -p $(GO_MOD_CACHE) $(GO_BUILD_CACHE) && docker run --rm $(DOCKER_FLAGS) \
	--user $(shell id -u):$(shell id -g) \
	-v $(CURDIR):/src -w /src \
	-v $(GO_MOD_CACHE):/go/pkg/mod \
	-v $(GO_BUILD_CACHE):/cache/go-build \
	-e HOME=/tmp -e GOPATH=/tmp/go -e GOCACHE=/cache/go-build -e GOMODCACHE=/go/pkg/mod \
	-e GOTOOLCHAIN=local -e GOTELEMETRY=off -e UPDATE_GOLDEN \
	$(GO_IMAGE)
RUN = $(DOCKER_RUN) sh -c
else
RUN = sh -c
endif

.PHONY: test golden generate lint vuln coverage shell sum

test:
	$(RUN) 'go test ./... && cd cmd/cligen && go test ./...'

golden:
	$(RUN) 'cd cmd/cligen && UPDATE_GOLDEN=1 go test ./...'

generate:
	$(RUN) 'go generate ./cmd/cligen'

# The lines of the cli version that cmd/cligen/go.mod requires, from the files of HEAD,
# for go install of cmd/cligen at the release tag; run last, with everything committed.
# Without Go installed, it runs in a container that mounts only this directory, so it
# needs a plain clone: a git worktree or submodule keeps its git directory elsewhere.
sum:
	$(RUN) 'cd cmd/cligen && go run ./internal/modsum'

lint:
	$(RUN) 'go vet ./... ./cmd/cligen/... && go run $(STATICCHECK) ./... ./cmd/cligen/...'

vuln:
	$(RUN) 'go run $(GOVULNCHECK) ./... && cd cmd/cligen && go run $(GOVULNCHECK) ./...'

coverage:
	rm -rf ./cmd/cligen/.coverdata .coverdata .coverage.raw .coverage.cligen .coverage.out
	$(RUN) '\
		go test ./cmd/cligen -coverpkg=github.com/lachaloupe/cli/cmd/cligen -coverprofile=.coverage.cligen && \
		mkdir .coverdata && go tool covdata merge -i ./cmd/cligen/.coverdata -o .coverdata && \
		go tool covdata textfmt -i .coverdata -o .coverage.raw && \
		grep -v "example.com/testcli" .coverage.raw > .coverage.out && \
		tail -n +2 .coverage.cligen >> .coverage.out && \
		go tool cover -html=.coverage.out -o coverage.html'
	@echo "wrote coverage.html"

shell: DOCKER_FLAGS = -it
shell:
ifeq ($(DOCKER),1)
	$(DOCKER_RUN) bash
else
	@echo "Go is installed locally; run DOCKER=1 make shell to use the container."
endif
