package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// YtDlpVersion describes the installed yt-dlp and whether a newer release
// exists. YouTube changes often, and an outdated yt-dlp is the usual reason
// YouTube links stop playing or play at a lower quality.
type YtDlpVersion struct {
	Installed string `json:"installed,omitempty"`
	// Latest is the newest stable release, when it could be checked.
	Latest          string `json:"latest,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	// UpdateCommand updates this installation, when Faro can tell how.
	UpdateCommand string `json:"updateCommand,omitempty"`
	ReleaseURL    string `json:"releaseUrl,omitempty"`
}

const (
	ytDlpLatestAPI = "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest"
	ytDlpReleases  = "https://github.com/yt-dlp/yt-dlp/releases/latest"
	// yt-dlp releases every week or two; a few checks a day are plenty.
	latestLifetime       = 6 * time.Hour
	latestFailedLifetime = 30 * time.Minute
)

// versionCheck caches what the installed yt-dlp reported and the newest
// release.
type versionCheck struct {
	mu sync.Mutex
	// installed is keyed by the executable and its modification, so an
	// update made while Faro runs is noticed.
	installedKey  string
	installed     ytDlpBuild
	latest        string
	latestURL     string
	latestExpires time.Time
	// endpoint and client replace GitHub in tests.
	endpoint string
	client   *http.Client
}

// ytDlpBuild is what "yt-dlp --verbose" says about itself.
type ytDlpBuild struct {
	version string
	// variant is how it was installed: "zip" or "linux_exe" for the
	// official builds, which update themselves, "pip" for pip.
	variant string
}

var ytDlpBuildPattern = regexp.MustCompile(`yt-dlp version (?:[\w-]+@)?(\d[\w.]*)(?: from \S+)?(?: \[[0-9a-f]+\])?(?: \(([^)]+)\))?`)

// YtDlpVersion reports the installed yt-dlp's version and, when checkLatest
// is set, compares it with the newest release on GitHub.
func (r *Resolver) YtDlpVersion(ctx context.Context, checkLatest bool) (YtDlpVersion, error) {
	r.mu.Lock()
	r.detect(ctx)
	executable := r.executable
	r.mu.Unlock()
	if executable == "" {
		return YtDlpVersion{}, errYtDlpMissing
	}
	build, err := r.versions.installedBuild(ctx, executable)
	if err != nil {
		return YtDlpVersion{}, err
	}
	result := YtDlpVersion{Installed: build.version, UpdateCommand: updateCommand(executable, build.variant)}
	if !checkLatest {
		return result, nil
	}
	latest, releaseURL, err := r.versions.latestRelease(ctx)
	if err != nil {
		return result, nil // the installed version is still worth showing
	}
	result.Latest, result.ReleaseURL = latest, releaseURL
	result.UpdateAvailable = compareVersions(build.version, latest) < 0
	return result, nil
}

func (v *versionCheck) installedBuild(ctx context.Context, executable string) (ytDlpBuild, error) {
	key := executable
	if info, err := os.Stat(executable); err == nil {
		key += fmt.Sprintf("|%d|%d", info.Size(), info.ModTime().UnixNano())
	}
	v.mu.Lock()
	if v.installedKey == key {
		build := v.installed
		v.mu.Unlock()
		return build, nil
	}
	v.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// With no URL, yt-dlp prints its build in the debug header and exits
	// with a usage error, without contacting anything.
	output, _ := newCommandContext(ctx, executable, "--verbose", "--ignore-config").CombinedOutput()
	match := ytDlpBuildPattern.FindStringSubmatch(string(output))
	if match == nil {
		if ctx.Err() != nil {
			return ytDlpBuild{}, errors.New("yt-dlp took too long to report its version")
		}
		return ytDlpBuild{}, errors.New("yt-dlp did not report its version")
	}
	build := ytDlpBuild{version: match[1], variant: match[2]}
	v.mu.Lock()
	v.installedKey, v.installed = key, build
	v.mu.Unlock()
	return build, nil
}

func (v *versionCheck) latestRelease(ctx context.Context) (string, string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if time.Now().Before(v.latestExpires) {
		if v.latest == "" {
			return "", "", errors.New("the newest yt-dlp release is not known")
		}
		return v.latest, v.latestURL, nil
	}
	latest, releaseURL, err := v.fetchLatest(ctx)
	if err != nil {
		v.latestExpires = time.Now().Add(latestFailedLifetime)
		return "", "", err
	}
	v.latest, v.latestURL, v.latestExpires = latest, releaseURL, time.Now().Add(latestLifetime)
	return latest, releaseURL, nil
}

func (v *versionCheck) fetchLatest(ctx context.Context) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	endpoint := v.endpoint
	if endpoint == "" {
		endpoint = ytDlpLatestAPI
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", "Faro")
	client := v.client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("GitHub returned %s", response.Status)
	}
	var release struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&release); err != nil {
		return "", "", err
	}
	tag := strings.TrimPrefix(strings.TrimSpace(release.TagName), "v")
	if tag == "" || !strings.HasPrefix(release.HTMLURL, "https://github.com/yt-dlp/yt-dlp/releases/") {
		return "", "", errors.New("GitHub returned no yt-dlp release")
	}
	return tag, release.HTMLURL, nil
}

// compareVersions orders yt-dlp's date versions, such as "2026.11.23" and
// the nightly "2026.11.25.123456".
func compareVersions(a, b string) int {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for index := 0; index < max(len(left), len(right)); index++ {
		var x, y int
		if index < len(left) {
			x, _ = strconv.Atoi(left[index])
		}
		if index < len(right) {
			y, _ = strconv.Atoi(right[index])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// updateCommand says how to update the installation at executable, judged
// by how it was built and where it lives. It is empty when Faro cannot tell,
// such as for a copy a package manager installed.
func updateCommand(executable, variant string) string {
	switch {
	case variant == "pip":
		if strings.Contains(filepath.ToSlash(executable), "/pipx/") {
			return "pipx upgrade yt-dlp"
		}
		return "python3 -m pip install -U yt-dlp"
	case variant == "zip" || strings.HasSuffix(variant, "_exe") || variant == "macos" || variant == "win_exe" || variant == "darwin_exe":
		command := "yt-dlp -U"
		if runtime.GOOS != "windows" && !writableDirectory(filepath.Dir(executable)) {
			command = "sudo yt-dlp -U"
		}
		return command
	}
	return ""
}
