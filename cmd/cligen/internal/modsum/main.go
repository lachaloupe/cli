// Command modsum writes the go.sum lines of github.com/lachaloupe/cli, at the version that
// cmd/cligen/go.mod requires, into cmd/cligen/go.sum, before that version is tagged.
//
// go install of cmd/cligen at a version needs them, and cmd/cligen is tagged on the same
// commit as the root module, so they cannot come from the proxy. They can be computed
// beforehand: the root module's zip leaves out cmd/cligen, a nested module, so it is the
// same whether or not it holds the updated go.sum.
//
// Run it from cmd/cligen, last before tagging, with everything committed; it refuses to
// run otherwise:
//
//	go run ./internal/modsum [revision]
//
// The revision, HEAD by default, is the commit to be tagged; the files are taken from git,
// as the module proxy does, not from the working tree.
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/zip"
)

const modulePath = "github.com/lachaloupe/cli"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "modsum:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	revision := "HEAD"
	if len(args) > 1 {
		return fmt.Errorf("usage: modsum [revision]")
	} else if len(args) == 1 {
		revision = args[0]
	}

	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return fmt.Errorf("find the repository: %w", err)
	}
	root := strings.TrimSpace(string(out))

	// The lines are for the commit to be tagged, which must hold everything: changes not
	// committed would not be in the hash. go.sum itself does not count, being rewritten,
	// nor go.work.sum, which the go command may write while building this program. Only
	// HEAD is compared with the working tree: another revision is read from git alone.
	head, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("find HEAD: %w", err)
	}
	commit, err := exec.Command("git", "-C", root, "rev-parse", revision+"^{commit}").Output()
	if err != nil {
		return fmt.Errorf("find revision %s: %w", revision, err)
	}

	if bytes.Equal(head, commit) {
		status, err := exec.Command("git", "-C", root, "status", "--porcelain", "--", ".", ":!cmd/cligen/go.sum", ":!go.work.sum").Output()
		if err != nil {
			return fmt.Errorf("check the working tree: %w", err)
		}
		if len(bytes.TrimSpace(status)) != 0 {
			return fmt.Errorf("commit everything first:\n%s", status)
		}
	}

	// The version is the one go.mod requires at that commit too.
	data, err := exec.Command("git", "-C", root, "show", revision+":cmd/cligen/go.mod").Output()
	if err != nil {
		return fmt.Errorf("read cmd/cligen/go.mod at %s: %w", revision, err)
	}

	mod, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return err
	}

	version := ""
	for _, req := range mod.Require {
		if req.Mod.Path == modulePath {
			version = req.Mod.Version
		}
	}
	if version == "" {
		return fmt.Errorf("go.mod does not require %s", modulePath)
	}

	lines, err := sumLines(root, revision, version)
	if err != nil {
		return err
	}

	if err := updateSum(filepath.Join(root, "cmd", "cligen", "go.sum"), lines); err != nil {
		return err
	}

	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

// sumLines returns the go.sum lines of the root module at version, from its files at
// revision.
func sumLines(root, revision, version string) ([]string, error) {
	tmp, err := os.CreateTemp("", "modsum-*.zip")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	m := module.Version{Path: modulePath, Version: version}
	if err := zip.CreateFromVCS(tmp, m, root, revision, ""); err != nil {
		return nil, fmt.Errorf("zip %s at %s: %w", modulePath, revision, err)
	}

	if err := tmp.Close(); err != nil {
		return nil, err
	}

	zipHash, err := dirhash.HashZip(tmp.Name(), dirhash.Hash1)
	if err != nil {
		return nil, err
	}

	goMod, err := exec.Command("git", "-C", root, "show", revision+":go.mod").Output()
	if err != nil {
		return nil, fmt.Errorf("read go.mod at %s: %w", revision, err)
	}

	modHash, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(goMod)), nil
	})
	if err != nil {
		return nil, err
	}

	return []string{
		fmt.Sprintf("%s %s %s", modulePath, version, zipHash),
		fmt.Sprintf("%s %s/go.mod %s", modulePath, version, modHash),
	}, nil
}

// updateSum replaces the lines of the root module in the go.sum file at path with lines,
// keeping the file sorted by module path as go mod tidy does.
func updateSum(path string, lines []string) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	// Only the lines of the versions written are replaced: those of other versions of
	// the module, which the module graph may need, are kept.
	key := func(line string) string {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return line
		}
		return fields[0] + " " + fields[1]
	}

	written := map[string]bool{}
	for _, line := range lines {
		written[key(line)] = true
	}

	kept := []string{}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line != "" && !written[key(line)] {
			kept = append(kept, line)
		}
	}

	// As the go command sorts them: by module path, then by semantic version, a version's
	// go.mod line after its module line.
	all := append(kept, lines...)
	slices.SortStableFunc(all, func(a, b string) int {
		pathA, versionA, _ := strings.Cut(key(a), " ")
		pathB, versionB, _ := strings.Cut(key(b), " ")
		if c := strings.Compare(pathA, pathB); c != 0 {
			return c
		}

		baseA, modA := strings.CutSuffix(versionA, "/go.mod")
		baseB, modB := strings.CutSuffix(versionB, "/go.mod")
		if c := semver.Compare(baseA, baseB); c != 0 {
			return c
		}
		if c := strings.Compare(baseA, baseB); c != 0 {
			return c
		}

		switch {
		case modA == modB:
			return 0
		case modB:
			return -1
		default:
			return 1
		}
	})

	return os.WriteFile(filepath.Clean(path), []byte(strings.Join(all, "\n")+"\n"), 0644)
}
