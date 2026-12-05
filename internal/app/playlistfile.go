package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Pouya-Amiri/Faro/internal/protocol"
)

// Queue files are extended M3U playlists, which other players open too:
// each entry has an #EXTINF line with its duration and title before its
// location, a file path or a link. A #EXTFARO line before the location
// carries what Faro knows of the item, so an item whose file this device
// does not have is kept: it can be located later or streamed from a friend.
// Its location is then the file's name, which other players skip.

const (
	// maxPlaylistFile and maxPlaylistEntries bound a queue file to read.
	maxPlaylistFile    = 1 << 20
	maxPlaylistEntries = 500
	playlistHeader     = "#EXTM3U"
	extInf             = "#EXTINF:"
	extFaro            = "#EXTFARO:"
)

// playlistExtra is what a #EXTFARO line records of a queue item.
type playlistExtra struct {
	Media   *protocol.Media `json:"media,omitempty"`
	Channel string          `json:"channel,omitempty"`
	// Missing is set when the location names a file this device did not
	// have when the queue was saved.
	Missing bool `json:"missing,omitempty"`
}

// PlaylistFile returns the room's queue as a queue file.
func (s *Service) PlaylistFile() ([]byte, error) {
	client, err := s.connected()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString(playlistHeader + "\n")
	for _, item := range client.Snapshot().Playlist.Items {
		location, missing := item.URL, false
		if location == "" && item.Media != nil {
			location = s.localSource(item.Media.Fingerprint)
		}
		if location == "" {
			// No file here to point at: the entry keeps its identity, and
			// its name for whoever reads the file.
			location, missing = playlistFileName(item), true
		}
		duration := -1
		if item.Media != nil && item.Media.DurationSeconds > 0 && !item.Media.Live {
			duration = int(item.Media.DurationSeconds + .5)
		}
		fmt.Fprintf(&out, "%s%d,%s\n", extInf, duration, singleLine(item.Label))
		extra, err := json.Marshal(playlistExtra{Media: item.Media, Channel: item.Channel, Missing: missing})
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&out, "%s%s\n%s\n", extFaro, extra, singleLine(location))
	}
	return out.Bytes(), nil
}

// ReadPlaylistFile reads the queue file at path into queue inputs. Plain
// lists of paths and links, and M3U playlists from other programs, are
// read too. Locations relative to the file are resolved against its
// folder.
func ReadPlaylistFile(path string) ([]PlaylistInput, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxPlaylistFile {
		return nil, errors.New("the playlist is larger than 1 MiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parsePlaylistFile(data, filepath.Dir(path))
}

func parsePlaylistFile(data []byte, dir string) ([]PlaylistInput, error) {
	var inputs []PlaylistInput
	var title string
	var duration float64
	var extra playlistExtra
	scanner := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	scanner.Buffer(make([]byte, 64<<10), maxPlaylistFile)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, extInf):
			duration, title = parseExtInf(strings.TrimPrefix(line, extInf))
			continue
		case strings.HasPrefix(line, extFaro):
			extra = playlistExtra{}
			_ = json.Unmarshal([]byte(strings.TrimPrefix(line, extFaro)), &extra)
			continue
		case strings.HasPrefix(line, "#"):
			continue
		}
		if input, ok := playlistEntry(line, dir, title, duration, extra); ok {
			if len(inputs) == maxPlaylistEntries {
				return nil, fmt.Errorf("the playlist has more than %d items", maxPlaylistEntries)
			}
			inputs = append(inputs, input)
		}
		title, duration, extra = "", 0, playlistExtra{}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, errors.New("the playlist has no items")
	}
	return inputs, nil
}

// playlistEntry makes the queue input for one location of a queue file. A
// file that is not there becomes an item known only by its identity, if the
// file recorded one; otherwise it is left out.
func playlistEntry(location, dir, title string, duration float64, extra playlistExtra) (PlaylistInput, bool) {
	input := PlaylistInput{Label: title, Channel: extra.Channel}
	if duration > 0 {
		input.DurationSeconds = duration
	}
	if parsed, err := url.Parse(location); err == nil && parsed.Scheme == "file" {
		location = parsed.Path
	} else if strings.Contains(location, "://") {
		input.URL = location
		if input.Label == "" && extra.Media != nil {
			input.Label = extra.Media.Title
		}
		return input, true
	}
	if !filepath.IsAbs(location) {
		location = filepath.Join(dir, location)
	}
	if !extra.Missing {
		if info, err := os.Stat(location); err == nil && info.Mode().IsRegular() {
			input.Source = location
			return input, true
		}
	}
	if extra.Media == nil || extra.Media.Fingerprint == "" {
		return PlaylistInput{}, false
	}
	media := *extra.Media
	input.Media = &media
	if input.Label == "" {
		input.Label = media.Title
	}
	return input, true
}

// parseExtInf reads "duration,title" from an #EXTINF line, whose duration
// may carry attributes before the comma.
func parseExtInf(value string) (float64, string) {
	head, title, _ := strings.Cut(value, ",")
	if fields := strings.Fields(head); len(fields) > 0 {
		head = fields[0]
	}
	duration, err := strconv.ParseFloat(head, 64)
	if err != nil || duration < 0 {
		duration = 0
	}
	return duration, strings.TrimSpace(title)
}

// playlistFileName is the name an item without a local file is saved
// under: its title, which is often the file's name.
func playlistFileName(item protocol.PlaylistItem) string {
	name := strings.TrimSpace(item.Label)
	if item.Media != nil && name == "" {
		name = item.Media.Title
	}
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' {
			return '-'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		name = "missing item"
	}
	return name
}

// singleLine keeps a title or location on its line.
func singleLine(value string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(value))
}
