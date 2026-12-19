package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"text/template"
	"unicode"
	"unicode/utf8"
)

// Renderer formats help and usage text for a command path.
type Renderer func(cmds []*Command) string

// DefaultTemplate renders help output when no command in the current path
// overrides Template.
//
// The template receives the command path (Commands), the current command (Command), its
// positional arguments and options (Current), the options of every command in the path,
// current first (Sections), its subcommands (Subcommands), the usage line (Usage), and the
// width of the label column (Width).
var DefaultTemplate = `{{define "argDetail"}}{{if .Help}}{{.Help}}{{if .Type}} {{end}}{{end}}{{if .Type}}({{.Type}}{{if .Required}}, required{{end}}{{if .Defaults}}, default: {{range $i, $default := .Defaults}}{{if $i}} | {{end}}{{$default}}{{end}}{{end}}{{if .Choices}}, choices: {{range $i, $choice := .Choices}}{{if $i}}, {{end}}{{$choice}}{{end}}{{end}}{{if .Labels}}, labels: {{range $i, $label := .Labels}}{{if $i}}, {{end}}{{$label}}{{end}}{{end}}){{end}}{{end}}{{.Usage}}{{if .Command.Help}}

{{.Command.Help}}{{end}}{{if .Current.Positionals}}

Arguments:
{{range $i, $arg := .Current.Positionals}}{{if $i}}{{"\n"}}{{end}}  {{printf "%-*s" $.Width .Label}}  {{template "argDetail" .}}{{end}}{{end}}{{range .Sections}}{{if .Options}}

{{if .Current}}Options{{else if .Global}}Options (global){{else}}Options (from {{.Command.Name}}){{end}}:
{{range $i, $arg := .Options}}{{if $i}}{{"\n"}}{{end}}  {{printf "%-*s" $.Width .Label}}  {{template "argDetail" .}}{{end}}{{end}}{{end}}{{if .Subcommands}}

Subcommands:
{{range $i, $cmd := .Subcommands}}{{if $i}}{{"\n"}}{{end}}  {{printf "%-*s" $.Width $cmd.Label}}  {{$cmd.Help}}{{end}}{{end}}
`

// DefaultRenderer renders help output when no command in the current path
// overrides Renderer.
var DefaultRenderer Renderer = TemplateHelp

// helpWidthLimit caps the label column; longer labels overflow it.
const helpWidthLimit = 28

// Help formats help and usage text for the provided command path.
func Help(cmds []*Command) string {
	handler := DefaultRenderer
	for i := len(cmds) - 1; i >= 0; i-- {
		if cmds[i].Renderer != nil {
			handler = cmds[i].Renderer
			break
		}
	}

	if handler == nil {
		return ""
	}

	return handler(cmds)
}

// Summary returns the first sentence of the first paragraph of help, on one line.
func Summary(help string) string {
	paragraph, _, _ := strings.Cut(strings.TrimSpace(help), "\n\n")
	line := strings.Join(strings.Fields(paragraph), " ")

	// A sentence ends at ". " followed by an uppercase letter or a digit, so that
	// abbreviations such as "e.g. images" do not end it.
	for i := 0; ; {
		j := strings.Index(line[i:], ". ")
		if j < 0 {
			return line
		}

		end := i + j + 1
		if r, _ := utf8.DecodeRuneInString(line[end+1:]); (unicode.IsUpper(r) || unicode.IsDigit(r)) && !initialism(line[:end]) && !abbreviation(line[:end]) {
			return line[:end]
		}

		i = end
	}
}

// abbreviations are words whose period does not end a sentence, lowercased.
// etc. and no. are not among them, as they often end a sentence.
var abbreviations = []string{"approx", "cf", "dr", "inc", "jr", "ltd", "mr", "mrs", "ms", "prof", "sr", "st", "vs"}

// abbreviation reports whether s ends with a common abbreviation, such as "vs." or "Dr.".
func abbreviation(s string) bool {
	word := strings.TrimSuffix(s[strings.LastIndexAny(s, " (")+1:], ".")
	return slices.Contains(abbreviations, strings.ToLower(word))
}

// initialism reports whether s ends with dotted single letters, such as "U.S." or "e.g.",
// or with an initial, such as "J.", whose period does not end a sentence.
func initialism(s string) bool {
	word := []rune(s[strings.LastIndexAny(s, " (")+1:])

	// A single capital, as in "J. Smith", is an initial. Known limitation, kept on
	// purpose: a sentence that ends with one, as in "Sync to bucket B. Then prune.", runs
	// on into the next; the words alone cannot tell the two apart.
	if len(word) == 2 && unicode.IsUpper(word[0]) && word[1] == '.' {
		return true
	}

	if len(word) < 4 {
		return false
	}

	for i, r := range word {
		if i%2 == 0 && !unicode.IsLetter(r) || i%2 == 1 && r != '.' {
			return false
		}
	}

	return len(word)%2 == 0
}

