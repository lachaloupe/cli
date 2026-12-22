package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// values flattens the parsed values of every command in the path, keyed by "path:name".
func values(cmds []*Command) map[string]any {
	m := map[string]any{}
	for _, cmd := range cmds {
		for _, arg := range cmd.Args {
			if arg.Value != nil {
				m[cmd.Path+":"+arg.Name] = arg.Value
			}
		}
	}
	return m
}

func TestParse(t *testing.T) {
	grep := func() *Command {
		return &Command{Args: []*Arg{
			{Name: "pattern", Type: "string", Positional: 1, Required: true},
			{Name: "paths", Type: "[]string", Positional: -1},
			{Name: "ignore-case", Aliases: []string{"i"}, Type: "bool"},
			{Name: "max-count", Aliases: []string{"m"}, Type: "uint", Defaults: []string{"10"}},
		}}
	}

	tree := func() *Command {
		return &Command{Path: "/", Args: []*Arg{
			{Name: "debug", Type: "bool"},
			{Name: "host", Type: "[]string", Defaults: []string{"a,b"}},
			{Name: "token", Type: "string", Required: true},
		}, Commands: []*Command{
			{Name: "run", Path: "/run", Aliases: []string{"r"}, Args: []*Arg{
				{Name: "image", Type: "string", Positional: 1, Required: true},
				{Name: "command", Type: "[]string", Positional: -1},
				{Name: "detach", Aliases: []string{"d"}, Type: "bool"},
			}},
		}}
	}

	tests := []struct {
		name string
		cmd  *Command
		args []string
		want map[string]any
		err  string
	}{
		{
			name: "flags after variadic positional",
			cmd:  grep(),
			args: []string{"error", ".", "-i", "-m", "25"},
			want: map[string]any{":pattern": "error", ":paths": []string{"."}, ":ignore-case": true, ":max-count": uint(25)},
		},
		{
			name: "flags between positionals",
			cmd:  grep(),
			args: []string{"error", "-i", "a", "b"},
			want: map[string]any{":pattern": "error", ":paths": []string{"a", "b"}, ":ignore-case": true, ":max-count": uint(10)},
		},
		{
			name: "double dash ends flags",
			cmd:  grep(),
			args: []string{"error", "--", "-i"},
			want: map[string]any{":pattern": "error", ":paths": []string{"-i"}, ":max-count": uint(10)},
		},
		{
			name: "lone dash is a value",
			cmd:  grep(),
			args: []string{"error", "-"},
			want: map[string]any{":pattern": "error", ":paths": []string{"-"}, ":max-count": uint(10)},
		},
		{
			name: "negative number is a value",
			cmd:  &Command{Args: []*Arg{{Name: "n", Type: "int", Positional: 1}}},
			args: []string{"-5"},
			want: map[string]any{":n": -5},
		},
		{
			name: "negative number flag value",
			cmd:  &Command{Args: []*Arg{{Name: "n", Type: "float64"}}},
			args: []string{"--n", "-.5"},
			want: map[string]any{":n": -0.5},
		},
		{
			name: "numeric flag name wins over negative number",
			cmd:  &Command{Args: []*Arg{{Name: "1", Type: "bool"}, {Name: "n", Type: "string", Positional: 1}}},
			args: []string{"-1", "x"},
			want: map[string]any{":1": true, ":n": "x"},
		},
		{
			name: "fixed positionals around unbounded",
			cmd: &Command{Args: []*Arg{
				{Name: "first", Type: "string", Positional: 1},
				{Name: "middle", Type: "[]string", Positional: -1},
				{Name: "last", Type: "[]string", Positional: 2},
			}},
			args: []string{"a", "b", "c", "d", "e"},
			want: map[string]any{":first": "a", ":middle": []string{"b", "c"}, ":last": []string{"d", "e"}},
		},
		{
			name: "subcommand positional does not hide parent flag",
			cmd: &Command{Path: "/", Args: []*Arg{{Name: "name", Type: "string"}}, Commands: []*Command{
				{Name: "sub", Path: "/sub", Args: []*Arg{{Name: "name", Type: "string", Positional: 1}}},
			}},
			args: []string{"sub", "x", "--name", "q"},
			want: map[string]any{"/:name": "q", "/sub:name": "x"},
		},
		{
			name: "positional is not a flag",
			cmd:  &Command{Args: []*Arg{{Name: "x", Type: "string", Positional: 1}}},
			args: []string{"--x", "a"},
			err:  `unknown flag "x"`,
		},
		{
			name: "too many positionals",
			cmd:  &Command{Args: []*Arg{{Name: "x", Type: "string", Positional: 1}}},
			args: []string{"a", "b"},
			err:  `unexpected argument "b"`,
		},
		{
			name: "fixed count positional missing values",
			cmd:  &Command{Args: []*Arg{{Name: "pair", Type: "[]string", Positional: 2, Required: true}}},
			args: []string{"a"},
			err:  `missing required argument "pair"`,
		},
		{
			name: "required slice flag given twice",
			cmd:  &Command{Args: []*Arg{{Name: "tag", Type: "[]string", Required: true}}},
			args: []string{"--tag", "a", "--tag", "b"},
			want: map[string]any{":tag": []string{"a", "b"}},
		},
		{
			name: "required slice flag missing",
			cmd:  &Command{Args: []*Arg{{Name: "tag", Type: "[]string", Required: true}}},
			err:  `missing required argument "tag"`,
		},
		{
			name: "slice default",
			cmd:  &Command{Args: []*Arg{{Name: "p", Type: "[]int", Defaults: []string{"50,95,99"}}}},
			want: map[string]any{":p": []int{50, 95, 99}},
		},
		{
			name: "explicit slice values replace default",
			cmd:  &Command{Args: []*Arg{{Name: "p", Type: "[]int", Defaults: []string{"50,95,99"}}}},
			args: []string{"--p", "90", "--p", "99"},
			want: map[string]any{":p": []int{90, 99}},
		},
		{
			name: "cleared slice stays cleared",
			cmd:  &Command{Args: []*Arg{{Name: "p", Type: "[]int", Defaults: []string{"50,95,99"}}}},
			args: []string{"--p", "[]"},
			want: map[string]any{},
		},
		{
			name: "bool inline value",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool"}}},
			args: []string{"--v=false"},
			want: map[string]any{":v": false},
		},
		{
			name: "bool inline invalid value",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool"}}},
			args: []string{"--v=yes"},
			err:  `invalid value for argument "v": strconv.ParseBool: parsing "yes": invalid syntax`,
		},
		{
			name: "bool inline empty value",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool"}}},
			args: []string{"--v="},
			err:  `invalid value for argument "v": strconv.ParseBool: parsing "": invalid syntax`,
		},
		{
			name: "negated bool",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool", Defaults: []string{"true"}}}},
			args: []string{"--no-v"},
			want: map[string]any{":v": false},
		},
		{
			name: "negated bool with value",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool"}}},
			args: []string{"--no-v=true"},
			err:  `invalid value for argument "no-v": negated flag does not take a value`,
		},
		{
			name: "bool takes following bool value",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool"}, {Name: "x", Type: "string", Positional: 1}}},
			args: []string{"-v", "false", "file"},
			want: map[string]any{":v": false, ":x": "file"},
		},
		{
			name: "bool leaves other bool spellings to positionals",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool"}, {Name: "x", Type: "[]string", Positional: -1}}},
			args: []string{"-v", "1", "--v", "t", "-v", "F"},
			want: map[string]any{":v": true, ":x": []string{"1", "t", "F"}},
		},
		{
			name: "bool takes other spellings inline",
			cmd:  &Command{Args: []*Arg{{Name: "v", Type: "bool"}}},
			args: []string{"-v=0"},
			want: map[string]any{":v": false},
		},
		{
			name: "string flag accepts dash value",
			cmd:  &Command{Args: []*Arg{{Name: "s", Type: "string"}}},
			args: []string{"--s", "-h"},
			want: map[string]any{":s": "-h"},
		},
		{
			name: "unknown flag",
			cmd:  &Command{Args: []*Arg{{Name: "s", Type: "string"}}},
			args: []string{"--nope"},
			err:  `unknown flag "nope"`,
		},
		{
			name: "missing flag value",
			cmd:  &Command{Args: []*Arg{{Name: "s", Type: "string"}}},
			args: []string{"--s"},
			err:  `missing value for flag "s"`,
		},
		{
			name: "help",
			cmd:  grep(),
			args: []string{"x", "--help"},
			err:  "help",
		},
		{
			name: "at sign is literal by default",
			cmd:  &Command{Args: []*Arg{{Name: "user", Type: "string"}}},
			args: []string{"--user", "@alice"},
			want: map[string]any{":user": "@alice"},
		},
		{
			name: "at-file escape",
			cmd:  &Command{Args: []*Arg{{Name: "user", Type: "string", AtFile: true}}},
			args: []string{"--user", "@@alice"},
			want: map[string]any{":user": "@alice"},
		},
		{
			name: "parent flags after subcommand",
			cmd:  tree(),
			args: []string{"run", "nginx", "--debug", "--token", "t", "-d"},
			want: map[string]any{
				"/:debug": true, "/:token": "t", "/:host": []string{"a", "b"},
				"/run:image": "nginx", "/run:detach": true,
			},
		},
		{
			name: "parent slice flag after subcommand replaces default",
			cmd:  tree(),
			args: []string{"--token", "t", "r", "--host", "c", "nginx", "echo", "--", "-x"},
			want: map[string]any{
				"/:token": "t", "/:host": []string{"c"},
				"/run:image": "nginx", "/run:command": []string{"echo", "-x"},
			},
		},
		{
			name: "required parent flag checked after subcommand",
			cmd:  tree(),
			args: []string{"run", "nginx"},
			err:  `missing required argument "token"`,
		},
		{
			name: "child flag not accepted before subcommand",
			cmd:  tree(),
			args: []string{"--detach", "run", "nginx"},
			err:  `unknown flag "detach"`,
		},
		{
			name: "unknown subcommand",
			cmd:  tree(),
			args: []string{"walk"},
			err:  `unexpected argument "walk"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cmds, err := test.cmd.Parse(context.Background(), test.args)
			if test.err != "" {
				if err == nil || err.Error() != test.err {
					t.Fatalf("got error %v; want %q", err, test.err)
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got := values(cmds); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("got %#v; want %#v", got, test.want)
			}
		})
	}
}

func TestParseDefaults(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/home/me")

	tests := []struct {
		name     string
		defaults []string
		optional []bool
		want     any
	}{
		{"strict uses expansion even when empty", []string{"$XDG_DATA_HOME/app", "$HOME/app"}, nil, "/app"},
		{"optional skips unset variable", []string{"$XDG_DATA_HOME/app", "$HOME/app"}, []bool{true, false}, "/home/me/app"},
		{"empty expansion applies no default", []string{"$XDG_DATA_HOME"}, nil, nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := &Command{Args: []*Arg{{Name: "dir", Type: "string", Defaults: test.defaults, DefaultsOptional: test.optional}}}
			if _, err := c.Parse(context.Background(), nil); err != nil {
				t.Fatal(err)
			}

			if got := c.Args[0].Value; got != test.want {
				t.Fatalf("got %#v; want %#v", got, test.want)
			}
		})
	}
}

func TestParseDefaultHasNoSideEffectWhenOverridden(t *testing.T) {
	dir := t.TempDir()
	c := &Command{Args: []*Arg{{
		Name:     "out",
		Type:     "string",
		Defaults: []string{filepath.Join(dir, "default", "file")},
		Labels:   map[string][]string{"path": {"mkdir"}},
		Validate: PathValidate,
	}}}

	if _, err := c.Parse(context.Background(), []string{"--out", filepath.Join(dir, "given", "file")}); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "default")); !os.IsNotExist(err) {
		t.Fatalf("default directory was created: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "given")); err != nil {
		t.Fatalf("given directory was not created: %v", err)
	}
}

func TestParseAtFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(file, []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	c := &Command{Args: []*Arg{{Name: "data", Type: "string", AtFile: true}}}
	if _, err := c.Parse(context.Background(), []string{"--data", "@" + file}); err != nil {
		t.Fatal(err)
	}

	if got := c.Args[0].Value; got != "hello" {
		t.Fatalf("got %#v; want %q", got, "hello")
	}
}

func TestParseVersion(t *testing.T) {
	Version = "1.2.3"
	defer func() { Version = "" }()

	leaf := func() *Command {
		return &Command{Path: "/", Args: []*Arg{{Name: "pattern", Type: "string", Positional: 1}}}
	}

	if _, err := leaf().Parse(context.Background(), []string{"--version"}); !errors.Is(err, ErrVersion) {
		t.Fatalf("--version: got %v; want ErrVersion", err)
	}

	c := leaf()
	if _, err := c.Parse(context.Background(), []string{"version"}); err != nil {
		t.Fatal(err)
	}

	if got := c.Args[0].Value; got != "version" {
		t.Fatalf("leaf command: got pattern %#v; want %q", got, "version")
	}

	if len(c.Commands) != 0 {
		t.Fatal("leaf command must not get a version subcommand")
	}

	tree := &Command{Path: "/", Commands: []*Command{{Name: "run", Path: "/run"}}}
	if _, err := tree.Parse(context.Background(), []string{"version"}); !errors.Is(err, ErrVersion) {
		t.Fatalf("version subcommand: got %v; want ErrVersion", err)
	}

	// A root positional would take the "version" token, so no subcommand is added and
	// --version is the way to get the version.
	positional := &Command{
		Path:     "/",
		Args:     []*Arg{{Name: "project", Type: "string", Positional: 1, Required: true}},
		Commands: []*Command{{Name: "run", Path: "/run"}},
	}
	if _, err := positional.Parse(context.Background(), []string{"--version"}); !errors.Is(err, ErrVersion) {
		t.Fatalf("--version with root positional: got %v; want ErrVersion", err)
	}
	if positional.command("version") != nil {
		t.Fatal("root with a positional must not get a version subcommand")
	}

	own := &Command{Path: "/", Args: []*Arg{{Name: "version", Type: "bool"}}}
	if _, err := own.Parse(context.Background(), []string{"--version"}); err != nil {
		t.Fatalf("own --version flag: %v", err)
	}
}

func TestHelp(t *testing.T) {
	c := &Command{
		Name: "app",
		Help: "Search files.",
		Args: []*Arg{
			{Name: "pattern", Type: "string", Positional: 1, Required: true, Help: "Pattern to\nsearch for."},
			{Name: "paths", Type: "[]string", Positional: -1},
			{Name: "ignore-case", Aliases: []string{"i"}, Type: "bool", Help: "Ignore case."},
			{Name: "max-count", Aliases: []string{"m", "max"}, Type: "uint", Defaults: []string{"10"}},
		},
	}

	want := strings.Join([]string{
		"Usage: app [options] <pattern> [<paths>...]",
		"",
		"Search files.",
		"",
		"Arguments:",
		"  <pattern>               Pattern to search for. (string, required)",
		"  [<paths>...]            ([]string)",
		"",
		"Options:",
		"  -i, --[no-]ignore-case  Ignore case. (bool)",
		"  -m, --max-count, --max  (uint, default: 10)",
		"",
	}, "\n")

	if got := Help([]*Command{c}); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestHelpSubcommands(t *testing.T) {
	root := &Command{
		Name: "app",
		Args: []*Arg{{Name: "debug", Type: "bool"}},
		Commands: []*Command{
			{Name: "remove", Aliases: []string{"rm"}, Help: "Remove things. Really\nall of them."},
			{Name: "list"},
		},
	}

	want := strings.Join([]string{
		"Usage: app [options] <command>",
		"",
		"Options:",
		"  --[no-]debug  (bool)",
		"",
		"Subcommands:",
		"  remove, rm    Remove things.",
		"  list          ",
		"",
	}, "\n")

	if got := Help([]*Command{root}); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	want = strings.Join([]string{
		"Usage: app remove [options]",
		"",
		"Remove things. Really",
		"all of them.",
		"",
		"Options (global):",
		"  --[no-]debug  (bool)",
		"",
	}, "\n")

	if got := Help([]*Command{root, root.Commands[0]}); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSummary(t *testing.T) {
	for _, test := range []struct{ in, want string }{
		{"", ""},
		{"One line", "One line"},
		{"First. Second.", "First."},
		{"Wrapped\nsentence. Next.", "Wrapped sentence."},
		{"Para one\n\nPara two.", "Para one"},
		{"Version 1.2 is out", "Version 1.2 is out"},
		{"Copies files, e.g. images and logs, to the bucket. Then exits.", "Copies files, e.g. images and logs, to the bucket."},
		{"Ends with abbr. etc. and more", "Ends with abbr. etc. and more"},
		{"Runs first. 2 more follow.", "Runs first."},
		{"Uploads to the U.S. East region. Then exits.", "Uploads to the U.S. East region."},
		{"Exports to É.U. Format files. Then exits.", "Exports to É.U. Format files."},
		{"Compare v1 vs. V2 outputs. Writes a report.", "Compare v1 vs. V2 outputs."},
		{"Ask Dr. Smith. Then wait.", "Ask Dr. Smith."},
	} {
		if got := Summary(test.in); got != test.want {
			t.Errorf("Summary(%q) = %q; want %q", test.in, got, test.want)
		}
	}
}

func ExampleSummary() {
	fmt.Println(Summary("Remove containers. Stopped containers are removed\nimmediately."))
	// Output: Remove containers.
}

func TestUsageErrors(t *testing.T) {
	root := &Command{Name: "app", Path: "/", Args: []*Arg{{Name: "n", Type: "int"}}, Commands: []*Command{{Name: "run", Path: "/run"}}}

	cmds, err := root.Parse(context.Background(), []string{"run", "--n", "x"})
	if !isUsageError(err) {
		t.Fatalf("parse error %v is not a usage error", err)
	}

	if got, want := commandLine(cmds), "app run"; got != want {
		t.Fatalf("got %q; want %q", got, want)
	}

	if isUsageError(fmt.Errorf("handler failed")) {
		t.Fatal("handler error is a usage error")
	}

	if !isUsageError(fmt.Errorf("wrapped: %w", &ParseError{Kind: ErrUnknownFlag, Name: "x"})) {
		t.Fatal("wrapped parse error is not a usage error")
	}

	invalid := resolveNow(&Command{Args: []*Arg{{Name: "n", Type: "int"}}}, &Arg{Name: "n", Type: "int"}, "x")
	if !isUsageError(invalid) {
		t.Fatalf("invalid value is not a usage error: %v", invalid)
	}

	missing := filepath.Join(t.TempDir(), "missing")
	for _, arg := range []*Arg{{Name: "in", Type: "io.Reader"}, {Name: "s", Type: "string", AtFile: true}} {
		value := missing
		if arg.AtFile {
			value = "@" + missing
		}

		err := resolveNow(&Command{Args: []*Arg{arg}}, arg, value)
		if err == nil || isUsageError(err) {
			t.Fatalf("%s: unreadable file is a usage error: %v", arg.Name, err)
		}

		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: got %v, want an error wrapping os.ErrNotExist", arg.Name, err)
		}
	}

	// A hook marks invalid input with InvalidValue; its other errors are read failures.
	for _, test := range []struct {
		err   error
		usage bool
	}{
		{err: errors.New("token expired"), usage: false},
		{err: InvalidValue(errors.New("malformed reference")), usage: true},
	} {
		arg := &Arg{Name: "s", Type: "string"}
		cmd := &Command{Args: []*Arg{arg}, Lookup: func(context.Context, *Arg, string) (string, bool, error) {
			return "", true, test.err
		}}

		err := resolveNow(cmd, arg, "x")
		if got := isUsageError(err); got != test.usage {
			t.Fatalf("%v: got usage error %t, want %t", err, got, test.usage)
		}

		if got, want := err.Error(), `invalid value for argument "s": `+test.err.Error(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestParseTwiceResetsValues(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "name", Type: "string", Required: true}}}

	if _, err := cmd.Parse(context.Background(), []string{"--name", "a"}); err != nil {
		t.Fatal(err)
	}

	_, err := cmd.Parse(context.Background(), nil)
	if !errors.Is(err, ErrMissingRequired) {
		t.Fatalf("got %v, want a missing required error", err)
	}

	if cmd.Args[0].Value != nil {
		t.Fatalf("value kept from the first parse: %v", cmd.Args[0].Value)
	}
}

func TestAtFileTrimsNewlineForNonStrings(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"n.txt": "5\n", "crlf.txt": "6\r\n", "s.txt": "text\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cmd := &Command{Args: []*Arg{
		{Name: "n", Type: "int", AtFile: true},
		{Name: "m", Type: "[]int", AtFile: true},
		{Name: "s", Type: "string", AtFile: true},
	}}

	args := []string{"--n", "@" + filepath.Join(dir, "n.txt"), "--m", "@" + filepath.Join(dir, "crlf.txt"), "--s", "@" + filepath.Join(dir, "s.txt")}
	cmds, err := cmd.Parse(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]any{":n": 5, ":m": []int{6}, ":s": "text\n"}
	if got := values(cmds); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestHTTPReaderTimeouts(t *testing.T) {
	defer func(timeout time.Duration) { httpTimeout = timeout }(httpTimeout)
	httpTimeout = 200 * time.Millisecond

	release := make(chan struct{})
	defer close(release)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wait := func() {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}

		switch r.URL.Path {
		case "/no-headers":
			wait()
		case "/stall":
			w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			wait()
		case "/slow-reader":
			w.Write([]byte("one"))
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
			w.Write([]byte("two"))
		}
	}))
	defer server.Close()

	open := func(path string) (io.Reader, *Command, error) {
		arg := &Arg{Name: "in", Type: "io.Reader"}
		cmd := &Command{Args: []*Arg{arg}}
		err := resolveNow(cmd, arg, server.URL+path)
		r, _ := arg.Value.(io.Reader)
		return r, cmd, err
	}

	if _, _, err := open("/no-headers"); !errors.Is(err, errHTTPStalled) {
		t.Fatalf("no headers: got %v, want a stalled error", err)
	}

	r, cmd, err := open("/stall")
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.Cleanup()

	data, err := io.ReadAll(r)
	if !errors.Is(err, errHTTPStalled) || string(data) != "partial" {
		t.Fatalf("stall: got %q, %v; want the data sent before a stalled error", data, err)
	}

	// Time spent between reads, or before the first, is not idle time of the download.
	r, cmd, err = open("/slow-reader")
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.Cleanup()

	time.Sleep(2 * httpTimeout)
	buf := make([]byte, 1)
	got := []byte{}
	for {
		n, err := r.Read(buf)
		got = append(got, buf[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("slow reader: %v after %q", err, got)
		}
		time.Sleep(httpTimeout / 2)
	}

	if string(got) != "onetwo" {
		t.Fatalf("slow reader: got %q", got)
	}
}

func TestParseKeepsCallerValues(t *testing.T) {
	arg := &Arg{Name: "level", Type: "int", Value: 3}
	cmd := &Command{Args: []*Arg{arg}}

	for range 2 {
		if _, err := cmd.Parse(context.Background(), nil); err != nil {
			t.Fatal(err)
		}

		if arg.Value != 3 {
			t.Fatalf("got %v, want the caller's value 3", arg.Value)
		}
	}
}

func TestVersionSubcommandArgs(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	for _, test := range []struct {
		args []string
		want error
	}{
		{args: []string{"version"}, want: ErrVersion},
		{args: []string{"version", "--help"}, want: ErrHelp},
		{args: []string{"version", "--format", "json"}, want: ErrUnknownFlag},
		{args: []string{"version", "extra"}, want: ErrUnexpectedArg},
	} {
		cmd := &Command{Commands: []*Command{{Name: "run", Path: "/run"}}}
		if _, err := cmd.Parse(context.Background(), test.args); !errors.Is(err, test.want) {
			t.Errorf("%v: got %v, want %v", test.args, err, test.want)
		}
	}
}

func TestAtFileTrimsNewlineForValidatedStrings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "level.txt")
	if err := os.WriteFile(path, []byte("debug\n"), 0644); err != nil {
		t.Fatal(err)
	}

	arg := &Arg{Name: "level", Type: "string", AtFile: true, Choices: []string{"debug", "info"}, Validate: EnumValidate}
	cmd := &Command{Args: []*Arg{arg}}
	if _, err := cmd.Parse(context.Background(), []string{"--level", "@" + path}); err != nil {
		t.Fatal(err)
	}

	if arg.Value != "debug" {
		t.Fatalf("got %q, want %q", arg.Value, "debug")
	}
}

func TestInvalidCSVDefaultFromEnvironment(t *testing.T) {
	t.Setenv("HOSTS", `a"b`)

	cmd := &Command{Args: []*Arg{{Name: "hosts", Type: "[]string", Defaults: []string{"$HOSTS"}}}}
	_, err := cmd.Parse(context.Background(), nil)

	var argErr *ArgError
	if !errors.As(err, &argErr) || isUsageError(err) {
		t.Fatalf("got %v, want a non-usage error for the argument", err)
	}
}

func TestBracketsOnlyForFlags(t *testing.T) {
	cmd := &Command{Args: []*Arg{
		{Name: "files", Type: "[]string", Positional: -1},
		{Name: "tag", Type: "[]string"},
	}}

	cmds, err := cmd.Parse(context.Background(), []string{"[draft]", "a,b", "--tag", "x", "--tag", "[y,z]"})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]any{":files": []string{"[draft]", "a,b"}, ":tag": []string{"y", "z"}}
	if got := values(cmds); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCallerValueTakesPlaceOfDefault(t *testing.T) {
	arg := &Arg{Name: "host", Type: "string", Defaults: []string{"b"}, Value: "a"}
	cmd := &Command{Args: []*Arg{arg}}

	for range 2 {
		if _, err := cmd.Parse(context.Background(), nil); err != nil {
			t.Fatal(err)
		}

		if arg.Value != "a" {
			t.Fatalf("got %v, want the caller's value", arg.Value)
		}
	}

	if _, err := cmd.Parse(context.Background(), []string{"--host", "c"}); err != nil || arg.Value != "c" {
		t.Fatalf("got %v, %v; want the value given on the command line", arg.Value, err)
	}
}

type closeRecorder struct {
	io.Reader
	closed bool
}

func (r *closeRecorder) Close() error {
	r.closed = true
	return nil
}

func TestParseFailureClosesReaders(t *testing.T) {
	r := &closeRecorder{Reader: strings.NewReader("x")}
	cmd := &Command{
		Args: []*Arg{{Name: "in", Type: "io.Reader"}, {Name: "n", Type: "int"}},
		Open: func(context.Context, *Arg, string) (io.Reader, bool, error) { return r, true, nil },
	}

	// The invalid value is found once the reader before it is open.
	var argErr *ArgError
	if _, err := cmd.Parse(context.Background(), []string{"--in", "x", "--n", "abc"}); !errors.As(err, &argErr) {
		t.Fatalf("got %v, want an invalid value error", err)
	}

	if !r.closed {
		t.Fatal("reader not closed")
	}
}

func TestMissingCommandError(t *testing.T) {
	for _, test := range []struct{ name, want string }{
		{"", "missing subcommand"},
		{"image", `missing subcommand for "image"`},
	} {
		if got := (&ParseError{Kind: ErrMissingCommand, Name: test.name}).Error(); got != test.want {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}

func TestCallerValueRestoredAfterParse(t *testing.T) {
	arg := &Arg{Name: "name", Type: "string", Defaults: []string{"default"}, Value: "x"}
	cmd := &Command{Args: []*Arg{arg}}

	if _, err := cmd.Parse(context.Background(), []string{"--name", "y"}); err != nil || arg.Value != "y" {
		t.Fatalf("got %v, %v; want the command-line value", arg.Value, err)
	}

	if _, err := cmd.Parse(context.Background(), nil); err != nil || arg.Value != "x" {
		t.Fatalf("got %v, %v; want the caller's value back", arg.Value, err)
	}
}

func TestSubcommandFlagHidesParentNegation(t *testing.T) {
	cmd := &Command{Path: "/", Args: []*Arg{{Name: "verbose", Type: "bool"}}, Commands: []*Command{
		{Name: "child", Path: "/child", Args: []*Arg{{Name: "no-verbose", Type: "string"}}},
	}}

	_, err := cmd.Parse(context.Background(), []string{"child", "--no-verbose", "x"})
	if err == nil || !strings.Contains(err.Error(), "bool negation") {
		t.Fatalf("got %v, want a negation conflict", err)
	}
}

func TestVersionFlagValue(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	cmd := &Command{}
	if _, err := cmd.Parse(context.Background(), []string{"--version"}); !errors.Is(err, ErrVersion) {
		t.Fatalf("got %v, want ErrVersion", err)
	}

	_, err := cmd.Parse(context.Background(), []string{"--version=false"})
	var argErr *ArgError
	if !errors.As(err, &argErr) {
		t.Fatalf("got %v, want an argument error", err)
	}
}

func TestProgramNameWithoutExe(t *testing.T) {
	defer func(args []string) { os.Args = args }(os.Args)

	// Only Windows adds and hides .exe: elsewhere it is part of the name.
	for _, test := range []struct{ arg, windows, other string }{
		{"/usr/bin/app", "app", "app"},
		{"app.EXE", "app", "app.EXE"},
		{"app.exe", "app", "app.exe"},
		{"app.v2", "app.v2", "app.v2"},
	} {
		want := test.other
		if runtime.GOOS == "windows" {
			want = test.windows
		}

		os.Args = []string{test.arg}
		if got := programName(&Command{}); got != want {
			t.Errorf("programName for %q = %q, want %q", test.arg, got, want)
		}
	}
}

func TestInvalidValueNil(t *testing.T) {
	if err := InvalidValue(nil); err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}

func TestVersionSubcommandInheritedFlags(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	cmd := &Command{Path: "/", Args: []*Arg{{Name: "debug", Type: "bool"}}, Commands: []*Command{{Name: "run", Path: "/run"}}}
	if _, err := cmd.Parse(context.Background(), []string{"version", "--debug"}); !errors.Is(err, ErrVersion) {
		t.Fatalf("got %v, want ErrVersion", err)
	}
}

func TestHelpShowsPathLabels(t *testing.T) {
	cmd := &Command{Name: "app", Args: []*Arg{{Name: "config", Type: "string", Labels: map[string][]string{"path": {"exists", "file"}}}}}
	if got := Help([]*Command{cmd}); !strings.Contains(got, "labels: path=exists, path=file") {
		t.Fatalf("labels missing from help:\n%s", got)
	}
}

func TestEmptyListRestoresCallerValue(t *testing.T) {
	arg := &Arg{Name: "tags", Type: "[]string", Value: []string{"a"}}
	cmd := &Command{Args: []*Arg{arg}}

	if _, err := cmd.Parse(context.Background(), []string{"--tags=[]"}); err != nil || arg.Value != nil {
		t.Fatalf("got %v, %v; want the list cleared", arg.Value, err)
	}

	if _, err := cmd.Parse(context.Background(), nil); err != nil || !reflect.DeepEqual(arg.Value, []string{"a"}) {
		t.Fatalf("got %v, %v; want the caller's value back", arg.Value, err)
	}
}

func TestStallTimerStopped(t *testing.T) {
	defer func(timeout time.Duration) { httpTimeout = timeout }(httpTimeout)
	httpTimeout = time.Millisecond

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	// Once stopped, a timer that fired meanwhile does not cancel.
	timer := newStallTimer(cancel)
	for range 100 {
		timer.start()
		timer.stop()
	}
	time.Sleep(10 * time.Millisecond)

	if err := context.Cause(ctx); err != nil {
		t.Fatalf("canceled after stop: %v", err)
	}

	timer.start()
	time.Sleep(10 * time.Millisecond)
	if err := context.Cause(ctx); err != errHTTPStalled {
		t.Fatalf("got %v, want a stall while waiting", err)
	}
}

func TestHelpWidthCountsRunes(t *testing.T) {
	cmd := &Command{Name: "app", Commands: []*Command{{Name: "créer", Help: "Create."}, {Name: "ls", Help: "List."}}}
	got := Help([]*Command{cmd})
	for _, want := range []string{"  créer  Create.", "  ls     List."} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
}

func TestMultipleUnboundedPositionals(t *testing.T) {
	cmd := &Command{Path: "/", Args: []*Arg{{Name: "a", Type: "[]string", Positional: -1}, {Name: "b", Type: "[]string", Positional: -1}}}
	if _, err := cmd.Parse(context.Background(), []string{"x", "y"}); err == nil || !strings.Contains(err.Error(), "only one positional") {
		t.Fatalf("got %v, want an error", err)
	}
}

func TestOwnVersionCommandReplacesFlag(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	cmd := &Command{Path: "/", Commands: []*Command{{Name: "version", Path: "/version"}}}
	if _, err := cmd.Parse(context.Background(), []string{"--version"}); !errors.Is(err, ErrUnknownFlag) {
		t.Fatalf("got %v, want an unknown flag error", err)
	}
}

func TestFileURIPath(t *testing.T) {
	for _, test := range []struct{ path, goos, want string }{
		{"/tmp/in.txt", "linux", "/tmp/in.txt"},
		{"/C:/tmp/in.txt", "windows", `C:\tmp\in.txt`},
		{"/share/in.txt", "windows", `\share\in.txt`},
	} {
		if got := fileURIPath(test.path, test.goos); got != test.want {
			t.Errorf("fileURIPath(%q, %q) = %q, want %q", test.path, test.goos, got, test.want)
		}
	}
}

func TestFileURI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "in.txt")
	if err := os.WriteFile(path, []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	if runtime.GOOS == "windows" {
		uri = (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}).String()
	}

	arg := &Arg{Name: "in", Type: "io.Reader"}
	cmd := &Command{Args: []*Arg{arg}}
	if err := resolveNow(cmd, arg, uri); err != nil {
		t.Fatal(err)
	}
	defer cmd.Cleanup()

	data, err := io.ReadAll(arg.Value.(io.Reader))
	if err != nil || string(data) != "data" {
		t.Fatalf("got %q, %v", data, err)
	}
}

func TestStallTimerLateCallback(t *testing.T) {
	defer func(timeout time.Duration) { httpTimeout = timeout }(httpTimeout)
	httpTimeout = 50 * time.Millisecond

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	// A callback of an ended wait that runs during a new one does not cancel it.
	timer := newStallTimer(cancel)
	timer.mu.Lock()
	timer.waiting = true
	timer.deadline = time.Now().Add(time.Hour)
	timer.mu.Unlock()
	timer.timer.Reset(0)
	time.Sleep(10 * time.Millisecond)

	if err := context.Cause(ctx); err != nil {
		t.Fatalf("canceled by a late callback: %v", err)
	}
}

func TestPathIOErrorIsNotUsage(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("needs a non-root Unix user")
	}

	dir := t.TempDir()
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)

	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir"}}, Validate: PathValidate}
	err := resolveNow(&Command{Args: []*Arg{arg}}, arg, filepath.Join(dir, "sub", "out.txt"))
	if err == nil || isUsageError(err) {
		t.Fatalf("got %v, want a non-usage error", err)
	}
}

