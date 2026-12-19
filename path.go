package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// PathValidate validates a path argument according to its configured path labels. A
// *PathError reports invalid input; other errors, such as a failed mkdir or a permission
// error, are failures to check the path and are not usage errors.
func PathValidate(arg *Arg, path string) error {
	err := pathValidate(arg, path)

	var pathErr *PathError
	if err != nil && !errors.As(err, &pathErr) {
		// A path through a file, or too long a name, is invalid input, not a failure.
		if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ENAMETOOLONG) || invalidPathError(err) {
			return &resolveError{InvalidValue(err)}
		}

		return &resolveError{err}
	}

	return err
}

func pathValidate(arg *Arg, path string) error {
	labels := arg.Labels["path"]
	if len(labels) == 0 {
		return nil
	}

	// An empty path names no file: the checks below would pass it or fail on it oddly.
	if path == "" {
		return InvalidValue(errors.New("path must not be empty"))
	}

	exts := []string{}
	mode := os.FileMode(0755)
	mkdir := false

	for _, label := range labels {
		if label == "mkdir" {
			mkdir = true
			continue
		}

		if after, ok := strings.CutPrefix(label, "mkdir:"); ok {
			mkdir = true
			// cligen checks the mode, but a command tree may be written by hand. It is the
			// program's mistake, not a usage error.
			m, err := strconv.ParseUint(after, 8, 32)
			if err != nil {
				return errors.New(arg.Name + ": invalid mkdir mode " + strconv.Quote(after) + " in the path labels")
			}

			mode = os.FileMode(m)
			continue
		}

		switch label {
		case "abs":
			if !filepath.IsAbs(path) {
				return &PathError{Kind: ErrPathAbs, Arg: arg.Name, Path: path, Label: label}
			}
		case "rel":
			if filepath.IsAbs(path) {
				return &PathError{Kind: ErrPathRel, Arg: arg.Name, Path: path, Label: label}
			}
		case "clean":
			volume := filepath.VolumeName(path)

			rest := path[len(volume):]
			depth := 0
			limit := 0
			if filepath.IsAbs(path) {
				depth = 1
				limit = 1
			}

			start := 0
			for i := 0; i <= len(rest); i++ {
				if i != len(rest) && !os.IsPathSeparator(rest[i]) {
					continue
				}

				part := rest[start:i]
				start = i + 1

				switch part {
				case "", ".":
				case "..":
					if depth == limit {
						return &PathError{Kind: ErrPathClean, Arg: arg.Name, Path: path, Label: label}
					}
					depth--
				default:
					depth++
				}
			}
		case "glob":
			if _, err := filepath.Match(path, ""); err != nil {
				return &PathError{Kind: ErrPathGlob, Arg: arg.Name, Path: path, Label: label, Err: err}
			}
		default:
			if len(label) != 0 && label[0] == '.' {
				exts = append(exts, label)
			}
		}
	}

	if len(exts) != 0 {
		// Case is ignored, as a camera's IMG_0001.JPG is a .jpg file, and an extension may
		// have several dots, as .tar.gz.
		name := strings.ToLower(filepath.Base(path))
		if !slices.ContainsFunc(exts, func(ext string) bool { return strings.HasSuffix(name, strings.ToLower(ext)) }) {
			return &PathError{Kind: ErrPathExt, Arg: arg.Name, Path: path, Exts: exts}
		}
	}

	// The path must not exist before mkdir runs, which with dir creates it. A dangling
	// symlink exists too: creating the path would follow it.
	if slices.Contains(labels, "not-exists") {
		if _, err := os.Lstat(path); err == nil {
			return &PathError{Kind: ErrPathNotExists, Arg: arg.Name, Path: path, Label: "not-exists"}
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	// With dir, mkdir creates the path itself, which the checks below then see. Otherwise
	// it creates the parent, which the checks do not depend on: they run first, so that a
	// rejected path leaves nothing behind.
	dir := slices.Contains(labels, "dir")
	if mkdir && dir {
		// An existing file, or a symlink to nothing or to a file, is reported like any path
		// that is not a directory, rather than by the error MkdirAll gives.
		if _, err := os.Lstat(path); err == nil {
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				return &PathError{Kind: ErrPathDir, Arg: arg.Name, Path: path, Label: "dir"}
			}
		}

		if err := arg.mkdirAll(path, mode); err != nil {
			return err
		}
	}

	info, err := os.Stat(path)

	for _, label := range labels {
		switch label {
		case "exists":
			if err != nil {
				if os.IsNotExist(err) {
					return &PathError{Kind: ErrPathExists, Arg: arg.Name, Path: path, Label: label}
				}

				return err
			}
		case "dir":
			if err != nil {
				if os.IsNotExist(err) {
					return &PathError{Kind: ErrPathExists, Arg: arg.Name, Path: path, Label: label}
				}

				return err
			}

			if !info.IsDir() {
				return &PathError{Kind: ErrPathDir, Arg: arg.Name, Path: path, Label: label}
			}
		case "file":
			if err != nil {
				if os.IsNotExist(err) {
					return &PathError{Kind: ErrPathExists, Arg: arg.Name, Path: path, Label: label}
				}

				return err
			}

			if !info.Mode().IsRegular() {
				return &PathError{Kind: ErrPathFile, Arg: arg.Name, Path: path, Label: label}
			}
		case "empty":
			if err != nil {
				if os.IsNotExist(err) {
					return &PathError{Kind: ErrPathExists, Arg: arg.Name, Path: path, Label: label}
				}

				return err
			}

			if !info.IsDir() {
				return &PathError{Kind: ErrPathEmpty, Arg: arg.Name, Path: path, Label: label}
			}

			entries, err := os.ReadDir(path)
			if err != nil {
				return err
			}

			if len(entries) != 0 {
				return &PathError{Kind: ErrPathEmpty, Arg: arg.Name, Path: path, Label: label}
			}
		case "exec":
			if err != nil {
				if os.IsNotExist(err) {
					return &PathError{Kind: ErrPathExists, Arg: arg.Name, Path: path, Label: label}
				}

				return err
			}

			if !isExecutable(path, info) {
				return &PathError{Kind: ErrPathExecutable, Arg: arg.Name, Path: path, Label: label}
			}
		}
	}

	for _, label := range labels {
		switch label {
		case "symlink":
			info, err := os.Lstat(path)
			if err != nil {
				if os.IsNotExist(err) {
					return &PathError{Kind: ErrPathExists, Arg: arg.Name, Path: path, Label: label}
				}
				return err
			}

			if info.Mode()&os.ModeSymlink == 0 {
				return &PathError{Kind: ErrPathSymlink, Arg: arg.Name, Path: path, Label: label}
			}
		}
	}

	// The parent as written, not cleaned as filepath.Dir would: the system resolves the
	// path through new in new/../out/f.txt, so new must exist too.
	if mkdir && !dir {
		if parent := rawDir(path); parent != "" {
			if err := arg.mkdirAll(parent, mode); err != nil {
				return err
			}
		}
	}

	return nil
}

// rawDir returns the directory of path as written, without cleaning it, or "" for a name
// in the current directory: the root keeps its separator.
func rawDir(path string) string {
	volume := len(filepath.VolumeName(path))

	i := len(path) - 1
	for i >= volume && !os.IsPathSeparator(path[i]) {
		i--
	}
	if i < volume {
		return path[:volume]
	}

	// Separators before i only, as in /f or C:\f: the parent is the root.
	j := i
	for j > volume && os.IsPathSeparator(path[j-1]) {
		j--
	}
	if j == volume {
		return path[:i+1]
	}

	return path[:i]
}

// mkdirAll creates the directory path and its missing parents, and records those it
// created, so that a Parse that fails later can remove them.
func (arg *Arg) mkdirAll(path string, mode os.FileMode) error {
	// The path is walked as written, element by element, as the system resolves it: a
	// directory before .., as in new/../out, is created too, and so recorded.
	prefixes := []string{}
	begin := len(filepath.VolumeName(path))
	for i := begin; i <= len(path); i++ {
		if i < len(path) && !os.IsPathSeparator(path[i]) {
			continue
		}

		elem := path[begin:i]
		begin = i + 1
		if elem != "" && elem != "." && elem != ".." {
			prefixes = append(prefixes, path[:i])
		}
	}

	// One level at a time, parents first, so that only what this call created is
	// recorded: a directory another process created meanwhile is not removed later.
	// Recorded by its real, absolute path, so that a directory's path is longer than its
	// parent's, whichever arg created it and however it was written.
	for _, dir := range prefixes {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			continue
		}

		if err := os.Mkdir(dir, mode); err != nil {
			if info, statErr := os.Stat(dir); os.IsExist(err) && statErr == nil && info.IsDir() {
				continue
			}
			return err
		}

		// Made absolute first: on Windows, EvalSymlinks expands short names such as
		// RUNNER~1 only in the path it is given, not in the working directory Abs adds.
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			abs = real
		}
		arg.created = append(arg.created, abs)
	}

	// What is left, such as a path that already existed, is MkdirAll's to report.
	return os.MkdirAll(path, mode)
}

// isExecutable reports whether the current user can run the file at path: on Windows, by
// its extension, as listed in PATHEXT, since files have no execute bits there.
func isExecutable(path string, info os.FileInfo) bool {
	if runtime.GOOS != "windows" {
		return !info.IsDir() && info.Mode()&0111 != 0 && canExecute(path)
	}

	exts := os.Getenv("PATHEXT")
	if exts == "" {
		exts = ".com;.exe;.bat;.cmd"
	}

	ext := filepath.Ext(path)
	for _, e := range strings.Split(exts, ";") {
		if e != "" && strings.EqualFold(e, ext) {
			return !info.IsDir()
		}
	}

	return false
}
