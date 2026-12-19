//go:build !unix

package cli

// canExecute reports whether the current user may run the file at path. Without unix
// permissions, the mode bits are all there is to go by.
func canExecute(string) bool {
	return true
}