func TestSecondParseClosesReaders(t *testing.T) {
	r := &closeRecorder{Reader: strings.NewReader("x")}
	cmd := &Command{
		Args: []*Arg{{Name: "in", Type: "io.Reader"}},
		Open: func(context.Context, *Arg, string) (io.Reader, bool, error) { return r, true, nil },
	}

	if _, err := cmd.Parse(context.Background(), []string{"--in", "x"}); err != nil {
		t.Fatal(err)
	}

	if _, err := cmd.Parse(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if !r.closed {
		t.Fatal("reader of the first parse not closed")
	}
}

func TestHelpHidesShadowedOptions(t *testing.T) {
	sub := &Command{Name: "sub", Path: "/sub", Args: []*Arg{{Name: "name", Type: "string", Help: "Sub name."}}}
	root := &Command{Name: "app", Path: "/", Args: []*Arg{
		{Name: "name", Type: "string", Help: "Root name."},
		{Name: "debug", Type: "bool", Help: "Debug."},
	}, Commands: []*Command{sub}}

	got := Help([]*Command{root, sub})
	if strings.Contains(got, "Root name.") || !strings.Contains(got, "Sub name.") || !strings.Contains(got, "Debug.") {
		t.Fatalf("shadowed option shown or other options missing:\n%s", got)
	}
}

func TestPathCleanBothSeparators(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("forward and back slashes are both separators only on Windows")
	}

	arg := &Arg{Name: "p", Labels: map[string][]string{"path": {"clean"}}}
	var pathErr *PathError
	if err := PathValidate(arg, "a/../../secret"); !errors.As(err, &pathErr) {
		t.Fatalf("got %v, want a clean path error", err)
	}
}

