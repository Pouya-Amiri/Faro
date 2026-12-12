package buildinfo

// Version is Faro's sole version source and may be replaced with -ldflags.
var Version = "1.4.1"

func EffectiveVersion() string {
	return Version
}
