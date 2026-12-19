package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSumLinesOfRelease checks the lines against those Go recorded for v0.1.5, when the
// clone has that tag.
func TestSumLinesOfRelease(t *testing.T) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skip("not in a git repository")
	}
	root := strings.TrimSpace(string(out))

	if err := exec.Command("git", "-C", root, "rev-parse", "-q", "--verify", "v0.1.5^{commit}").Run(); err != nil {
		t.Skip("the clone does not have tag v0.1.5")
	}

	got, err := sumLines(root, "v0.1.5", "v0.1.5")
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"github.com/lachaloupe/cli v0.1.5 h1:aN37sJvc5abQBDwhI6sxT+QuSB3c2ErwrWUhHgtJG7A=",
		"github.com/lachaloupe/cli v0.1.5/go.mod h1:GtVlwM7s/f8duUEH429mJMEe2lbEUkXfbAGb5I6uJU0=",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestUpdateSumKeepsOtherVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "go.sum")
	old := modulePath + " v0.1.0/go.mod h1:old=\n" + modulePath + " v0.2.0 h1:stale=\nexample.com/x v1.0.0 h1:x=\n"
	if err := os.WriteFile(path, []byte(old), 0644); err != nil {
		t.Fatal(err)
	}

	if err := updateSum(path, []string{modulePath + " v0.2.0 h1:new=", modulePath + " v0.2.0/go.mod h1:mod="}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	want := "example.com/x v1.0.0 h1:x=\n" + modulePath + " v0.1.0/go.mod h1:old=\n" + modulePath + " v0.2.0 h1:new=\n" + modulePath + " v0.2.0/go.mod h1:mod=\n"
	if string(data) != want {
		t.Errorf("got:\n%s\nwant:\n%s", data, want)
	}
}

func TestUpdateSumSortsBySemver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "go.sum")
	old := modulePath + " v0.9.0 h1:a=\n" + modulePath + " v0.9.0/go.mod h1:b=\n"
	if err := os.WriteFile(path, []byte(old), 0644); err != nil {
		t.Fatal(err)
	}

	if err := updateSum(path, []string{modulePath + " v0.10.0 h1:c=", modulePath + " v0.10.0/go.mod h1:d="}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	want := old + modulePath + " v0.10.0 h1:c=\n" + modulePath + " v0.10.0/go.mod h1:d=\n"
	if string(data) != want {
		t.Errorf("got:\n%s\nwant:\n%s", data, want)
	}
}