func TestPathThroughFileIsUsage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix error")
	}

	file := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}

	arg := &Arg{Name: "state", Type: "string", Labels: map[string][]string{"path": {"exists"}}, Validate: PathValidate}
	err := resolveNow(&Command{Args: []*Arg{arg}}, arg, filepath.Join(file, "x"))
	if err == nil || !isUsageError(err) {
		t.Fatalf("got %v, want a usage error", err)
	}
}

func TestOwnVersionFlagKeepsSubcommandOut(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	cmd := &Command{Path: "/", Args: []*Arg{{Name: "version", Type: "bool"}}, Commands: []*Command{{Name: "run", Path: "/run"}}}
	if _, err := cmd.Parse(context.Background(), []string{"version"}); !errors.Is(err, ErrUnexpectedArg) {
		t.Fatalf("got %v, want no built-in version subcommand", err)
	}
}

// resolveNow sets a value given on the command line and resolves it at once, as Parse does
// once the command line has been parsed.
func resolveNow(cmd *Command, arg *Arg, s string) error {
	q := &queue{pinned: -1}
	if err := cmd.setArg(q, arg, s); err != nil {
		return err
	}

	for _, v := range q.values {
		if err := v.cmd.setArgValue(context.Background(), v.arg, v.raw, v.s, v.appending); err != nil {
			return err
		}
	}

	return nil
}

