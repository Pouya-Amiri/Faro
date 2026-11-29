package youtube

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// DetectedBrowser is a browser profile on this device that yt-dlp can read
// a YouTube sign-in from.
type DetectedBrowser struct {
	// Name is how Faro shows it, such as "Zen Browser (Flatpak)".
	Name string `json:"name"`
	// Browser and Profile are the Account fields that use it.
	Browser string `json:"browser"`
	Profile string `json:"profile,omitempty"`
}

// browserHome is a folder where a browser keeps its profiles.
type browserHome struct {
	name    string // shown to the user
	browser string // the yt-dlp browser it is read as
	root    string
}

// The places browsers keep their profiles, relative to the folders that
// browserFolders names. Firefox forks store cookies as Firefox does, and
// Chromium forks as Chromium does, so yt-dlp reads them as those browsers
// given the profile's folder.
var linuxBrowserHomes = []browserHome{
	{"Firefox", "firefox", "~/.mozilla/firefox"},
	{"Firefox", "firefox", "~/.config/mozilla/firefox"},
	{"Firefox (Flatpak)", "firefox", "~/.var/app/org.mozilla.firefox/.mozilla/firefox"},
	{"Firefox (Flatpak)", "firefox", "~/.var/app/org.mozilla.firefox/config/mozilla/firefox"},
	{"Firefox (Snap)", "firefox", "~/snap/firefox/common/.mozilla/firefox"},
	{"Zen Browser", "firefox", "~/.zen"},
	{"Zen Browser", "firefox", "~/.config/zen"},
	{"Zen Browser (Flatpak)", "firefox", "~/.var/app/app.zen_browser.zen/.zen"},
	{"Zen Browser (Flatpak)", "firefox", "~/.var/app/app.zen_browser.zen/config/zen"},
	{"LibreWolf", "firefox", "~/.librewolf"},
	{"LibreWolf (Flatpak)", "firefox", "~/.var/app/io.gitlab.librewolf-community/.librewolf"},
	{"Floorp", "firefox", "~/.floorp"},
	{"Floorp (Flatpak)", "firefox", "~/.var/app/one.ablaze.floorp/.floorp"},
	{"Waterfox", "firefox", "~/.waterfox"},
	{"Waterfox (Flatpak)", "firefox", "~/.var/app/net.waterfox.waterfox/.waterfox"},
	{"Google Chrome", "chrome", "~/.config/google-chrome"},
	{"Google Chrome (Flatpak)", "chrome", "~/.var/app/com.google.Chrome/config/google-chrome"},
	{"Chromium", "chromium", "~/.config/chromium"},
	{"Chromium (Flatpak)", "chromium", "~/.var/app/org.chromium.Chromium/config/chromium"},
	{"Chromium (Snap)", "chromium", "~/snap/chromium/common/chromium"},
	{"Brave", "brave", "~/.config/BraveSoftware/Brave-Browser"},
	{"Brave (Flatpak)", "brave", "~/.var/app/com.brave.Browser/config/BraveSoftware/Brave-Browser"},
	{"Microsoft Edge", "edge", "~/.config/microsoft-edge"},
	{"Microsoft Edge (Flatpak)", "edge", "~/.var/app/com.microsoft.Edge/config/microsoft-edge"},
	{"Vivaldi", "vivaldi", "~/.config/vivaldi"},
	{"Vivaldi (Flatpak)", "vivaldi", "~/.var/app/com.vivaldi.Vivaldi/config/vivaldi"},
	{"Opera", "opera", "~/.config/opera"},
	{"Opera (Flatpak)", "opera", "~/.var/app/com.opera.Opera/config/opera"},
}

var darwinBrowserHomes = []browserHome{
	{"Firefox", "firefox", "~/Library/Application Support/Firefox"},
	{"Zen Browser", "firefox", "~/Library/Application Support/zen"},
	{"LibreWolf", "firefox", "~/Library/Application Support/librewolf"},
	{"Floorp", "firefox", "~/Library/Application Support/Floorp"},
	{"Google Chrome", "chrome", "~/Library/Application Support/Google/Chrome"},
	{"Chromium", "chromium", "~/Library/Application Support/Chromium"},
	{"Brave", "brave", "~/Library/Application Support/BraveSoftware/Brave-Browser"},
	{"Microsoft Edge", "edge", "~/Library/Application Support/Microsoft Edge"},
	{"Vivaldi", "vivaldi", "~/Library/Application Support/Vivaldi"},
	{"Opera", "opera", "~/Library/Application Support/com.operasoftware.Opera"},
}