// programName returns the name shown for the root command.
func programName(cmd *Command) string {
	if cmd.Name != "" {
		return cmd.Name
	}

	// Some launchers leave argv[0] empty; the path of the executable names the program then.
	arg0 := ""
	if len(os.Args) != 0 {
		arg0 = os.Args[0]
	}
	if arg0 == "" {
		if exe, err := os.Executable(); err == nil {
			arg0 = exe
		}
	}

	if arg0 != "" {
		name := filepath.Base(arg0)
		if ext := filepath.Ext(name); runtime.GOOS == "windows" && strings.EqualFold(ext, ".exe") {
			name = strings.TrimSuffix(name, ext)
		}
		return name
	}

	return ""
}

// TemplateHelp formats help and usage text with Go's text/template package.
func TemplateHelp(cmds []*Command) string {
	if len(cmds) == 0 {
		return ""
	}

	type helpArg struct {
		Arg      *Arg
		Name     string
		Label    string
		Aliases  []string
		Type     string
		Help     string
		Defaults []string
		Choices  []string
		Labels   []string
		Required bool
		Option   bool
	}

	type helpSection struct {
		Command     *Command
		Current     bool
		Global      bool
		Args        []helpArg
		Positionals []helpArg
		Options     []helpArg
	}

	type helpCommand struct {
		Command *Command
		Name    string
		Label   string
		Help    string
	}

	type helpData struct {
		Commands    []*Command
		Command     *Command
		Current     helpSection
		Sections    []helpSection
		Subcommands []helpCommand
		Usage       string
		Width       int
	}

	width := 0
	measure := func(label string) {
		if n := utf8.RuneCountInString(label); n > width && n <= helpWidthLimit {
			width = n
		}
	}

	sectionFor := func(cmd *Command, current, global bool) helpSection {
		section := helpSection{Command: cmd, Current: current, Global: global}

		for _, arg := range cmd.Args {
			labels := []string{}
			if len(arg.Labels) != 0 {
				keys := make([]string, 0, len(arg.Labels))
				for key := range arg.Labels {
					keys = append(keys, key)
				}
				slices.Sort(keys)

				for _, key := range keys {
					for _, value := range arg.Labels[key] {
						labels = append(labels, key+"="+value)
					}
				}
			}

			item := helpArg{
				Arg:      arg,
				Name:     arg.Name,
				Aliases:  arg.Aliases,
				Type:     arg.Type,
				Help:     strings.Join(strings.Fields(arg.Help), " "),
				Defaults: arg.Defaults,
				Choices:  arg.Choices,
				Labels:   labels,
				Required: arg.Required,
			}

			if arg.Positional != 0 {
				item.Label = positionalLabel(arg)
				section.Positionals = append(section.Positionals, item)
			} else {
				item.Option = true
				item.Label = optionLabel(arg, nil)

				if arg.Type == "bool" {
					item.Name = "[no-]" + arg.Name
				}

				section.Options = append(section.Options, item)
			}
		}

		section.Args = append(section.Args, section.Positionals...)
		section.Args = append(section.Args, section.Options...)
		return section
	}

	last := cmds[len(cmds)-1]

	// Sections list the current command and its ancestors, whose options are inherited.
	sections := []helpSection{}
	for i := len(cmds) - 1; i >= 0; i-- {
		section := sectionFor(cmds[i], i == len(cmds)-1, i == 0 && i != len(cmds)-1)

		if !section.Current {
			// An option of an ancestor whose names a nearer command all redefines cannot be
			// set here.
			nearer := map[string]bool{}
			for _, near := range cmds[i+1:] {
				for _, other := range near.Args {
					if other.Positional == 0 {
						nearer[other.Name] = true
						for _, alias := range other.Aliases {
							nearer[alias] = true
						}
					}
				}
			}

			shadowed := func(arg *Arg) bool {
				if !nearer[arg.Name] {
					return false
				}
				for _, alias := range arg.Aliases {
					if !nearer[alias] {
						return false
					}
				}
				return true
			}

			section.Options = slices.DeleteFunc(section.Options, func(item helpArg) bool { return shadowed(item.Arg) })

			// The label of an option some of whose names a nearer command redefines shows the
			// names left to it.
			for j, item := range section.Options {
				section.Options[j].Label = optionLabel(item.Arg, nearer)
			}
			section.Positionals = nil
			section.Args = section.Options
		}

		for _, arg := range section.Args {
			measure(arg.Label)
		}

		sections = append(sections, section)
	}

	// --version is listed with the options of the root wherever Parse accepts it, except at
	// the root when the built-in version subcommand is listed instead.
	own := cmds[0].command("version") != nil
	builtin := cmds[0].versionCommand() != nil
	if _, flag := lookup(cmds, "version"); Version != "" && flag == nil && !own && (!builtin || len(cmds) > 1 && !cmds[len(cmds)-1].version) {
		item := helpArg{
			Arg:    &Arg{Name: "version", Type: "bool", Help: "Show version information."},
			Name:   "version",
			Label:  "--version",
			Type:   "", // it takes no value, so it is not shown as a bool
			Help:   "Show version information.",
			Option: true,
		}

		measure(item.Label)
		root := &sections[len(sections)-1]
		root.Options = append(root.Options, item)
		root.Args = root.Options
		if root.Current {
			root.Args = slices.Concat(root.Positionals, root.Options)
		}
	}

	subcommands := []helpCommand{}
	listed := last.Commands
	if v := last.versionCommand(); len(cmds) == 1 && v != nil {
		listed = append(slices.Clip(listed), v)
	}

	for _, cmd := range listed {
		item := helpCommand{
			Command: cmd,
			Name:    cmd.Name,
			Label:   strings.Join(append([]string{cmd.Name}, cmd.Aliases...), ", "),
			Help:    Summary(cmd.Help),
		}

		measure(item.Label)
		subcommands = append(subcommands, item)
	}

	text := DefaultTemplate
	for i := len(cmds) - 1; i >= 0; i-- {
		if cmds[i].Template != "" {
			text = cmds[i].Template
			break
		}
	}

	options := false
	for _, section := range sections {
		options = options || len(section.Options) != 0
	}

	// The positionals of each command come after its name, where they are given.
	usage := &strings.Builder{}
	fmt.Fprint(usage, "Usage: ", programName(cmds[0]))
	for i, cmd := range cmds {
		if i != 0 {
			fmt.Fprint(usage, " ", cmd.Name)
		}

		if i == len(cmds)-1 && options {
			fmt.Fprint(usage, " [options]")
		}

		for _, arg := range cmd.Args {
			if arg.Positional != 0 {
				fmt.Fprintf(usage, " %s", positionalLabel(arg))
			}
		}
	}

	if len(last.Commands) != 0 {
		fmt.Fprint(usage, " <command>")
	}

	w := &strings.Builder{}
	tmpl, err := template.New("help").Parse(text)
	if err != nil {
		panic(fmt.Sprintf("invalid help template: %v", err))
	}

	if err := tmpl.Execute(w, helpData{
		Commands:    cmds,
		Command:     last,
		Current:     sections[0],
		Sections:    sections,
		Subcommands: subcommands,
		Usage:       usage.String(),
		Width:       width,
	}); err != nil {
		panic(fmt.Sprintf("invalid help template: %v", err))
	}

	return w.String()
}

