package main

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Pouya-Amiri/Faro/internal/invite"
)

// launchPaths picks the media files and folders out of a command line, as a
// file manager's "Open With Faro" passes them (see faro.desktop). Relative
// paths are resolved against directory, the launching process's working
// directory. Options and anything that does not exist are ignored.
func launchPaths(args []string, directory string) []string {
	paths := []string{}
	for index := 0; index < len(args); index++ {
		arg := strings.TrimSpace(args[index])
		if arg == "" || strings.HasPrefix(arg, "-") {
			if arg == "--join" {
				// Its value is an invite, not a file.
				index++
			}
			continue
		}
		path := arg
		if parsed, err := url.Parse(arg); err == nil && parsed.Scheme == "file" {
			decoded, err := url.PathUnescape(parsed.EscapedPath())
			if err != nil {
				continue
			}
			path = filepath.FromSlash(decoded)
			if runtime.GOOS == "windows" {
				path = strings.TrimPrefix(path, `\`)
			}
		} else if strings.Contains(arg, "://") {
			continue
		}
		if !filepath.IsAbs(path) && directory != "" {
			path = filepath.Join(directory, path)
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() && !info.IsDir() {
			continue
		}
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
		paths = append(paths, path)
	}
	return paths
}

// queueLaunchPaths keeps opened files until the page collects them with
// TakeLaunchPaths, and tells a page that is already running to do so.
func (d *Desktop) queueLaunchPaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	d.launchMu.Lock()
	d.launchPaths = append(d.launchPaths, paths...)
	d.launchMu.Unlock()
	if d.app != nil {
		d.app.Event.Emit("faro:open-files", nil)
	}
}

// TakeLaunchPaths returns and forgets the files Faro was asked to open.
func (d *Desktop) TakeLaunchPaths() []string {
	d.launchMu.Lock()
	defer d.launchMu.Unlock()
	paths := d.launchPaths
	d.launchPaths = nil
	if paths == nil {
		return []string{}
	}
	return paths
}

// launchInvite picks a room invite out of a command line: a faro:// link,
// as the system passes one that was clicked (see faro.desktop), or one given
// with --join. It returns "" when there is none.
func launchInvite(args []string) string {
	for index := 0; index < len(args); index++ {
		arg := strings.TrimSpace(args[index])
		if value, ok := strings.CutPrefix(arg, "--join="); ok {
			arg = value
		} else if arg == "--join" && index+1 < len(args) {
			index++
			arg = strings.TrimSpace(args[index])
		}
		if !strings.HasPrefix(strings.ToLower(arg), "faro://") {
			continue
		}
		if _, err := invite.Parse(arg); err == nil {
			return arg
		}
	}
	return ""
}

// queueLaunchInvite keeps an invite Faro was opened with until the page
// collects it with TakeLaunchInvite, and tells a page that is already
// running to do so.
func (d *Desktop) queueLaunchInvite(value string) {
	if value == "" {
		return
	}
	d.launchMu.Lock()
	d.launchInvite = value
	d.launchMu.Unlock()
	if d.app != nil {
		d.app.Event.Emit("faro:open-invite", nil)
	}
}

// TakeLaunchInvite returns and forgets the invite Faro was opened with, or
// "" when there is none.
func (d *Desktop) TakeLaunchInvite() string {
	d.launchMu.Lock()
	defer d.launchMu.Unlock()
	value := d.launchInvite
	d.launchInvite = ""
	return value
}

func workingDirectory() string {
	directory, _ := os.Getwd()
	return directory
}