// On Windows, %APPDATA% and %LOCALAPPDATA% stand for those folders.
var windowsBrowserHomes = []browserHome{
	{"Firefox", "firefox", "%APPDATA%/Mozilla/Firefox"},
	{"Zen Browser", "firefox", "%APPDATA%/zen"},
	{"LibreWolf", "firefox", "%APPDATA%/librewolf"},
	{"Floorp", "firefox", "%APPDATA%/Floorp"},
	{"Waterfox", "firefox", "%APPDATA%/Waterfox"},
	{"Google Chrome", "chrome", "%LOCALAPPDATA%/Google/Chrome/User Data"},
	{"Chromium", "chromium", "%LOCALAPPDATA%/Chromium/User Data"},
	{"Brave", "brave", "%LOCALAPPDATA%/BraveSoftware/Brave-Browser/User Data"},
	{"Microsoft Edge", "edge", "%LOCALAPPDATA%/Microsoft/Edge/User Data"},
	{"Vivaldi", "vivaldi", "%LOCALAPPDATA%/Vivaldi/User Data"},
	{"Opera", "opera", "%APPDATA%/Opera Software/Opera Stable"},
}

// DetectBrowsers lists the browser profiles on this device that hold
// cookies, including browsers installed as a Flatpak or Snap and Firefox and
// Chromium forks yt-dlp does not know by name. Profiles used most recently
// come first within each browser.
func DetectBrowsers() []DetectedBrowser {
	home, _ := os.UserHomeDir()
	folders := map[string]string{"~": home, "%APPDATA%": os.Getenv("APPDATA"), "%LOCALAPPDATA%": os.Getenv("LOCALAPPDATA")}
	var homes []browserHome
	switch runtime.GOOS {
	case "linux", "freebsd", "openbsd", "netbsd":
		homes = linuxBrowserHomes
	case "darwin":
		homes = darwinBrowserHomes
	case "windows":
		homes = windowsBrowserHomes
	}
	detected := detectBrowsers(homes, folders)
	if runtime.GOOS == "darwin" {
		detected = append(detected, DetectedBrowser{Name: "Safari", Browser: "safari"})
	}
	return detected
}

func detectBrowsers(homes []browserHome, folders map[string]string) []DetectedBrowser {
	detected := []DetectedBrowser{}
	seen := map[string]bool{}
	for _, home := range homes {
		root, ok := expandBrowserHome(home.root, folders)
		if !ok {
			continue
		}
		var profiles []browserProfile
		switch home.browser {
		case "firefox":
			profiles = firefoxProfiles(root)
		case "opera":
			// Opera keeps a single profile in its own folder.
			if used, ok := chromiumCookies(root); ok {
				profiles = []browserProfile{{path: root, used: used}}
			}
		default:
			profiles = chromiumProfiles(root)
		}
		sort.SliceStable(profiles, func(i, j int) bool { return profiles[i].used > profiles[j].used })
		for _, profile := range profiles {
			key := home.browser + "\x00" + profile.path
			if seen[key] {
				continue
			}
			seen[key] = true
			name := home.name
			if len(profiles) > 1 && profile.name != "" {
				name += " – " + profile.name
			}
			detected = append(detected, DetectedBrowser{Name: name, Browser: home.browser, Profile: profile.path})
		}
	}
	return detected
}

func expandBrowserHome(path string, folders map[string]string) (string, bool) {
	for prefix, folder := range folders {
		if strings.HasPrefix(path, prefix+"/") {
			if folder == "" {
				return "", false
			}
			path = filepath.Join(folder, filepath.FromSlash(strings.TrimPrefix(path, prefix+"/")))
			break
		}
	}
	if !filepath.IsAbs(path) {
		return "", false
	}
	info, err := os.Stat(path)
	return path, err == nil && info.IsDir()
}

