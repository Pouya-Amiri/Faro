package main

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestParseWindowChrome(t *testing.T) {
	cases := []struct {
		layout, doubleClick string
		side                string
		buttons             []string
		action              string
	}{
		{"", "", "right", []string{"minimize", "maximize", "close"}, "toggle-maximize"},
		{"appmenu:close", "toggle-maximize", "right", []string{"close"}, "toggle-maximize"},
		{"icon:minimize,maximize,close", "minimize", "right", []string{"minimize", "maximize", "close"}, "minimize"},
		{"close,minimize,maximize:", "lower", "left", []string{"close", "minimize", "maximize"}, "none"},
		{"close,close:menu", "menu", "left", []string{"close"}, "none"},
		{"menu:", "", "right", []string{}, "toggle-maximize"},
		{" appmenu : minimize , close ", "toggle-maximize-vertically", "right", []string{"minimize", "close"}, "toggle-maximize"},
		// Buttons on both sides stay together where the close button is.
		{"close:minimize,maximize", "", "left", []string{"close", "minimize", "maximize"}, "toggle-maximize"},
		{"minimize:maximize,close", "", "right", []string{"minimize", "maximize", "close"}, "toggle-maximize"},
		{"close:close", "", "left", []string{"close"}, "toggle-maximize"},
	}
	for _, test := range cases {
		chrome := parseWindowChrome(test.layout, test.doubleClick)
		if chrome.ButtonsSide != test.side || !slices.Equal(chrome.Buttons, test.buttons) || chrome.DoubleClick != test.action {
			t.Errorf("parseWindowChrome(%q, %q) = %+v", test.layout, test.doubleClick, chrome)
		}
	}
}

func TestWindowBackgroundRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if got := loadWindowBackground(); got != defaultWindowBackground {
		t.Fatalf("missing settings should use the default background, got %+v", got)
	}
	if err := saveWindowBackground("#F7F5F2"); err != nil {
		t.Fatal(err)
	}
	if got, want := loadWindowBackground(), application.NewRGB(0xf7, 0xf5, 0xf2); got != want {
		t.Fatalf("loadWindowBackground() = %+v, want %+v", got, want)
	}
	desktop := &Desktop{}
	if err := desktop.SetWindowBackground("not a colour"); err == nil {
		t.Fatal("invalid colours must be rejected")
	}
}

func TestWindowFrameCSSFollowsTheme(t *testing.T) {
	dark := windowFrameCSS(application.NewRGB(0x26, 0x26, 0x28))
	light := windowFrameCSS(application.NewRGB(0xf0, 0xee, 0xeb))
	for name, css := range map[string]string{"dark": dark, "light": light} {
		// GTK older than 4.16 rejects color-mix(), which would drop the rule.
		if strings.Contains(css, "color-mix") {
			t.Errorf("%s frame CSS uses color-mix()", name)
		}
		for _, want := range []string{"window.csd.faro {", "window.csd.faro:backdrop", "window.csd.faro.tiled-top:backdrop", "window.csd.faro.maximized", "window.solid-csd.faro", "border-radius: 15px"} {
			if !strings.Contains(css, want) {
				t.Errorf("%s frame CSS is missing %q", name, want)
			}
		}
	}
	if !strings.Contains(dark, "background-color: rgb(38, 38, 40)") || !strings.Contains(dark, "rgba(255, 255, 255, 0.15)") {
		t.Errorf("dark frame should use the page colour and a light edge:\n%s", dark)
	}
	if !strings.Contains(light, "background-color: rgb(240, 238, 235)") || !strings.Contains(light, "rgba(0, 0, 6, 0.15)") {
		t.Errorf("light frame should use the page colour and a dark edge:\n%s", light)
	}
}

func TestWindowControlStyle(t *testing.T) {
	cases := map[[2]string]string{
		{"windows", ""}:           "windows",
		{"linux", "GNOME"}:        "gnome",
		{"linux", "ubuntu:GNOME"}: "gnome",
		{"linux", "KDE"}:          "kde",
		{"linux", "XFCE"}:         "gnome",
		{"linux", ""}:             "gnome",
		{"darwin", ""}:            "windows",
	}
	for input, want := range cases {
		if got := windowControlStyle(input[0], input[1]); got != want {
			t.Errorf("windowControlStyle(%q, %q) = %q, want %q", input[0], input[1], got, want)
		}
	}
}

