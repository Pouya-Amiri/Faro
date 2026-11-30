// Package discovery locates supported media-player executables installed by
// native installers, package managers, app bundles, and portable layouts.
package discovery

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Find returns an absolute path to the selected player's launcher.
func Find(player string) (string, error) {
	profile, names, err := executableNames(player)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		// PATHEXT checks .COM before .EXE for extensionless names. mpv.com is
		// only a console launcher which spawns mpv.exe, so prefer the real
		// executable and avoid creating a needlessly fragile process tree.
		names = preferWindowsExecutables(names)
	}
	for _, name := range names {
		if path, lookErr := exec.LookPath(name); lookErr == nil {
			return absolute(path), nil
		}
	}
	patterns := platformCandidates(profile)
	if application, applicationErr := os.Executable(); applicationErr == nil {
		for _, name := range names {
			patterns = append(patterns, filepath.Join(filepath.Dir(application), name))
		}
	}
	for _, candidate := range expandCandidates(patterns) {
		if usableFile(candidate) {
			return absolute(candidate), nil
		}
	}
	return "", fmt.Errorf("no %s installation was found; install it, pick another player, or choose its executable", displayName(profile))
}

// Executable validates a launcher chosen by the user and returns its
// absolute path. A bare command name is looked up on PATH, and a macOS app
// bundle stands for the launcher inside it.
func Executable(player, path string) (string, error) {
	profile, _, err := executableNames(player)
	if err != nil {
		return "", err
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("choose the %s executable", displayName(profile))
	}
	if !strings.ContainsAny(path, `/\`) {
		if found, lookErr := exec.LookPath(path); lookErr == nil {
			return absolute(found), nil
		}
		// Apps opened from Finder or a desktop launcher get a minimal PATH
		// without Homebrew and similar directories, so also try the places
		// Find searches.
		for _, candidate := range expandCandidates(platformCandidates(profile)) {
			if filepath.Base(candidate) == path && usableFile(candidate) {
				return absolute(candidate), nil
			}
		}
		return "", fmt.Errorf("%q was not found on PATH; choose the %s executable", path, displayName(profile))
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("%s executable %s does not exist", displayName(profile), path)
	}
	if info.IsDir() {
		for _, launcher := range bundleLaunchers(profile) {
			if candidate := filepath.Join(path, launcher); usableFile(candidate) {
				return absolute(candidate), nil
			}
		}
		return "", fmt.Errorf("%s is a folder, not the %s executable", path, displayName(profile))
	}
	if !usableFile(path) {
		return "", fmt.Errorf("%s is not an executable program", path)
	}
	return absolute(path), nil
}

// Supported reports whether the selected player has a launcher and control
// protocol supported by Faro on the current operating system.
func Supported(player string) bool {
	profile, err := canonicalProfile(player)
	return err == nil && platformSupports(profile)
}

// SupportedPlayers returns the frontend values supported on this platform in
// their preferred display order.
func SupportedPlayers() []string {
	result := make([]string, 0, 5)
	for _, profile := range []string{"faro-player", "mpv", "mpv.net", "iina", "memento", "vlc"} {
		if platformSupports(profile) {
			result = append(result, profile)
		}
	}
	return result
}

func preferWindowsExecutables(names []string) []string {
	result := make([]string, 0, len(names))
	for _, suffix := range []string{".exe", ".com", ""} {
		for _, name := range names {
			extension := strings.ToLower(filepath.Ext(name))
			if extension == suffix || suffix == "" && extension == "" {
				result = append(result, name)
			}
		}
	}
	return result
}

func executableNames(player string) (string, []string, error) {
	profile, err := canonicalProfile(player)
	if err != nil {
		return "", nil, err
	}
	if !platformSupports(profile) {
		return "", nil, fmt.Errorf("%s is not supported on %s", displayName(profile), runtime.GOOS)
	}
	return profile, platformExecutableNames(profile), nil
}

func canonicalProfile(player string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(player)) {
	case "", "mpv":
		return "mpv", nil
	case "mpv.net", "mpvnet":
		return "mpv.net", nil
	case "iina":
		return "iina", nil
	case "memento":
		return "memento", nil
	case "faro-player", "faroplayer", "faro player":
		return "faro-player", nil
	case "vlc":
		return "vlc", nil
	default:
		return "", fmt.Errorf("unsupported player %q", player)
	}
}

func displayName(profile string) string {
	switch profile {
	case "iina":
		return "IINA"
	case "vlc":
		return "VLC"
	case "memento":
		return "Memento"
	case "faro-player":
		return "Faro Player"
	default:
		return profile
	}
}

func expandCandidates(patterns []string) []string {
	seen := make(map[string]struct{}, len(patterns))
	var result []string
	for _, pattern := range patterns {
		if strings.TrimSpace(pattern) == "" {
			continue
		}
		matches := []string{pattern}
		if strings.ContainsAny(pattern, "*?[") {
			matches, _ = filepath.Glob(pattern)
		}
		for _, match := range matches {
			key := filepath.Clean(match)
			if runtime.GOOS == "windows" {
				key = strings.ToLower(key)
			}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			result = append(result, match)
		}
	}
	return result
}

func usableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0
}

// Resolve returns executable with symbolic links and junctions resolved, so
// it can be started without traversing them. Scoop's apps\<name>\current is a
// junction created by the user, and Windows refuses to follow such a mount
// point for processes under its redirection trust policy ("the path cannot be
// traversed because it contains an untrusted mount point"). The link itself
// is read without being followed, so resolving it is not affected.
func Resolve(executable string) string {
	if runtime.GOOS != "windows" {
		return executable
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		return resolved
	}
	return executable
}

func absolute(path string) string {
	result, err := filepath.Abs(path)
	if err == nil {
		return result
	}
	return path
}