type browserProfile struct {
	path string
	name string
	used int64 // when its cookies last changed, in Unix nanoseconds
}

// firefoxProfiles lists the profiles in profiles.ini that hold cookies, or
// without one, the folders beside it that do.
func firefoxProfiles(root string) []browserProfile {
	var profiles []browserProfile
	add := func(path, name string) {
		info, err := os.Stat(filepath.Join(path, "cookies.sqlite"))
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		for _, profile := range profiles {
			if profile.path == path {
				return
			}
		}
		if name == "" {
			name = firefoxProfileName(filepath.Base(path))
		}
		profiles = append(profiles, browserProfile{path: path, name: name, used: info.ModTime().UnixNano()})
	}
	for _, entry := range readProfilesINI(filepath.Join(root, "profiles.ini")) {
		path := filepath.FromSlash(entry.path)
		if entry.relative {
			path = filepath.Join(root, path)
		}
		add(filepath.Clean(path), entry.name)
	}
	if len(profiles) == 0 {
		for _, folder := range []string{root, filepath.Join(root, "Profiles")} {
			entries, _ := os.ReadDir(folder)
			for _, entry := range entries {
				if entry.IsDir() {
					add(filepath.Join(folder, entry.Name()), "")
				}
			}
		}
	}
	return profiles
}

// firefoxProfileName turns a folder such as "bppp4qmt.Default (release)"
// into "Default (release)".
func firefoxProfileName(folder string) string {
	if _, name, ok := strings.Cut(folder, "."); ok && name != "" {
		return name
	}
	return folder
}

type profilesINIEntry struct {
	path     string
	name     string
	relative bool
}

func readProfilesINI(path string) []profilesINIEntry {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	var entries []profilesINIEntry
	var current *profilesINIEntry
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			current = nil
			if strings.HasPrefix(strings.ToLower(line), "[profile") {
				entries = append(entries, profilesINIEntry{relative: true})
				current = &entries[len(entries)-1]
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if current == nil || !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Path":
			current.path = strings.TrimSpace(value)
		case "Name":
			current.name = strings.TrimSpace(value)
		case "IsRelative":
			current.relative = strings.TrimSpace(value) != "0"
		}
	}
	valid := entries[:0]
	for _, entry := range entries {
		if entry.path != "" {
			valid = append(valid, entry)
		}
	}
	return valid
}

// chromiumProfiles lists the profile folders under a Chromium browser's
// user data folder that hold cookies, named as the browser names them.
func chromiumProfiles(root string) []browserProfile {
	names := chromiumProfileNames(root)
	entries, _ := os.ReadDir(root)
	var profiles []browserProfile
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name())
		used, ok := chromiumCookies(path)
		if !ok {
			continue
		}
		name := names[entry.Name()]
		if name == "" {
			name = entry.Name()
		}
		profiles = append(profiles, browserProfile{path: path, name: name, used: used})
	}
	return profiles
}

// chromiumCookies reports whether a Chromium profile folder holds a cookie
// database and when it last changed.
func chromiumCookies(profile string) (int64, bool) {
	for _, candidate := range []string{filepath.Join(profile, "Network", "Cookies"), filepath.Join(profile, "Cookies")} {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return info.ModTime().UnixNano(), true
		}
	}
	return 0, false
}

// chromiumProfileNames reads the names the browser shows for its profiles
// from its "Local State" file.
func chromiumProfileNames(root string) map[string]string {
	file, err := os.Open(filepath.Join(root, "Local State"))
	if err != nil {
		return nil
	}
	defer file.Close()
	var state struct {
		Profile struct {
			InfoCache map[string]struct {
				Name string `json:"name"`
			} `json:"info_cache"`
		} `json:"profile"`
	}
	// Local State holds more than profiles but stays well under this.
	if json.NewDecoder(io.LimitReader(file, 16<<20)).Decode(&state) != nil {
		return nil
	}
	names := make(map[string]string, len(state.Profile.InfoCache))
	for folder, info := range state.Profile.InfoCache {
		names[folder] = strings.TrimSpace(info.Name)
	}
	return names
}
