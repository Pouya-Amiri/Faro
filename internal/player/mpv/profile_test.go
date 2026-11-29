package mpv

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestWindowsExplicitConsoleLauncherPrefersSiblingExecutable(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows executable preference")
	}
	directory := t.TempDir()
	stub := filepath.Join(directory, "mpv.com")
	player := filepath.Join(directory, "mpv.exe")
	if err := os.WriteFile(stub, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(player, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := preferWindowsExecutable(ProfileMPV, stub); got != player {
		t.Fatalf("preferWindowsExecutable() = %q, want %q", got, player)
	}
}

func TestMPVNetUsesDedicatedProcessForFaroIPC(t *testing.T) {
	args := Config{Profile: ProfileMPVNet, ExtraArgs: []string{
		"--input-ipc-server=wrong", "--process-instance=single", "--idle=no", "--profile=fast",
	}}.arguments(`\\.\pipe\faro-test`, "")
	if !slices.Contains(args, "--process-instance=multi") {
		t.Fatalf("mpv.net arguments %v do not force a dedicated process", args)
	}
	for _, forbidden := range []string{"--input-ipc-server=wrong", "--process-instance=single", "--idle=no"} {
		if slices.Contains(args, forbidden) {
			t.Fatalf("mpv.net arguments retained protected override %q: %v", forbidden, args)
		}
	}
	if !slices.Contains(args, "--profile=fast") {
		t.Fatalf("mpv.net arguments dropped safe user option: %v", args)
	}
}

func TestIINAUsesLongLivedCLIWrapperAndDedicatedIPC(t *testing.T) {
	args := Config{Profile: ProfileIINA}.arguments("/tmp/faro-iina.sock", "")
	for _, required := range []string{"--keep-running", "--no-stdin", "--mpv-input-ipc-server=/tmp/faro-iina.sock"} {
		if !slices.Contains(args, required) {
			t.Fatalf("IINA arguments %v do not contain %q", args, required)
		}
	}
}

func TestIINAStartsAnIdleCoreWithoutMedia(t *testing.T) {
	args := Config{Profile: ProfileIINA, ExtraArgs: []string{"--mpv-idle=no"}}.arguments("/tmp/faro.sock", "")
	if !slices.Contains(args, "--mpv-idle=yes") || slices.Contains(args, "--mpv-idle=no") {
		t.Fatalf("IINA arguments %v do not keep the player idle", args)
	}
	if args[len(args)-1] != iinaIdlePlaceholder {
		t.Fatalf("IINA arguments %v do not end with the idle placeholder", args)
	}
	withMedia := Config{Profile: ProfileIINA}.arguments("/tmp/faro.sock", "/media/film.mkv")
	if slices.Contains(withMedia, iinaIdlePlaceholder) || withMedia[len(withMedia)-1] != "/media/film.mkv" {
		t.Fatalf("IINA arguments %v should open only the requested media", withMedia)
	}
}

func TestIINAExtraArgumentsBecomeMPVOptions(t *testing.T) {
	args := Config{Profile: ProfileIINA, ExtraArgs: []string{"--fs", "--no-border", "--volume=50", "--mpv-mute=yes", "--pip", "--input-ipc-server=/tmp/other"}}.arguments("/tmp/faro.sock", "")
	for _, want := range []string{"--mpv-fs", "--mpv-border=no", "--mpv-volume=50", "--mpv-mute=yes", "--pip", "--mpv-input-ipc-server=/tmp/faro.sock"} {
		if !slices.Contains(args, want) {
			t.Fatalf("IINA arguments %v do not contain %q", args, want)
		}
	}
	for _, unwanted := range []string{"--fs", "--no-border", "--mpv-input-ipc-server=/tmp/other"} {
		if slices.Contains(args, unwanted) {
			t.Fatalf("IINA arguments %v still contain %q", args, unwanted)
		}
	}
}