func TestWindowSettingsKeepUnrelatedFields(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	desktop := &Desktop{}
	if desktop.HardwareAcceleration() {
		t.Fatal("hardware acceleration must default to off")
	}
	if err := desktop.SetHardwareAcceleration(true); err != nil {
		t.Fatal(err)
	}
	if err := saveWindowBackground("#112233"); err != nil {
		t.Fatal(err)
	}
	if !desktop.HardwareAcceleration() {
		t.Fatal("saving the background dropped the hardware acceleration setting")
	}
	if got := loadWindowBackground(); got != application.NewRGB(0x11, 0x22, 0x33) {
		t.Fatalf("background = %+v", got)
	}
	if err := desktop.SetHardwareAcceleration(false); err != nil {
		t.Fatal(err)
	}
	if desktop.HardwareAcceleration() || loadWindowBackground() != application.NewRGB(0x11, 0x22, 0x33) {
		t.Fatal("turning acceleration off changed the other settings")
	}
}

func TestLaunchPathsKeepsExistingMedia(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file URLs of drive paths are covered by mediaid's tests")
	}
	directory := t.TempDir()
	movie := filepath.Join(directory, "movie night.mkv")
	if err := os.WriteFile(movie, []byte("movie"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(movie)}).String()
	got := launchPaths([]string{"--flag", "movie night.mkv", fileURL, "missing.mkv", "https://example.com/a.mkv", directory, ""}, directory)
	want := []string{movie, movie, directory}
	if !slices.Equal(got, want) {
		t.Fatalf("launchPaths() = %q, want %q", got, want)
	}
}

func TestCloseChoiceIsRememberedOnlyWhenAsked(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	desktop := &Desktop{}
	if settings := loadWindowSettings(); settings.CloseChoiceMade || settings.QuitOnClose {
		t.Fatalf("a new installation already has a close choice: %+v", settings)
	}
	// Choosing "Quit Faro" and remembering it makes closing quit from now on.
	if err := updateWindowSettings(func(settings *windowSettings) { settings.QuitOnClose, settings.CloseChoiceMade = true, true }); err != nil {
		t.Fatal(err)
	}
	if status := desktop.TrayStatus(); status.CloseToTray {
		t.Fatal("a remembered Quit still closes to the tray")
	}
	// Changing the preference counts as a choice as well.
	if err := desktop.SetCloseToTray(true); err != nil {
		t.Fatal(err)
	}
	if settings := loadWindowSettings(); !settings.CloseChoiceMade || settings.QuitOnClose {
		t.Fatalf("the preference did not record the choice: %+v", settings)
	}
}

func TestLaunchInviteFindsAClickedOrGivenInvite(t *testing.T) {
	link := "faro://watch.example.test:9000/watch?fingerprint=abc&token=secret"
	for _, args := range [][]string{{link}, {"--join", link}, {"--join=" + link}, {"movie.mkv", link}} {
		if got := launchInvite(args); got != link {
			t.Fatalf("launchInvite(%q) = %q", args, got)
		}
	}
	for _, args := range [][]string{{}, {"https://example.test/a.mkv"}, {"faro://no-room"}, {"--join"}} {
		if got := launchInvite(args); got != "" {
			t.Fatalf("launchInvite(%q) = %q, want none", args, got)
		}
	}
	directory := t.TempDir()
	if got := launchPaths([]string{"--join", directory}, ""); len(got) != 0 {
		t.Fatalf("the value of --join was taken for a file: %q", got)
	}
}

func TestCancelWindowCloseResetsRepeatedRequestGuard(t *testing.T) {
	desktop := &Desktop{tray: &trayController{closeAsked: time.Now(), confirmAsked: time.Now()}}
	desktop.CancelWindowClose()
	if !desktop.tray.closeAsked.IsZero() || !desktop.tray.confirmAsked.IsZero() {
		t.Fatal("cancelling must let the next close or quit ask again")
	}
}