// positionalLabel renders a positional argument as <name>, with [] when it is optional
// and ... when it takes several values.
func positionalLabel(arg *Arg) string {
	label := "<" + arg.Name + ">"

	if arg.Positional != 1 {
		label += "..."
	}

	if !arg.Required {
		label = "[" + label + "]"
	}

	return label
}

// optionLabel renders a flag with its aliases, such as "-v, --[no-]verbose".
func optionLabel(arg *Arg, hidden map[string]bool) string {
	names := []string{}
	short := len([]rune(arg.Name)) == 1

	// A single-letter name is shown in its short form, like a single-letter alias, and a
	// bool's negation in its long form.
	if short && !hidden[arg.Name] {
		names = append(names, "-"+arg.Name)
	}

	for _, alias := range arg.Aliases {
		if len([]rune(alias)) == 1 && !hidden[alias] {
			names = append(names, "-"+alias)
		}
	}

	if !hidden[arg.Name] {
		switch {
		case short && arg.Type == "bool":
			names = append(names, "--no-"+arg.Name)
		case short:
		case arg.Type == "bool":
			names = append(names, "--[no-]"+arg.Name)
		default:
			names = append(names, "--"+arg.Name)
		}
	}

	for _, alias := range arg.Aliases {
		if len([]rune(alias)) != 1 && !hidden[alias] {
			// Parse negates a long alias of a bool too.
			if arg.Type == "bool" {
				names = append(names, "--[no-]"+alias)
			} else {
				names = append(names, "--"+alias)
			}
		}
	}

	return strings.Join(names, ", ")
}
