//go:build !windows

package youtube

import "syscall"

// writableDirectory reports whether this user may replace files in
// directory, as "yt-dlp -U" does.
func writableDirectory(directory string) bool {
	return syscall.Access(directory, 0x2) == nil // W_OK
}