func TestValuesResolveAfterParsing(t *testing.T) {
	for _, tail := range [][]string{{"-h"}, {"--bogus"}, {"extra"}} {
		dir := filepath.Join(t.TempDir(), "made")
		looked := false
		cmd := &Command{
			Args: []*Arg{
				{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir", "dir"}}, Validate: PathValidate},
				{Name: "token", Type: "string"},
			},
			Lookup: func(context.Context, *Arg, string) (string, bool, error) {
				looked = true
				return "", false, nil
			},
		}

		_, err := cmd.Parse(context.Background(), append([]string{"--out", dir, "--token", "t"}, tail...))
		if err == nil {
			t.Fatalf("%v: want an error", tail)
		}

		if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
			t.Errorf("%v: directory created before the command line was parsed", tail)
		}

		if looked {
			t.Errorf("%v: value looked up before the command line was parsed", tail)
		}
	}
}

func TestOnlyKeptValuesResolve(t *testing.T) {
	seen := []string{}
	cmd := &Command{
		Args: []*Arg{{Name: "n", Type: "int"}, {Name: "s", Type: "[]string"}},
		Lookup: func(_ context.Context, _ *Arg, s string) (string, bool, error) {
			seen = append(seen, s)
			return s, true, nil
		},
	}

	_, err := cmd.Parse(context.Background(), []string{"--n", "bad", "--s", "a", "--n", "2", "--s", "[b,c]", "--s", "d"})
	if err != nil {
		t.Fatal(err)
	}

	if got := cmd.Args[0].Value; got != 2 {
		t.Errorf("n = %v, want 2", got)
	}

	if got := cmd.Args[1].Value.([]string); !slices.Equal(got, []string{"b", "c", "d"}) {
		t.Errorf("s = %v, want [b c d]", got)
	}

	if !slices.Equal(seen, []string{"2", "b", "c", "d"}) {
		t.Errorf("resolved %v, want [2 b c d]", seen)
	}
}

func TestMissingCommandBeforeResolution(t *testing.T) {
	looked := false
	cmd := &Command{
		Name:     "app",
		Args:     []*Arg{{Name: "token", Type: "string"}, {Name: "name", Type: "string", Required: true}},
		Commands: []*Command{{Name: "run"}},
		Lookup: func(context.Context, *Arg, string) (string, bool, error) {
			looked = true
			return "", false, nil
		},
	}

	_, err := cmd.Parse(context.Background(), []string{"--token", "t"})
	if !errors.Is(err, ErrMissingCommand) {
		t.Fatalf("got %v, want a missing subcommand error", err)
	}

	if looked {
		t.Error("value looked up before the missing subcommand was reported")
	}
}

func TestOptionalPositionalDoesNotHideCommands(t *testing.T) {
	newCmd := func() *Command {
		return &Command{
			Args:     []*Arg{{Name: "name", Type: "string", Positional: 1}},
			Commands: []*Command{{Name: "list"}},
		}
	}

	cmds, err := newCmd().Parse(context.Background(), []string{"list"})
	if err != nil || len(cmds) != 2 || cmds[1].Name != "list" {
		t.Fatalf("got %d commands, %v; want the list subcommand", len(cmds), err)
	}

	cmds, err = newCmd().Parse(context.Background(), []string{"x", "list"})
	if err != nil || len(cmds) != 2 || cmds[0].Args[0].Value != "x" {
		t.Fatalf("got %v; want name x and the list subcommand", err)
	}
}

func TestInvalidDefaultIsNotUsage(t *testing.T) {
	t.Setenv("CLI_TEST_PORT", "abc")
	cmd := &Command{Args: []*Arg{{Name: "port", Type: "int", Defaults: []string{"$CLI_TEST_PORT"}}}}

	_, err := cmd.Parse(context.Background(), nil)
	if err == nil || isUsageError(err) {
		t.Fatalf("got %v, want a non-usage error", err)
	}

	if !strings.Contains(err.Error(), "default") {
		t.Errorf("error %q does not name the default", err)
	}
}

func TestNegationConflictsWithAlias(t *testing.T) {
	// A long alias is negated, so --no-loud would be both; a single-letter one is not.
	cmd := &Command{Args: []*Arg{
		{Name: "verbose", Aliases: []string{"loud"}, Type: "bool"},
		{Name: "no-loud", Type: "string"},
	}}

	if _, err := cmd.Parse(context.Background(), []string{"--no-loud", "x"}); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("got %v, want a conflict error", err)
	}
}

func TestInvalidFetchedContentIsNotUsage(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "n.txt")
	if err := os.WriteFile(file, []byte("abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		value string
		usage bool
	}{
		{"@" + file, false},
		{"abc", true},
		{"@@abc", true},
	} {
		cmd := &Command{Args: []*Arg{{Name: "n", Type: "int", AtFile: true}}}
		_, err := cmd.Parse(context.Background(), []string{"--n", test.value})
		if err == nil || isUsageError(err) != test.usage {
			t.Errorf("%s: got %v, want usage error %t", test.value, err, test.usage)
		}
	}
}

func TestHelpListsVersionWithoutSubcommands(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	if help := Help([]*Command{{Name: "app"}}); !strings.Contains(help, "--version") {
		t.Errorf("help does not list --version:\n%s", help)
	}

	cmd := &Command{Name: "app", Args: []*Arg{{Name: "version", Type: "string"}}}
	if help := Help([]*Command{cmd}); strings.Contains(help, "Show version information") {
		t.Errorf("help lists the built-in --version next to the CLI's own:\n%s", help)
	}
}

func TestHelpFlagTakesNoValue(t *testing.T) {
	_, err := (&Command{}).Parse(context.Background(), []string{"--help=true"})

	var argErr *ArgError
	if !errors.As(err, &argErr) || !strings.Contains(err.Error(), "does not take a value") {
		t.Fatalf("got %v, want a flag value error", err)
	}
}

func TestValueSetBetweenParsesIsReplaced(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "n", Type: "int"}}}

	if _, err := cmd.Parse(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	cmd.Args[0].Value = 5
	if _, err := cmd.Parse(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if cmd.Args[0].Value != nil {
		t.Errorf("got %v, want the value set before the first Parse, nil", cmd.Args[0].Value)
	}
}

func TestReaderValidatedBeforeOpen(t *testing.T) {
	opened := false
	cmd := &Command{
		Args: []*Arg{{Name: "in", Type: "io.Reader", Validate: func(*Arg, string) error { return errors.New("bad") }}},
		Open: func(context.Context, *Arg, string) (io.Reader, bool, error) {
			opened = true
			return strings.NewReader(""), true, nil
		},
	}

	if _, err := cmd.Parse(context.Background(), []string{"--in", "x"}); err == nil {
		t.Fatal("want a validation error")
	}

	if opened {
		t.Error("reader opened before its value was validated")
	}
}

func TestMissingRequiredBeforeResolution(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made")
	cmd := &Command{Args: []*Arg{
		{Name: "src", Type: "string", Positional: 1, Required: true},
		{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir", "dir"}}, Validate: PathValidate},
	}}

	if _, err := cmd.Parse(context.Background(), []string{"--out", dir}); !errors.Is(err, ErrMissingRequired) {
		t.Fatalf("got %v, want a missing required argument error", err)
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("directory created before the missing argument was reported")
	}
}

func TestExecRejectsDirectory(t *testing.T) {
	arg := &Arg{Name: "tool", Type: "string", Labels: map[string][]string{"path": {"exec"}}, Validate: PathValidate}
	if err := resolveNow(&Command{Args: []*Arg{arg}}, arg, t.TempDir()); err == nil {
		t.Fatal("a directory passed as executable")
	}
}

func TestHelpListsVersionWithPositionals(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	cmd := &Command{
		Name:     "app",
		Args:     []*Arg{{Name: "src", Type: "string", Positional: 1}},
		Commands: []*Command{{Name: "run"}},
	}

	// The positional keeps Parse from adding the version subcommand.
	_, _ = cmd.Parse(context.Background(), []string{"-h"})
	if help := Help([]*Command{cmd}); !strings.Contains(help, "--version") {
		t.Errorf("help does not list --version:\n%s", help)
	}
}

func TestHelpHidesRedefinedNames(t *testing.T) {
	sub := &Command{Name: "sub", Args: []*Arg{{Name: "version-check", Aliases: []string{"v"}, Type: "bool"}}}
	root := &Command{Name: "app", Args: []*Arg{{Name: "verbose", Aliases: []string{"v"}, Type: "bool"}}, Commands: []*Command{sub}}

	help := Help([]*Command{root, sub})
	if strings.Contains(help, "-v, --[no-]verbose") || !strings.Contains(help, "--[no-]verbose") {
		t.Errorf("help does not drop the redefined -v from --verbose:\n%s", help)
	}
}

func TestValuesResolveInCommandLineOrder(t *testing.T) {
	seen := []string{}
	cmd := &Command{
		Args: []*Arg{{Name: "in", Type: "string", Positional: 1}, {Name: "out", Type: "string"}},
		Lookup: func(_ context.Context, _ *Arg, s string) (string, bool, error) {
			seen = append(seen, s)
			return s, true, nil
		},
	}

	if _, err := cmd.Parse(context.Background(), []string{"a", "--out", "b"}); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(seen, []string{"a", "b"}) {
		t.Errorf("resolved %v, want [a b]", seen)
	}
}

func TestHelpListsVersionInSubcommands(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	sub := &Command{Name: "run"}
	root := &Command{Name: "app", Args: []*Arg{{Name: "src", Type: "string", Positional: 1}}, Commands: []*Command{sub}}

	if help := Help([]*Command{root, sub}); !strings.Contains(help, "--version") {
		t.Errorf("subcommand help does not list --version:\n%s", help)
	}
}

func TestMkdirChecksNotExistsFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir", "dir", "not-exists"}}, Validate: PathValidate}

	if err := resolveNow(&Command{Args: []*Arg{arg}}, arg, dir); err != nil {
		t.Fatalf("got %v, want the directory created", err)
	}

	if err := resolveNow(&Command{Args: []*Arg{arg}}, arg, dir); !errors.Is(err, ErrPathNotExists) {
		t.Fatalf("got %v, want a not-exists error", err)
	}
}

func TestWhitespaceDefaults(t *testing.T) {
	t.Setenv("CLI_TEST_SEP", " ")
	cmd := &Command{Args: []*Arg{
		{Name: "sep", Type: "string", Defaults: []string{"$CLI_TEST_SEP"}},
		{Name: "list", Type: "[]string", Defaults: []string{"$CLI_TEST_SEP"}},
		{Name: "port", Type: "int", Defaults: []string{"$CLI_TEST_SEP"}},
	}}

	if _, err := cmd.Parse(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if cmd.Args[0].Value != " " {
		t.Errorf("sep = %q, want a space", cmd.Args[0].Value)
	}

	if cmd.Args[1].Value != nil {
		t.Errorf("list = %v, want none", cmd.Args[1].Value)
	}

	if cmd.Args[2].Value != nil {
		t.Errorf("port = %v, want none", cmd.Args[2].Value)
	}
}

func TestDefaultWithTooManyValues(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "pair", Type: "[]string", Positional: 2, Defaults: []string{"a,b,c"}}}}

	_, err := cmd.Parse(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "3 values, but the argument takes 2") {
		t.Fatalf("got %v, want a too many values error", err)
	}
}

