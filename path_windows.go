package cli

import (
	"errors"
	"syscall"
)

// invalidPathError reports whether err is a Windows error for a path that cannot name a
// file, such as one that goes through a file or holds invalid characters. Go maps none of
// these to ENOTDIR or ENAMETOOLONG.
func invalidPathError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}

	switch errno {
	case 123, // ERROR_INVALID_NAME
		206, // ERROR_FILENAME_EXCED_RANGE
		267: // ERROR_DIRECTORY
		return true
	}

	return false
}
