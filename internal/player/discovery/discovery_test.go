package discovery

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestFindUsesSelectedPlayersPathLauncher(t *testing.T) {
	directory := t.TempDir()
	name := "mpv"
	if runtime.GOOS == "windows" {
		name = "mpv.exe"
	}
	executable := filepath.Join(directory, name)
	if err := os.WriteFile(executable, []byte("test launcher"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)

	found, err := Find("mpv")
	if err != nil {
		t.Fatal(err)
	}
	if found != executable {
		t.Fatalf("Find returned %q, want %q", found, executable)
	}
}

func TestExecutableNamesAcceptFrontendPlayerValues(t *testing.T) {
	supported := SupportedPlayers()
	for _, player := range supported {
		if _, names, err := executableNames(player); err != nil || len(names) == 0 {
			t.Fatalf("executableNames(%q) = %v, %v", player, names, err)
		}
	}
	for _, player := range []string{"faro-player", "mpv", "mpv.net", "iina", "memento", "vlc"} {
		if slices.Contains(supported, player) {
			continue
		}
		if _, _, err := executableNames(player); err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Fatalf("executableNames(%q) should reject this platform, got %v", player, err)
		}
	}
}

func TestSupportedPlayersMatchPlatform(t *testing.T) {
	want := map[string][]string{
		"darwin":  {"mpv", "iina", "memento", "vlc"},
		"windows": {"mpv", "mpv.net", "memento", "vlc"},
		"linux":   {"faro-player", "mpv", "memento", "vlc"},
	}[runtime.GOOS]
	if want != nil && !slices.Equal(SupportedPlayers(), want) {
		t.Fatalf("SupportedPlayers() = %v, want %v", SupportedPlayers(), want)
	}
}

func TestPreferWindowsExecutablesAvoidsConsoleStubs(t *testing.T) {
	got := preferWindowsExecutables([]string{"mpv", "mpv.com", "mpv.exe"})
	want := []string{"mpv.exe", "mpv.com", "mpv"}
	if !slices.Equal(got, want) {
		t.Fatalf("preferWindowsExecutables() = %v, want %v", got, want)
	}
}

func TestFindRejectsUnsupportedPlayer(t *testing.T) {
	_, err := Find("unknown")
	if err == nil || !strings.Contains(err.Error(), "unsupported player") {
		t.Fatalf("Find returned %v", err)
	}
}

func TestExpandCandidatesExpandsAndDeduplicatesGlobs(t *testing.T) {
	directory := t.TempDir()
	first := filepath.Join(directory, "VLC.AppImage")
	if err := os.WriteFile(first, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	got := expandCandidates([]string{filepath.Join(directory, "*.AppImage"), first})
	if len(got) != 1 || got[0] != first {
		t.Fatalf("expandCandidates returned %v", got)
	}
}

func TestUsableFileRejectsNonExecutableFilesOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows launchability is based on executable extension")
	}
	path := filepath.Join(t.TempDir(), "mpv")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if usableFile(path) {
		t.Fatal("non-executable file was accepted as a player launcher")
	}
}

func TestExecutableFindsCommandNameOutsideMinimalPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix install directories")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	launcher := filepath.Join(home, ".local", "bin", "mpv")
	if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launcher, []byte("test launcher"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A system-wide installation, such as Homebrew's, is searched first.
	if found, err := Executable("mpv", "mpv"); err != nil || filepath.Base(found) != "mpv" || !usableFile(found) {
		t.Fatalf("Executable(command name) = %q, %v; want %q or a system mpv", found, err, launcher)
	}
	if _, err := Executable("mpv", "vlc"); err == nil {
		t.Fatal("Executable accepted a command name that is not installed")
	}
}

func TestExecutableValidatesChosenLauncher(t *testing.T) {
	directory := t.TempDir()
	name := "mpv"
	if runtime.GOOS == "windows" {
		name = "mpv.exe"
	}
	launcher := filepath.Join(directory, name)
	if err := os.WriteFile(launcher, []byte("test launcher"), 0o755); err != nil {
		t.Fatal(err)
	}
	if found, err := Executable("mpv", launcher); err != nil || found != launcher {
		t.Fatalf("Executable(launcher) = %q, %v", found, err)
	}
	t.Setenv("PATH", directory)
	if found, err := Executable("mpv", "mpv"); err != nil || found != launcher {
		t.Fatalf("Executable(command name) = %q, %v", found, err)
	}
	for _, path := range []string{"", filepath.Join(directory, "missing"), directory, "not-on-path"} {
		if _, err := Executable("mpv", path); err == nil {
			t.Fatalf("Executable(%q) accepted an unusable launcher", path)
		}
	}
	if runtime.GOOS != "windows" {
		document := filepath.Join(directory, "notes.txt")
		if err := os.WriteFile(document, []byte("text"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Executable("mpv", document); err == nil {
			t.Fatal("Executable accepted a file that is not executable")
		}
	}
}

func TestFaroPlayerNamesAreAccepted(t *testing.T) {
	for _, value := range []string{"faro-player", "Faro Player", "faroplayer"} {
		if profile, err := canonicalProfile(value); err != nil || profile != "faro-player" {
			t.Fatalf("canonicalProfile(%q) = %q, %v", value, profile, err)
		}
	}
	if got := displayName("faro-player"); got != "Faro Player" {
		t.Fatalf("displayName = %q", got)
	}
}