func TestVersionCommandLeavesTreeAlone(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	cmd := &Command{Name: "app", Commands: []*Command{{Name: "run"}}}

	cmds, err := cmd.Parse(context.Background(), []string{"version"})
	if err != ErrVersion || len(cmds) != 2 || !cmds[1].version {
		t.Fatalf("got %d commands, %v; want the version command", len(cmds), err)
	}

	if len(cmd.Commands) != 1 {
		t.Errorf("Parse added %d commands to the tree", len(cmd.Commands)-1)
	}

	if help := Help([]*Command{cmd}); !strings.Contains(help, "Show version information.") {
		t.Errorf("help does not list the version command:\n%s", help)
	}
}

func TestParseKeepsCallerCleanups(t *testing.T) {
	closed := false
	cmd := &Command{Cleanups: []func() error{func() error { closed = true; return nil }}}

	for range 2 {
		if _, err := cmd.Parse(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
	}

	if closed || len(cmd.Cleanups) != 1 {
		t.Fatalf("closed %t, %d cleanups; want the caller's cleanup kept", closed, len(cmd.Cleanups))
	}
}

func TestParseErrorKeepsCallerCleanups(t *testing.T) {
	callerClosed := false
	readers := []*closeRecorder{}
	cmd := &Command{
		Args:     []*Arg{{Name: "in", Type: "io.Reader"}},
		Cleanups: []func() error{func() error { callerClosed = true; return nil }},
		Open: func(context.Context, *Arg, string) (io.Reader, bool, error) {
			r := &closeRecorder{Reader: strings.NewReader("x")}
			readers = append(readers, r)
			return r, true, nil
		},
	}

	if _, err := cmd.Parse(context.Background(), []string{"-h"}); err != ErrHelp {
		t.Fatalf("got %v, want ErrHelp", err)
	}

	for range 2 {
		if _, err := cmd.Parse(context.Background(), []string{"--in", "x"}); err != nil {
			t.Fatal(err)
		}
	}

	if callerClosed {
		t.Error("the caller's cleanup ran during Parse")
	}

	if len(readers) != 2 || !readers[0].closed || readers[1].closed {
		t.Errorf("want the first reader closed by the second Parse and the second open")
	}
}

func TestFetchedInvalidPathIsNotUsage(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	ref := filepath.Join(dir, "ref.txt")
	if err := os.WriteFile(ref, []byte(filepath.Join(file, "sub", "out")), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := &Command{Args: []*Arg{{Name: "out", Type: "string", AtFile: true, Labels: map[string][]string{"path": {"mkdir"}}, Validate: PathValidate}}}
	_, err := cmd.Parse(context.Background(), []string{"--out", "@" + ref})
	if err == nil || isUsageError(err) {
		t.Fatalf("got %v, want a non-usage error", err)
	}
}

func TestCleanupAddedBetweenParsesIsKept(t *testing.T) {
	cmd := &Command{}
	if _, err := cmd.Parse(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	closed := false
	cmd.Cleanups = append(cmd.Cleanups, func() error { closed = true; return nil })
	if _, err := cmd.Parse(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if closed {
		t.Error("a cleanup added between two Parses ran during Parse")
	}
}

func TestFailedParseLeavesSliceAlone(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "labels", Type: "[]string", Value: []string{"a"}}}}

	if _, err := cmd.Parse(context.Background(), []string{"--labels", "x", "-h"}); err != ErrHelp {
		t.Fatalf("got %v, want ErrHelp", err)
	}

	if got, _ := cmd.Args[0].Value.([]string); !slices.Equal(got, []string{"a"}) {
		t.Errorf("labels = %v, want [a]", cmd.Args[0].Value)
	}
}

func TestSplitLeading(t *testing.T) {
	closeErr := errors.New("close")
	otherErr := errors.New("other")

	first, rest, split := splitLeading(errors.Join(errors.Join(ErrHelp, closeErr), otherErr))
	if !split || first != ErrHelp || !errors.Is(rest, closeErr) || !errors.Is(rest, otherErr) || errors.Is(rest, ErrHelp) {
		t.Errorf("got %v, %v", first, rest)
	}

	if first, rest, split := splitLeading(ErrHelp); split || first != ErrHelp || rest != nil {
		t.Errorf("got %v, %v for a lone error", first, rest)
	}
}

func TestRequiredWithEmptyOptionalDefaultBeforeResolution(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made")
	cmd := &Command{Args: []*Arg{
		{Name: "token", Type: "string", Required: true, Defaults: []string{"$CLI_TEST_UNSET_TOKEN"}, DefaultsOptional: []bool{true}},
		{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir", "dir"}}, Validate: PathValidate},
	}}

	if _, err := cmd.Parse(context.Background(), []string{"--out", dir}); !errors.Is(err, ErrMissingRequired) {
		t.Fatalf("got %v, want a missing required argument error", err)
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("directory created before the missing argument was reported")
	}
}

func TestGivenFalseAfterFailedParse(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "name", Type: "string"}}}

	if _, err := cmd.Parse(context.Background(), []string{"--name", "x", "--bogus"}); !errors.Is(err, ErrUnknownFlag) {
		t.Fatalf("got %v, want an unknown flag error", err)
	}

	if cmd.Args[0].Given() {
		t.Error("Given reports a value that was never resolved")
	}
}

func TestHelpNegatesLongBoolAliases(t *testing.T) {
	cmd := &Command{Name: "app", Args: []*Arg{{Name: "verbose", Aliases: []string{"v", "debug"}, Type: "bool"}}}

	if help := Help([]*Command{cmd}); !strings.Contains(help, "-v, --[no-]verbose, --[no-]debug") {
		t.Errorf("help does not show --[no-]debug:\n%s", help)
	}
}

func TestHelpWithOtherDashes(t *testing.T) {
	for _, token := range []string{"--h", "-help"} {
		if _, err := (&Command{}).Parse(context.Background(), []string{token}); err != ErrHelp {
			t.Errorf("%s: got %v, want ErrHelp", token, err)
		}
	}
}

func TestAtFileKeepsLoneCarriageReturn(t *testing.T) {
	file := filepath.Join(t.TempDir(), "v.txt")
	for _, test := range []struct{ content, want string }{
		{"a\r\n", "a"},
		{"a\n", "a"},
		{"a\r", "a\r"},
	} {
		if err := os.WriteFile(file, []byte(test.content), 0o600); err != nil {
			t.Fatal(err)
		}

		arg := &Arg{Name: "v", Type: "string", AtFile: true, Choices: []string{"a", "a\r"}}
		if err := resolveNow(&Command{Args: []*Arg{arg}}, arg, "@"+file); err != nil || arg.Value != test.want {
			t.Errorf("%q: got %q, %v; want %q", test.content, arg.Value, err, test.want)
		}
	}
}

func TestSplitLeadingOnlyJoins(t *testing.T) {
	err := fmt.Errorf("deploy: %w (%w)", ErrHelp, io.EOF)
	if first, rest, split := splitLeading(err); split || first != err || rest != nil {
		t.Errorf("got %v, %v; want the error as it is", first, rest)
	}
}

func TestShortRequiredSliceBeforeResolution(t *testing.T) {
	// A default of the wrong count is an invalid default, not the user's missing value.
	for _, test := range []struct {
		arg     *Arg
		missing bool
	}{
		{&Arg{Name: "pair", Type: "[]string", Positional: 2, Required: true, Defaults: []string{"a.txt"}}, false},
		{&Arg{Name: "pair", Type: "[]string", Positional: 2, Required: true, Value: []string{}}, true},
	} {
		dir := filepath.Join(t.TempDir(), "made")
		cmd := &Command{Args: []*Arg{
			test.arg,
			{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir", "dir"}}, Validate: PathValidate},
		}}

		_, err := cmd.Parse(context.Background(), []string{"--out", dir})
		if err == nil || errors.Is(err, ErrMissingRequired) != test.missing {
			t.Fatalf("got %v, want missing required %v", err, test.missing)
		}

		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("directory created before the missing argument was reported")
		}
	}
}

func TestNotExistsRejectsDanglingSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}

	link := filepath.Join(t.TempDir(), "out")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), link); err != nil {
		t.Fatal(err)
	}

	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"not-exists"}}, Validate: PathValidate}
	if err := resolveNow(&Command{Args: []*Arg{arg}}, arg, link); !errors.Is(err, ErrPathNotExists) {
		t.Fatalf("got %v, want a not-exists error", err)
	}
}

func TestFailedParseRestoresResolvedValues(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "name", Type: "string", Value: "old"}, {Name: "count", Type: "int"}}}

	var argErr *ArgError
	if _, err := cmd.Parse(context.Background(), []string{"--name", "foo", "--count", "abc"}); !errors.As(err, &argErr) {
		t.Fatalf("got %v, want an invalid value error", err)
	}

	if cmd.Args[0].Given() || cmd.Args[0].Value != "old" {
		t.Errorf("name: Given %t, Value %v; want the value from before Parse", cmd.Args[0].Given(), cmd.Args[0].Value)
	}

	if cmd.Args[1].Given() {
		t.Error("count: Given for a value that failed to resolve")
	}
}

func TestSubcommandsWithUnboundedPositional(t *testing.T) {
	cmd := &Command{
		Args:     []*Arg{{Name: "files", Type: "[]string", Positional: -1}},
		Commands: []*Command{{Name: "run"}},
	}

	if _, err := cmd.Parse(context.Background(), []string{"run"}); err == nil || !strings.Contains(err.Error(), "cannot have a positional argument") {
		t.Fatalf("got %v, want a tree error", err)
	}
}

func TestSplitLeadingSingleJoin(t *testing.T) {
	err := errors.Join(ErrHelp, nil)
	if first, rest, split := splitLeading(err); !split || first != ErrHelp || rest != nil {
		t.Errorf("got %v, %v; want ErrHelp alone", first, rest)
	}
}

func TestFailedResolutionRestoresSlice(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "count", Type: "int"}, {Name: "tags", Type: "[]string", Value: []string{"x"}}}}

	var argErr *ArgError
	if _, err := cmd.Parse(context.Background(), []string{"--count", "abc", "--tags", "a"}); !errors.As(err, &argErr) {
		t.Fatalf("got %v, want an invalid value error", err)
	}

	if got, _ := cmd.Args[1].Value.([]string); cmd.Args[1].Given() || !slices.Equal(got, []string{"x"}) {
		t.Errorf("tags: Given %t, Value %v; want [x] not given", cmd.Args[1].Given(), cmd.Args[1].Value)
	}
}

func TestStdinOnlyOnce(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "files", Type: "[]io.Reader", Positional: -1}}}

	_, err := cmd.Parse(context.Background(), []string{"-", "-"})
	if err == nil || !strings.Contains(err.Error(), "stdin (-) can only be given once") || !isUsageError(err) {
		t.Fatalf("got %v, want a usage error for the second -", err)
	}

	if _, err := cmd.Parse(context.Background(), []string{"-"}); err != nil {
		t.Fatalf("a new Parse may read stdin again: %v", err)
	}
}

