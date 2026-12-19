//go:build unix

package cli

import "syscall"

// canExecute reports whether the current user may run the file at path, whoever owns it.
// Known limitation: access(2) checks the real user and group, not the effective ones, so a
// setuid or setgid program may be told otherwise than exec would.
func canExecute(path string) bool {
	const xOK = 0x1
	return syscall.Access(path, xOK) == nil
}
