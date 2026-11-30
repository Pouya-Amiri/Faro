//go:build !windows && !darwin

package discovery

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUnixCandidatesIncludeNixProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	want := filepath.Join(home, ".nix-profile", "bin", "mpv")
	if candidates := platformCandidates("mpv"); !slices.Contains(candidates, want) {
		t.Fatalf("platformCandidates(mpv) does not include %q: %v", want, candidates)
	}
}

func TestUnixCandidatesDoNotLaunchFlatpakInternals(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, candidate := range platformCandidates("mpv") {
		if strings.Contains(candidate, string(filepath.Separator)+"flatpak"+string(filepath.Separator)+"app"+string(filepath.Separator)) {
			t.Fatalf("platformCandidates(mpv) included Flatpak-internal binary %q", candidate)
		}
	}
	if !Supported("mpv") || Supported("mpv.net") || Supported("iina") {
		t.Fatalf("unexpected Unix support matrix: %v", SupportedPlayers())
	}
}

func TestUnixCandidatesFindFaroPlayerAppImages(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	applications := filepath.Join(home, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	appImage := filepath.Join(applications, "Faro_Player-0.6.0-x86_64.AppImage")
	if err := os.WriteFile(appImage, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(expandCandidates(platformCandidates("faro-player")), appImage) {
		t.Fatalf("Faro Player AppImage %s not among candidates", appImage)
	}
}