func TestHelpShortName(t *testing.T) {
	cmd := &Command{Name: "app", Args: []*Arg{{Name: "x", Type: "bool"}, {Name: "n", Type: "int"}}}

	help := Help([]*Command{cmd})
	if !strings.Contains(help, "-x, --no-x") || !strings.Contains(help, "  -n  ") {
		t.Errorf("help does not show the short forms:\n%s", help)
	}
}

// sliceError is an error whose type cannot be compared.
type sliceError []string

func (e sliceError) Error() string { return strings.Join(e, ", ") }

func TestSplitLeadingUncomparable(t *testing.T) {
	err := sliceError{"a", "b"}
	if _, _, split := splitLeading(err); split {
		t.Error("split an error that errors.Join did not make")
	}
}

func TestFailedParseDropsDefaults(t *testing.T) {
	t.Setenv("CLI_TEST_PORT", "abc")
	cmd := &Command{Args: []*Arg{
		{Name: "name", Type: "string", Defaults: []string{"x"}},
		{Name: "port", Type: "int", Defaults: []string{"$CLI_TEST_PORT"}},
	}}

	if _, err := cmd.Parse(context.Background(), nil); err == nil {
		t.Fatal("want an invalid default error")
	}

	if cmd.Args[0].Value != nil {
		t.Errorf("name = %v, want no value after the failed Parse", cmd.Args[0].Value)
	}
}

func TestStdinDefaultNotShared(t *testing.T) {
	cmd := &Command{Args: []*Arg{
		{Name: "in", Type: "io.Reader", Positional: 1},
		{Name: "log", Type: "io.Reader", Defaults: []string{"-"}},
	}}

	_, err := cmd.Parse(context.Background(), []string{"-"})
	if err == nil || !strings.Contains(err.Error(), `stdin (-) is already read by "in"`) || !isUsageError(err) {
		t.Fatalf("got %v, want an error for the second reader of stdin", err)
	}

	// in.txt does not exist; what matters is that - after --log is its value.
	if _, err := cmd.Parse(context.Background(), []string{"in.txt", "--log", "-"}); errors.Is(err, ErrMissingValue) {
		t.Fatalf("--log - taken as a missing value: %v", err)
	}
}

func TestFlagValueForgotten(t *testing.T) {
	newCmd := func() *Command {
		return &Command{Args: []*Arg{{Name: "output", Type: "string"}, {Name: "verbose", Type: "bool"}, {Name: "n", Type: "int"}}}
	}

	if _, err := newCmd().Parse(context.Background(), []string{"--output", "--verbose"}); !errors.Is(err, ErrMissingValue) {
		t.Fatalf("got %v, want a missing value error", err)
	}

	cmd := newCmd()
	if _, err := cmd.Parse(context.Background(), []string{"--output", "--other", "--n", "-5"}); err != nil || cmd.Args[0].Value != "--other" || cmd.Args[2].Value != -5 {
		t.Fatalf("got %v, output %v, n %v; want an unknown flag and a negative number taken as values", err, cmd.Args[0].Value, cmd.Args[2].Value)
	}
}

func TestSummaryInitialsAndEtc(t *testing.T) {
	for _, test := range []struct{ in, want string }{
		{"Formats json, yaml, etc. The default is json.", "Formats json, yaml, etc."},
		{"Uses the J. Smith algorithm.", "Uses the J. Smith algorithm."},
	} {
		if got := Summary(test.in); got != test.want {
			t.Errorf("Summary(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}

func TestFlagValueDoubleDash(t *testing.T) {
	cmd := &Command{Args: []*Arg{{Name: "output", Type: "string"}, {Name: "files", Type: "[]string", Positional: -1}}}

	if _, err := cmd.Parse(context.Background(), []string{"--output", "--", "-x"}); !errors.Is(err, ErrMissingValue) {
		t.Fatalf("got %v, want a missing value error", err)
	}

	if _, err := cmd.Parse(context.Background(), []string{"--output=--", "--", "-x"}); err != nil || cmd.Args[0].Value != "--" {
		t.Fatalf("got %v, output %v; want -- as the inline value", err, cmd.Args[0].Value)
	}
}

func TestPathMkdirRejectedLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"file", "mkdir"}}}

	if err := PathValidate(arg, filepath.Join(dir, "new", "x.txt")); err == nil {
		t.Fatal("want an error for a file that does not exist")
	}

	if _, err := os.Stat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
		t.Errorf("the parent was created for a rejected path: %v", err)
	}
}

func TestSubcommandTakenByRequiredPositional(t *testing.T) {
	cmd := &Command{
		Args:     []*Arg{{Name: "name", Type: "string", Positional: 1, Required: true}},
		Commands: []*Command{{Name: "add"}},
	}

	var parseErr *ParseError
	if _, err := cmd.Parse(context.Background(), []string{"add"}); !errors.As(err, &parseErr) || parseErr.Kind != ErrMissingRequired || parseErr.Name != "name" {
		t.Fatalf("got %v, want the missing positional", err)
	}

	if _, err := cmd.Parse(context.Background(), []string{"bob", "add"}); err != nil {
		t.Fatalf("got %v, want the subcommand after the positional", err)
	}
}

func TestBuiltinVersionHelpOmitsVersionFlag(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	Version = "1.0.0"

	root := &Command{Name: "app", Commands: []*Command{{Name: "run"}}}
	v := root.versionCommand()
	if help := Help([]*Command{root, v}); strings.Contains(help, "--version") {
		t.Errorf("the version command's help lists --version:\n%s", help)
	}
}

func TestOptionalBeforeRequiredWithSubcommands(t *testing.T) {
	cmd := &Command{
		Args: []*Arg{
			{Name: "opt", Type: "string", Positional: 1},
			{Name: "req", Type: "string", Positional: 1, Required: true},
		},
		Commands: []*Command{{Name: "sub"}},
	}

	if _, err := cmd.Parse(context.Background(), []string{"x", "sub"}); err == nil || !strings.Contains(err.Error(), "cannot come before") {
		t.Fatalf("got %v, want the tree rejected", err)
	}
}

func TestOptionalBeforeRequiredWithoutSubcommands(t *testing.T) {
	cmd := &Command{Args: []*Arg{
		{Name: "src", Type: "string", Positional: 1},
		{Name: "dst", Type: "string", Positional: 1, Required: true},
	}}

	if _, err := cmd.Parse(context.Background(), []string{"out.txt"}); err == nil || !strings.Contains(err.Error(), "cannot come before") {
		t.Fatalf("got %v, want the tree rejected", err)
	}
}

func TestRequiredFlagAfterOptionalPositional(t *testing.T) {
	cmd := &Command{
		Args: []*Arg{
			{Name: "target", Type: "string", Positional: 1},
			{Name: "token", Type: "string", Required: true},
		},
		Commands: []*Command{{Name: "sub"}},
	}

	if _, err := cmd.Parse(context.Background(), []string{"--token", "t", "sub"}); err != nil {
		t.Fatalf("a required flag after an optional positional was rejected: %v", err)
	}
}

func TestLookupTypedValue(t *testing.T) {
	for _, test := range []struct {
		err   error
		usage bool
	}{{nil, false}, {ErrTyped, true}} {
		cmd := &Command{
			Args: []*Arg{{Name: "n", Type: "int"}},
			Lookup: func(context.Context, *Arg, string) (string, bool, error) {
				return "abc", true, test.err
			},
		}

		_, err := cmd.Parse(context.Background(), []string{"--n", "x"})
		if err == nil || isUsageError(err) != test.usage {
			t.Errorf("Lookup error %v: got %v, want usage error %t", test.err, err, test.usage)
		}
	}
}

func TestHelpUsageParentPositionals(t *testing.T) {
	root := &Command{Name: "prog", Args: []*Arg{{Name: "repo", Type: "string", Positional: 1, Required: true}}}
	push := &Command{Name: "push", Args: []*Arg{{Name: "force", Type: "bool"}}}
	root.Commands = []*Command{push}

	if help := Help([]*Command{root, push}); !strings.Contains(help, "Usage: prog <repo> push [options]") {
		t.Errorf("the usage line does not show the parent's positional:\n%s", help)
	}
}

func TestSubcommandNameAfterDoubleDash(t *testing.T) {
	cmd := &Command{
		Args:     []*Arg{{Name: "name", Type: "string", Positional: 1, Required: true}},
		Commands: []*Command{{Name: "build"}},
	}

	var parseErr *ParseError
	if _, err := cmd.Parse(context.Background(), []string{"--", "build"}); !errors.As(err, &parseErr) || parseErr.Kind != ErrMissingCommand {
		t.Fatalf("got %v, want a missing subcommand error", err)
	}
}

func TestMistypedSubcommandNamed(t *testing.T) {
	cmd := &Command{
		Name:     "prog",
		Args:     []*Arg{{Name: "context", Type: "string", Positional: 1}},
		Commands: []*Command{{Name: "list"}},
	}

	_, err := cmd.Parse(context.Background(), []string{"lsit"})
	if !errors.Is(err, ErrMissingCommand) || !strings.Contains(err.Error(), `"lsit" is not one`) {
		t.Fatalf("got %v, want a missing subcommand error naming lsit", err)
	}

	if _, err := cmd.Parse(context.Background(), []string{"ctx", "list"}); err != nil {
		t.Fatal(err)
	}
}

func TestMkdirResolvedLast(t *testing.T) {
	dir := t.TempDir()
	cmd := &Command{Args: []*Arg{
		{Name: "out", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}, Validate: PathValidate},
		{Name: "count", Type: "int"},
	}}

	out := filepath.Join(dir, "new")
	if _, err := cmd.Parse(context.Background(), []string{"--out", out, "--count", "nope"}); err == nil {
		t.Fatal("want an invalid value error")
	}

	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("the directory was created for a failed command line: %v", err)
	}
}

func TestMkdirAfterDefaults(t *testing.T) {
	t.Setenv("CLI_TEST_LEVEL", "abc")
	dir := t.TempDir()
	cmd := &Command{Args: []*Arg{
		{Name: "out", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}, Validate: PathValidate},
		{Name: "level", Type: "int", Defaults: []string{"$CLI_TEST_LEVEL"}},
	}}

	out := filepath.Join(dir, "new")
	if _, err := cmd.Parse(context.Background(), []string{"--out", out}); err == nil {
		t.Fatal("want an invalid default error")
	}

	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("the directory was created for a failed command line: %v", err)
	}
}

func TestFileURIQueryOrFragment(t *testing.T) {
	for _, uri := range []string{"file:///data/report#2.csv", "file:///tmp/a?b"} {
		arg := &Arg{Name: "in", Type: "io.Reader"}
		cmd := &Command{Args: []*Arg{arg}}
		if err := resolveNow(cmd, arg, uri); err == nil || !strings.Contains(err.Error(), "query or fragment") || !isUsageError(err) {
			t.Errorf("%s: got %v, want a usage error about the query or fragment", uri, err)
		}
		cmd.Cleanup()
	}
}

