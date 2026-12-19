package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrHelp is returned by Parse when help was requested; Main prints the help.
	ErrHelp = errors.New("help")

	// ErrVersion is returned by Parse when version information was requested with
	// --version or the built-in version subcommand; Main prints it.
	ErrVersion = errors.New("version")

	ErrMissingRequired = errors.New("missing required argument")
	ErrUnknownFlag     = errors.New("unknown flag")
	ErrMissingValue    = errors.New("missing flag value")
	ErrUnexpectedArg   = errors.New("unexpected argument")

	// ErrTyped is returned by a Command's Lookup, with the value, when the value stands for
	// what the user typed rather than something fetched, such as an escaped literal: it is
	// then converted and validated as typed, and an invalid one is a usage error. It counts
	// only returned alone, not wrapped or joined, and with ok true; otherwise it is an error
	// like any other.
	ErrTyped = errors.New("typed value")

	// ErrMissingCommand is returned by Parse when the command line ends at a command that
	// has subcommands; Main prints the help to stderr and exits with status 2.
	ErrMissingCommand = errors.New("missing command")

	ErrPathAbs        = errors.New("path must be absolute")
	ErrPathRel        = errors.New("path must be relative")
	ErrPathClean      = errors.New("path must not escape its root")
	ErrPathGlob       = errors.New("path must be a valid glob")
	ErrPathExt        = errors.New("path must use an allowed extension")
	ErrPathExists     = errors.New("path must exist")
	ErrPathDir        = errors.New("path must be a directory")
	ErrPathFile       = errors.New("path must be a file")
	ErrPathEmpty      = errors.New("path must be an empty directory")
	ErrPathExecutable = errors.New("path must be executable")
	ErrPathNotExists  = errors.New("path must not exist")
	ErrPathSymlink    = errors.New("path must be a symlink")
)

// ParseError reports why parsing failed and, when available, which input caused it.
type ParseError struct {
	Kind  error
	Name  string
	Value string

	other string // for ErrMissingCommand, a second value that may be the subcommand
}

func (err *ParseError) Error() string {
	switch err.Kind {
	case ErrMissingRequired:
		return fmt.Sprintf("missing required argument %q", err.Name)
	case ErrUnknownFlag:
		return fmt.Sprintf("unknown flag %q", err.Name)
	case ErrMissingValue:
		return fmt.Sprintf("missing value for flag %q", err.Name)
	case ErrUnexpectedArg:
		return fmt.Sprintf("unexpected argument %q", err.Value)
	case ErrMissingCommand:
		msg := "missing subcommand"
		if err.Name != "" {
			msg = fmt.Sprintf("missing subcommand for %q", err.Name)
		}
		switch {
		case err.other != "":
			msg += fmt.Sprintf(" (neither %q nor %q is one)", err.Value, err.other)
		case err.Value != "":
			msg += fmt.Sprintf(" (%q is not one)", err.Value)
		}
		return msg
	default:
		return "parse error"
	}
}

func (err *ParseError) Unwrap() error {
	return err.Kind
}

// ArgError reports that a specific argument value could not be parsed or validated.
type ArgError struct {
	Arg   string
	Value string
	Err   error
}

func (err *ArgError) Error() string {
	return fmt.Sprintf("invalid value for argument %q: %v", err.Arg, err.Err)
}

func (err *ArgError) Unwrap() error {
	return err.Err
}

// defaultError marks an error in a default value, which the user did not type, so that
// Main does not report it as a usage error.
type defaultError struct {
	err error
}

func (err *defaultError) Error() string {
	return "default: " + err.err.Error()
}

func (err *defaultError) Unwrap() error {
	return err.err
}

// fetchedError marks an error in a value read from a file, a URL or Lookup rather than
// typed, so that Main does not report it as a usage error.
type fetchedError struct {
	err   error
	value string // what was read, which may be a secret
}

func (err *fetchedError) Error() string {
	msg := err.err.Error()
	// Where the message shows the value, quoted as strconv and fmt's %q do, or as is, as
	// net's parse errors do; but a value too short to be a secret, which may well appear
	// in the message's own words, only quoted.
	if err.value != "" && (strings.Contains(msg, strconv.Quote(err.value)) || len(err.value) >= 4 && strings.Contains(msg, err.value)) {
		return "the value read is invalid, and not shown as it may be secret"
	}
	return msg
}

func (err *fetchedError) Unwrap() error {
	return err.err
}

// InvalidValue marks err, returned by a Lookup or Open hook, as invalid input such as a
// malformed reference, rather than a failure to read the value, so that Main reports it as
// a usage error. The error message is unchanged.
func InvalidValue(err error) error {
	if err == nil {
		return nil
	}

	return &invalidValueError{err}
}

type invalidValueError struct {
	err error
}

func (err *invalidValueError) Error() string {
	return err.err.Error()
}

func (err *invalidValueError) Unwrap() error {
	return err.err
}

// resolveError marks the error of an ArgError as coming from reading or looking up the
// value, such as a missing file, an HTTP error or an expired AWS token. It is a usage error
// only if it wraps an InvalidValue error.
type resolveError struct {
	err error
}

func (err *resolveError) Error() string {
	return err.err.Error()
}

func (err *resolveError) Unwrap() error {
	return err.err
}

// PathError reports that a path argument violates one of its configured path constraints.
type PathError struct {
	Kind  error
	Arg   string
	Path  string
	Exts  []string
	Label string
	Err   error
}

func (err *PathError) Error() string {
	switch err.Kind {
	case ErrPathAbs:
		return fmt.Sprintf("%q must reference an absolute path", err.Arg)
	case ErrPathRel:
		return fmt.Sprintf("%q must reference a relative path", err.Arg)
	case ErrPathClean:
		return fmt.Sprintf("%q must not backtrack outside its root", err.Arg)
	case ErrPathGlob:
		return fmt.Sprintf("%q must be a valid glob pattern: %v", err.Arg, err.Err)
	case ErrPathExt:
		return fmt.Sprintf("%q must use one of these extensions: %v", err.Arg, err.Exts)
	case ErrPathExists:
		return fmt.Sprintf("%q must reference an existing path", err.Arg)
	case ErrPathDir:
		return fmt.Sprintf("%q must reference a directory", err.Arg)
	case ErrPathFile:
		return fmt.Sprintf("%q must reference a file", err.Arg)
	case ErrPathEmpty:
		return fmt.Sprintf("%q must reference an empty directory", err.Arg)
	case ErrPathExecutable:
		return fmt.Sprintf("%q must reference an executable path", err.Arg)
	case ErrPathNotExists:
		return fmt.Sprintf("%q must not reference an existing path", err.Arg)
	case ErrPathSymlink:
		return fmt.Sprintf("%q must reference a symlink", err.Arg)
	default:
		return fmt.Sprintf("%q failed path validation", err.Arg)
	}
}

func (err *PathError) Unwrap() []error {
	if err.Err == nil {
		return []error{err.Kind}
	}

	return []error{err.Kind, err.Err}
}
