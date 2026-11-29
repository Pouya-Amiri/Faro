package youtube

// writableDirectory is not needed on Windows, where updates need no sudo.
func writableDirectory(string) bool { return true }
