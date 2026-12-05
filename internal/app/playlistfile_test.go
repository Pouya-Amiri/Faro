package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A saved queue loads back with its titles, links and files, and an item
// whose file was not on this device keeps its identity.
func TestSavedQueueLoadsBack(t *testing.T) {
	s, _ := liveRoom(t, nil)
	dir := t.TempDir()
	film := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(film, []byte(strings.Repeat("film ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "gone.mkv")
	if err := os.WriteFile(gone, []byte(strings.Repeat("gone ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlaylist([]PlaylistInput{
		{URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Label: "A song, with a comma", Channel: "Someone", DurationSeconds: 212},
		{Source: film, Label: "The Film"},
		{Source: gone, Label: "Gone"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := s.Snapshot()
	goneMedia := *snapshot.Playlist.Items[2].Media
	s.forgetSource(goneMedia.Fingerprint)

	data, err := s.PlaylistFile()
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(t.TempDir(), "queue.m3u8")
	if err := os.WriteFile(saved, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), gone) {
		t.Fatal("a file this device does not have was saved by its path")
	}
	inputs, err := ReadPlaylistFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 3 {
		t.Fatalf("loaded %d items: %+v", len(inputs), inputs)
	}
	if link := inputs[0]; link.URL != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" || link.Label != "A song, with a comma" || link.Channel != "Someone" || link.DurationSeconds != 212 {
		t.Fatalf("link = %+v", link)
	}
	if file := inputs[1]; file.Source != film || file.Label != "The Film" {
		t.Fatalf("file = %+v", file)
	}
	if missing := inputs[2]; missing.Source != "" || missing.Media == nil || missing.Media.Fingerprint != goneMedia.Fingerprint || missing.Label != "Gone" {
		t.Fatalf("missing file = %+v", missing)
	}
	if err := s.SetPlaylist(inputs, nil); err != nil {
		t.Fatal(err)
	}
	loaded, _ := s.Snapshot()
	for index, item := range loaded.Playlist.Items {
		if item.Media == nil || item.Media.Fingerprint != snapshot.Playlist.Items[index].Media.Fingerprint {
			t.Fatalf("item %d came back as %+v", index, item)
		}
	}
}

// Playlists written by other programs load too: plain lists, relative
// paths, file URIs and #EXTINF titles; files that are not there are left
// out.
func TestOtherPlaylistsLoad(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"one.mkv", "two words.mp4"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	playlist := "\ufeff#EXTM3U\r\n#EXTINF:-1 tvg-id=\"x\",Episode One\r\none.mkv\r\n\r\nfile://" + filepath.ToSlash(filepath.Join(dir, "two words.mp4")) +
		"\r\nnot-here.mkv\r\n# a comment\r\nhttps://example.test/video.mp4\r\n"
	path := filepath.Join(dir, "list.m3u")
	if err := os.WriteFile(path, []byte(playlist), 0o600); err != nil {
		t.Fatal(err)
	}
	inputs, err := ReadPlaylistFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 3 {
		t.Fatalf("loaded %+v", inputs)
	}
	if inputs[0].Source != filepath.Join(dir, "one.mkv") || inputs[0].Label != "Episode One" || inputs[0].DurationSeconds != 0 {
		t.Fatalf("first = %+v", inputs[0])
	}
	if inputs[1].Source != filepath.Join(dir, "two words.mp4") {
		t.Fatalf("file URI = %+v", inputs[1])
	}
	if inputs[2].URL != "https://example.test/video.mp4" {
		t.Fatalf("link = %+v", inputs[2])
	}
	empty := filepath.Join(dir, "empty.m3u")
	if err := os.WriteFile(empty, []byte("#EXTM3U\nmissing.mkv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPlaylistFile(empty); err == nil {
		t.Fatal("a playlist with nothing to load was accepted")
	}
}