func TestMkdirRemovedOnFailure(t *testing.T) {
	dir := t.TempDir()
	newCmd := func() *Command {
		return &Command{Args: []*Arg{
			{Name: "out", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}, Validate: PathValidate},
			{Name: "cache", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir", ".d"}}, Validate: PathValidate},
		}}
	}

	out := filepath.Join(dir, "a", "out")
	if _, err := newCmd().Parse(context.Background(), []string{"--out", out, "--cache", filepath.Join(dir, "a", "x.txt")}); err == nil {
		t.Fatal("want an extension error")
	}

	if _, err := os.Stat(filepath.Join(dir, "a")); !os.IsNotExist(err) {
		t.Errorf("the directories mkdir created were not removed: %v", err)
	}

	// A directory that existed before is kept.
	if err := os.Mkdir(filepath.Join(dir, "b"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := newCmd().Parse(context.Background(), []string{"--out", filepath.Join(dir, "b"), "--cache", "x.txt"}); err == nil {
		t.Fatal("want an extension error")
	}
	if _, err := os.Stat(filepath.Join(dir, "b")); err != nil {
		t.Errorf("an existing directory was removed: %v", err)
	}
}

func TestMkdirRemovedAcrossRelativePaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	cmd := &Command{Args: []*Arg{
		{Name: "a", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}, Validate: PathValidate},
		{Name: "b", Type: "string", Labels: map[string][]string{"path": {"mkdir"}}, Validate: PathValidate},
		{Name: "c", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir", ".d"}}, Validate: PathValidate},
	}}

	if _, err := cmd.Parse(context.Background(), []string{"--a", filepath.Join(dir, "x"), "--b", filepath.Join("x", "y", "f.txt"), "--c", "z.txt"}); err == nil {
		t.Fatal("want an extension error")
	}

	if _, err := os.Stat(filepath.Join(dir, "x")); !os.IsNotExist(err) {
		t.Errorf("the directories mkdir created were not removed: %v", err)
	}
}

func TestOptionalBlankDefaultFallsThrough(t *testing.T) {
	t.Setenv("CLI_TEST_PORT", " ")
	cmd := &Command{Args: []*Arg{{Name: "port", Type: "int", Defaults: []string{"$CLI_TEST_PORT", "8080"}, DefaultsOptional: []bool{true, false}}}}

	if _, err := cmd.Parse(context.Background(), nil); err != nil || cmd.Args[0].Value != 8080 {
		t.Fatalf("got %v, port %v; want the fallback 8080", err, cmd.Args[0].Value)
	}
}

func TestMkdirPartialFailureRemoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the long name fails differently on Windows")
	}

	dir := t.TempDir()
	cmd := &Command{Args: []*Arg{{Name: "out", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}, Validate: PathValidate}}}

	out := filepath.Join(dir, "x", strings.Repeat("n", 300), "c")
	if _, err := cmd.Parse(context.Background(), []string{"--out", out}); err == nil {
		t.Fatal("want an error for the long name")
	}

	if _, err := os.Stat(filepath.Join(dir, "x")); !os.IsNotExist(err) {
		t.Errorf("a parent created before the failure was left behind: %v", err)
	}
}

func TestPathEmptyRejected(t *testing.T) {
	for _, labels := range [][]string{{"not-exists", "mkdir"}, {"dir", "mkdir"}} {
		arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": labels}}
		if err := PathValidate(arg, ""); err == nil || !isUsageError(&ArgError{Arg: "out", Err: err}) {
			t.Errorf("%v: got %v, want a usage error for the empty path", labels, err)
		}
	}
}

func TestExecNotRunnableByUser(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs unix permissions and a user other than root")
	}

	// Only the group may run it; the owner, the current user, may not.
	path := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0610); err != nil {
		t.Fatal(err)
	}

	arg := &Arg{Name: "tool", Type: "string", Labels: map[string][]string{"path": {"exec"}}}
	if err := PathValidate(arg, path); err == nil {
		t.Error("a file the user cannot run passed the exec check")
	}
}

func TestMistypedSubcommandBeforeAnotherValue(t *testing.T) {
	cmd := &Command{
		Name:     "prog",
		Args:     []*Arg{{Name: "context", Type: "string", Positional: 1}},
		Commands: []*Command{{Name: "run"}},
	}

	_, err := cmd.Parse(context.Background(), []string{"rnu", "foo"})
	if !errors.Is(err, ErrMissingCommand) || !strings.Contains(err.Error(), `neither "rnu" nor "foo" is one`) {
		t.Fatalf("got %v, want a missing subcommand error naming rnu and foo", err)
	}
}

func TestStdinTakenBySameNamedArg(t *testing.T) {
	sub := &Command{Name: "sub", Args: []*Arg{{Name: "input", Type: "io.Reader", Positional: 1}}}
	root := &Command{Name: "prog", Args: []*Arg{{Name: "input", Type: "io.Reader"}}, Commands: []*Command{sub}}

	_, err := root.Parse(context.Background(), []string{"--input", "-", "sub", "-"})
	if err == nil || !strings.Contains(err.Error(), `already read by "input"`) {
		t.Fatalf("got %v, want the other arg named", err)
	}
}

func TestTwoStdinDefaultsNotUsage(t *testing.T) {
	cmd := &Command{Args: []*Arg{
		{Name: "in", Type: "io.Reader", Defaults: []string{"-"}},
		{Name: "ref", Type: "io.Reader", Defaults: []string{"-"}},
	}}

	_, err := cmd.Parse(context.Background(), nil)
	if err == nil || isUsageError(err) {
		t.Fatalf("got %v, want a non-usage error for two stdin defaults", err)
	}
}

func TestMkdirDirOnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.txt")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}

	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}}
	var pathErr *PathError
	if err := PathValidate(arg, path); !errors.As(err, &pathErr) || pathErr.Kind != ErrPathDir {
		t.Fatalf("got %v, want the not-a-directory error", err)
	}
}

func TestFileURIOpaque(t *testing.T) {
	arg := &Arg{Name: "in", Type: "io.Reader"}
	cmd := &Command{Args: []*Arg{arg}}
	if err := resolveNow(cmd, arg, "file:notes.txt"); err == nil || !strings.Contains(err.Error(), "file:///path") {
		t.Fatalf("got %v, want the form of a file URI", err)
	}
}

func TestOptionalBeforeRequiredUnbounded(t *testing.T) {
	cmd := &Command{Args: []*Arg{
		{Name: "opt", Type: "string", Positional: 1},
		{Name: "files", Type: "[]string", Positional: -1, Required: true},
	}}

	if _, err := cmd.Parse(context.Background(), []string{"a.txt"}); err == nil || !strings.Contains(err.Error(), "cannot come before") {
		t.Fatalf("got %v, want the tree rejected", err)
	}
}

func TestDefaultDollarEscape(t *testing.T) {
	t.Setenv("CLI_TEST_NAME", "x")
	cmd := &Command{Args: []*Arg{{Name: "s", Type: "string", Defaults: []string{"costs $$5 for $CLI_TEST_NAME, not $$HOME"}}}}

	if _, err := cmd.Parse(context.Background(), nil); err != nil || cmd.Args[0].Value != "costs $5 for x, not $HOME" {
		t.Fatalf("got %v, %q; want the literal dollars", err, cmd.Args[0].Value)
	}
}

func TestOptionalFixedCountExact(t *testing.T) {
	newCmd := func(defaults ...string) *Command {
		return &Command{Args: []*Arg{{Name: "pair", Type: "[]string", Positional: 2, Defaults: defaults}}}
	}

	if _, err := newCmd().Parse(context.Background(), []string{"a"}); err == nil || !isUsageError(err) {
		t.Errorf("one value: got %v, want a usage error", err)
	}

	if _, err := newCmd().Parse(context.Background(), nil); err != nil {
		t.Errorf("left out: got %v, want no error", err)
	}

	if _, err := newCmd("x").Parse(context.Background(), nil); err == nil {
		t.Error("a default of one item was accepted for two")
	}
}

func TestMkdirDirDanglingSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}

	path := filepath.Join(t.TempDir(), "out")
	if err := os.Symlink(filepath.Join(filepath.Dir(path), "missing"), path); err != nil {
		t.Fatal(err)
	}

	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}}
	var pathErr *PathError
	if err := PathValidate(arg, path); !errors.As(err, &pathErr) || pathErr.Kind != ErrPathDir {
		t.Fatalf("got %v, want the not-a-directory error", err)
	}
}

func TestMkdirTrailingSeparatorRecordedOnce(t *testing.T) {
	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"dir", "mkdir"}}}
	out := filepath.Join(t.TempDir(), "a", "out") + string(filepath.Separator)
	if err := PathValidate(arg, out); err != nil {
		t.Fatal(err)
	}

	if len(arg.created) != 2 {
		t.Errorf("created %v, want each of the two directories once", arg.created)
	}
}

func TestProgramNameEmptyArg0(t *testing.T) {
	defer func(args []string) { os.Args = args }(os.Args)
	os.Args = []string{""}

	if name := programName(&Command{}); name == "" || name == "." {
		t.Errorf("got %q, want the name of the executable", name)
	}
}

func TestHelpAfterMistypedSubcommand(t *testing.T) {
	cmd := &Command{Name: "prog", Commands: []*Command{{Name: "image"}}}

	if _, err := cmd.Parse(context.Background(), []string{"imgae", "--help"}); !errors.Is(err, ErrHelp) {
		t.Errorf("got %v, want the help", err)
	}

	if _, err := cmd.Parse(context.Background(), []string{"imgae", "--", "--help"}); !errors.Is(err, ErrUnexpectedArg) {
		t.Errorf("after --: got %v, want an unexpected argument", err)
	}
}

func TestHelpAheadSkipsFlagValues(t *testing.T) {
	cmd := &Command{Name: "prog", Args: []*Arg{{Name: "message", Type: "string"}}, Commands: []*Command{{Name: "status"}}}

	if _, err := cmd.Parse(context.Background(), []string{"statsu", "--message", "-h"}); errors.Is(err, ErrHelp) || err == nil {
		t.Errorf("got %v, want the mistyped subcommand reported", err)
	}
}

func TestHelpAheadStopsAtMissingValue(t *testing.T) {
	cmd := &Command{Name: "prog", Args: []*Arg{{Name: "output", Type: "string"}}, Commands: []*Command{{Name: "status"}}}

	if _, err := cmd.Parse(context.Background(), []string{"statsu", "--output", "--", "-h"}); errors.Is(err, ErrHelp) || err == nil {
		t.Errorf("got %v, want an error, not the help", err)
	}
}

func TestLookupErrTypedNeedsOK(t *testing.T) {
	fetchErr := errors.New("fetch failed")
	for name, lookup := range map[string]func(context.Context, *Arg, string) (string, bool, error){
		"not ok": func(context.Context, *Arg, string) (string, bool, error) { return "", false, ErrTyped },
		"joined": func(context.Context, *Arg, string) (string, bool, error) {
			return "x", true, errors.Join(ErrTyped, fetchErr)
		},
	} {
		cmd := &Command{Name: "prog", Lookup: lookup, Args: []*Arg{{Name: "name", Type: "string"}}}
		if _, err := cmd.Parse(context.Background(), []string{"--name", "v"}); err == nil {
			t.Errorf("%s: got no error, want the Lookup's error", name)
		}
	}
}

func TestHelpAheadStopsAtFlagForValue(t *testing.T) {
	Version = "1.0"
	defer func() { Version = "" }()

	cmd := &Command{Name: "prog", Args: []*Arg{{Name: "output", Type: "string"}, {Name: "verbose", Type: "bool"}}, Commands: []*Command{{Name: "status"}}}

	if _, err := cmd.Parse(context.Background(), []string{"typo", "--output", "--verbose", "--version"}); errors.Is(err, ErrVersion) || err == nil {
		t.Errorf("got %v, want an error, not the version", err)
	}
}

func TestRequiredUnboundedBeforeOptional(t *testing.T) {
	for _, test := range []struct {
		args       []string
		files, out string
	}{
		{[]string{"a"}, "[a]", ""},
		{[]string{"a", "b"}, "[a]", "b"},
		{[]string{"a", "b", "c"}, "[a b]", "c"},
	} {
		files := &Arg{Name: "files", Type: "[]string", Positional: -1, Required: true}
		out := &Arg{Name: "out", Type: "string", Positional: 1}
		cmd := &Command{Name: "prog", Args: []*Arg{files, out}}

		if _, err := cmd.Parse(context.Background(), test.args); err != nil {
			t.Errorf("%v: %v", test.args, err)
			continue
		}

		gotOut := ""
		if out.Value != nil {
			gotOut = out.Value.(string)
		}
		if got := fmt.Sprint(files.Value); got != test.files || gotOut != test.out {
			t.Errorf("%v: got files %s and out %q, want %s and %q", test.args, got, gotOut, test.files, test.out)
		}
	}
}

func TestHelpAheadStopsAtErrors(t *testing.T) {
	cmd := &Command{Name: "prog", Commands: []*Command{{Name: "status"}}}

	for _, args := range [][]string{{"bogus", "--unknwn", "-h"}, {"bogus", "--help=1"}} {
		if _, err := cmd.Parse(context.Background(), args); errors.Is(err, ErrHelp) || err == nil {
			t.Errorf("%v: got %v, want an error, not the help", args, err)
		}
	}
}

func TestRunVersionUnset(t *testing.T) {
	var b strings.Builder
	if err := RunVersion(WithStdout(context.Background(), &b)); err != nil {
		t.Fatal(err)
	}

	if line, _, _ := strings.Cut(b.String(), "\n"); line != "(devel)" {
		t.Errorf("got first line %q, want (devel)", line)
	}
}

