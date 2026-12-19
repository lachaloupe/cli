//go:build !windows

package cli

// invalidPathError reports whether err is a platform error for a path that cannot name a
// file, beyond ENOTDIR and ENAMETOOLONG. There are none outside Windows.
func invalidPathError(error) bool {
	return false
}