func TestHelpAheadAgreesWithParseFlag(t *testing.T) {
	cmd := &Command{Name: "prog", Args: []*Arg{
		{Name: "host", Aliases: []string{"h"}, Type: "string"},
		{Name: "verbose", Type: "bool"},
	}, Commands: []*Command{{Name: "status"}}}

	for _, args := range [][]string{{"stauts", "--h", "example.com"}, {"stauts", "--no-verbose=1", "--help"}} {
		if _, err := cmd.Parse(context.Background(), args); errors.Is(err, ErrHelp) || err == nil {
			t.Errorf("%v: got %v, want an error, not the help", args, err)
		}
	}

	if cmd.Args[0].set || cmd.Args[1].set {
		t.Error("args left set after a failed parse")
	}
}

func TestPathExtensionIgnoresCase(t *testing.T) {
	arg := &Arg{Name: "photo", Type: "string", Labels: map[string][]string{"path": {".jpg"}}}
	if err := PathValidate(arg, "IMG_0001.JPG"); err != nil {
		t.Errorf("got %v, want .JPG accepted for .jpg", err)
	}
}

func TestInvalidMkdirModeIsAnError(t *testing.T) {
	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir:9x"}}}
	if err := PathValidate(arg, filepath.Join(t.TempDir(), "x")); err == nil || !strings.Contains(err.Error(), "invalid mkdir mode") {
		t.Errorf("got %v, want the invalid mode reported", err)
	}
}

func TestOptionalUnboundedBeforeOptionalFixed(t *testing.T) {
	for _, test := range []struct {
		args        []string
		files, pair string
	}{
		{[]string{"a"}, "[a]", "<nil>"},
		{[]string{"a", "b"}, "<nil>", "[a b]"},
		{[]string{"a", "b", "c"}, "[a]", "[b c]"},
	} {
		files := &Arg{Name: "files", Type: "[]string", Positional: -1}
		pair := &Arg{Name: "pair", Type: "[]string", Positional: 2}
		cmd := &Command{Name: "prog", Args: []*Arg{files, pair}}

		if _, err := cmd.Parse(context.Background(), test.args); err != nil {
			t.Errorf("%v: %v", test.args, err)
			continue
		}

		if gotFiles, gotPair := fmt.Sprint(files.Value), fmt.Sprint(pair.Value); gotFiles != test.files || gotPair != test.pair {
			t.Errorf("%v: got files %s and pair %s, want %s and %s", test.args, gotFiles, gotPair, test.files, test.pair)
		}
	}
}

func TestReaderInvalidPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	paths := []string{dir}
	if runtime.GOOS != "windows" {
		paths = append(paths, filepath.Join(file, "x"))
	}

	for _, path := range paths {
		cmd := &Command{Name: "prog", Args: []*Arg{{Name: "input", Type: "io.Reader"}}}
		_, err := cmd.Parse(context.Background(), []string{"--input", path})
		if err == nil || !isUsageError(err) {
			t.Errorf("%s: got %v, want a usage error", path, err)
		}
	}
}

func TestHelpAfterSubcommandWithPartialPositional(t *testing.T) {
	cmd := &Command{Name: "app", Args: []*Arg{{Name: "pair", Type: "[]string", Positional: 2}}, Commands: []*Command{{Name: "sub"}}}

	list, err := cmd.Parse(context.Background(), []string{"x", "sub", "-h"})
	if !errors.Is(err, ErrHelp) || len(list) != 2 {
		t.Errorf("got %v with %d commands, want the help of sub", err, len(list))
	}
}

func TestNoNegationOfShortAlias(t *testing.T) {
	cmd := &Command{Name: "prog", Args: []*Arg{{Name: "verbose", Aliases: []string{"v", "loud"}, Type: "bool"}}}

	if _, err := cmd.Parse(context.Background(), []string{"--no-v"}); !errors.Is(err, ErrUnknownFlag) {
		t.Errorf("--no-v: got %v, want an unknown flag", err)
	}

	for _, flag := range []string{"--no-verbose", "--no-loud"} {
		if _, err := cmd.Parse(context.Background(), []string{flag}); err != nil {
			t.Errorf("%s: %v", flag, err)
		}
	}
}

func TestDeferredPositionalErrorStands(t *testing.T) {
	Version = "1.0"
	defer func() { Version = "" }()

	deep := &Command{Name: "deep", Args: []*Arg{{Name: "version", Type: "bool"}}}
	cmd := &Command{Name: "prog", Args: []*Arg{{Name: "pair", Type: "[]string", Positional: 2}}, Commands: []*Command{{Name: "sub", Commands: []*Command{deep}}}}

	if _, err := cmd.Parse(context.Background(), []string{"a", "sub", "deep", "--version"}); err == nil || errors.Is(err, ErrVersion) {
		t.Errorf("got %v, want the positional error", err)
	}
}

func TestSliceDefaultWrongCountIsInvalidDefault(t *testing.T) {
	t.Setenv("PAIR", "a")
	cmd := &Command{Name: "prog", Args: []*Arg{{Name: "pair", Type: "[]string", Positional: 2, Required: true, Defaults: []string{"$PAIR"}}}}

	_, err := cmd.Parse(context.Background(), nil)
	if err == nil || isUsageError(err) {
		t.Errorf("got %v, want an invalid default, not a usage error", err)
	}
}

func TestPathExtensionWithSeveralDots(t *testing.T) {
	arg := &Arg{Name: "archive", Type: "string", Labels: map[string][]string{"path": {".tar.gz"}}}
	if err := PathValidate(arg, "backup.TAR.GZ"); err != nil {
		t.Errorf("got %v, want backup.TAR.GZ accepted for .tar.gz", err)
	}

	if err := PathValidate(arg, "backup.gz"); err == nil {
		t.Error("got backup.gz accepted for .tar.gz")
	}
}

func TestHelpAheadLeavesArgsUnset(t *testing.T) {
	tag := &Arg{Name: "tag", Type: "[]string"}
	chain := []*Command{{Name: "app", Args: []*Arg{tag}}}

	if err := helpAhead(chain, []string{"--tag", "b", "-h"}); err != ErrHelp {
		t.Fatalf("got %v, want the help", err)
	}
	if tag.set {
		t.Error("helpAhead left --tag set")
	}
}

func TestAtFileDirectoryIsUsageError(t *testing.T) {
	cmd := &Command{Name: "prog", Args: []*Arg{{Name: "body", Type: "string", AtFile: true}}}
	_, err := cmd.Parse(context.Background(), []string{"--body", "@" + t.TempDir()})
	if err == nil || !isUsageError(err) {
		t.Errorf("got %v, want a usage error", err)
	}
}

func TestShortAliasNegationNoConflict(t *testing.T) {
	cmd := &Command{Name: "prog", Args: []*Arg{
		{Name: "verbose", Aliases: []string{"v"}, Type: "bool"},
		{Name: "no-v", Type: "string"},
	}}

	if _, err := cmd.Parse(context.Background(), []string{"--no-v", "x"}); err != nil {
		t.Fatal(err)
	}
	if got := cmd.Args[1].Value; got != "x" {
		t.Errorf("got %v, want x", got)
	}
}

func TestFetchedValueNotShown(t *testing.T) {
	lookup := func(context.Context, *Arg, string) (string, bool, error) { return "hunter2", true, nil }
	cmd := &Command{Name: "prog", Lookup: lookup, Args: []*Arg{{Name: "port", Type: "int"}}}

	_, err := cmd.Parse(context.Background(), []string{"--port", "@secret"})
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v, want an error that does not show the value", err)
	}
}

func TestMkdirRecordsDirectoryBeforeDotDot(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	arg := &Arg{Name: "out", Type: "string", Labels: map[string][]string{"path": {"mkdir"}}}
	// Not filepath.Join, which would clean new/.. away.
	sep := string(filepath.Separator)
	if err := PathValidate(arg, dir+sep+strings.Join([]string{"new", "..", "out", "f.txt"}, sep)); err != nil {
		t.Fatal(err)
	}

	want := []string{filepath.Join(dir, "new"), filepath.Join(dir, "out")}
	if !slices.Equal(arg.created, want) {
		t.Errorf("created %v, want %v", arg.created, want)
	}
}

func TestFetchedShortValueShown(t *testing.T) {
	lookup := func(context.Context, *Arg, string) (string, bool, error) { return "e", true, nil }
	cmd := &Command{Name: "prog", Lookup: lookup, Args: []*Arg{{Name: "mode", Type: "string", Choices: []string{"fast", "slow"}, Validate: EnumValidate}}}

	_, err := cmd.Parse(context.Background(), []string{"--mode", "@x"})
	if err == nil || !strings.Contains(err.Error(), "fast") {
		t.Errorf("got %v, want the choices shown", err)
	}
}

func TestRawDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix paths")
	}

	for path, want := range map[string]string{
		"f":            "",
		"/f":           "/",
		"//f":          "//",
		"a/f":          "a",
		"new/../out/f": "new/../out",
		"a//f":         "a/",
		"/a/b/":        "/a/b",
	} {
		if got := rawDir(path); got != want {
			t.Errorf("rawDir(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestFetchedValueNotShownUnquoted(t *testing.T) {
	lookup := func(context.Context, *Arg, string) (string, bool, error) { return "hunter2-token", true, nil }
	cmd := &Command{Name: "prog", Lookup: lookup, Args: []*Arg{{Name: "mac", Type: "net.HardwareAddr"}}}

	_, err := cmd.Parse(context.Background(), []string{"--mac", "@secret"})
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v, want an error that does not show the value", err)
	}
}

func TestRest(t *testing.T) {
	run := func() *Command {
		return &Command{Path: "/", Args: []*Arg{
			{Name: "image", Type: "string", Positional: 1, Required: true},
			{Name: "command", Type: "[]string", Positional: -1, Rest: true},
			{Name: "rm", Type: "bool"},
			{Name: "name", Type: "string"},
		}}
	}
	for _, test := range []struct {
		name    string
		args    []string
		command []string
		rm      bool
		image   string
		err     string
	}{
		{"flags before", []string{"--rm", "--name", "x", "alpine", "sh"}, []string{"sh"}, true, "alpine", ""},
		{"flags after are the command's", []string{"alpine", "sh", "-c", "--rm", "--name", "-h", "--"}, []string{"sh", "-c", "--rm", "--name", "-h", "--"}, false, "alpine", ""},
		{"flags before its first value are the command's", []string{"alpine", "--rm", "sh", "--rm"}, []string{"sh", "--rm"}, true, "alpine", ""},
		{"-- still works", []string{"alpine", "--", "--rm"}, []string{"--rm"}, false, "alpine", ""},
		{"none", []string{"alpine"}, nil, false, "alpine", ""},
		{"help before", []string{"-h", "alpine", "sh"}, nil, false, "", "help"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cmd := run()
			_, err := cmd.Parse(context.Background(), test.args)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("got %v, want %s", err, test.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			command, _ := cmd.Get("command").Value.([]string)
			if !slices.Equal(command, test.command) || (cmd.Get("rm").Value == true) != test.rm || cmd.Get("image").Value != test.image {
				t.Errorf("got image=%v command=%q rm=%v", cmd.Get("image").Value, command, cmd.Get("rm").Value)
			}
		})
	}

	// A Rest positional alone: the flags before its first value are the command's, those after it its values.
	cmd := &Command{Path: "/", Args: []*Arg{{Name: "command", Type: "[]string", Positional: -1, Rest: true}, {Name: "v", Type: "bool"}}}
	if _, err := cmd.Parse(context.Background(), []string{"-v", "ls", "-v"}); err != nil || cmd.Get("v").Value != true || !slices.Equal(cmd.Get("command").Value.([]string), []string{"ls", "-v"}) {
		t.Errorf("got %v, v=%v command=%v", err, cmd.Get("v").Value, cmd.Get("command").Value)
	}

	bad := &Command{Path: "/", Args: []*Arg{{Name: "word", Type: "string", Positional: 1, Rest: true}}}
	if _, err := bad.Parse(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "only a positional argument that takes all remaining values") {
		t.Fatalf("got %v, want an error", err)
	}
}
