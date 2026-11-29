package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pouya-Amiri/Faro/internal/player"
)

// A file chosen for a queue item although it is another file plays for its
// chooser in the item's place, while the room keeps seeing the item's own
// file: the chosen file is never reported, shared or published.
func TestForcedFilePlaysInPlaceOfTheItemForItsChooserOnly(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost", Room: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	viewer.autoOffer = false
	var players []*lifecyclePlayer
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) {
		mediaPlayer := newLifecyclePlayer()
		players = append(players, mediaPlayer)
		return mediaPlayer, nil
	}
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	for _, s := range []*Service{host, viewer} {
		if err := s.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "someone", Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	release, other := filepath.Join(dir, "film.1080p.mkv"), filepath.Join(dir, "film.other-release.mkv")
	for path, content := range map[string]string{release: "one release ", other: "another release "} {
		if err := os.WriteFile(path, []byte(strings.Repeat(content, 2000)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Film", Source: release}}, nil); err != nil {
		t.Fatal(err)
	}
	var itemID, fingerprint string
	waitFor(t, "the viewer did not receive the queue", func() bool {
		snapshot, err := viewer.Snapshot()
		if err != nil || len(snapshot.Playlist.Items) != 1 {
			return false
		}
		itemID, fingerprint = snapshot.Playlist.Items[0].ID, snapshot.Playlist.Items[0].Media.Fingerprint
		return true
	})
	if err := viewer.LocatePlaylistItem(itemID, other); err == nil {
		t.Fatal("a different file was located as the item's own")
	}
	if err := viewer.ForcePlaylistItemFile(itemID, other); err != nil {
		t.Fatal(err)
	}
	if !viewer.PlaylistAvailability()[itemID] {
		t.Fatal("the item is not playable from the chosen file")
	}
	if forced := viewer.ForcedPlaylistFiles(); forced[itemID] != filepath.Base(other) {
		t.Fatalf("forced files = %v", forced)
	}
	viewer.availabilityMu.Lock()
	reported := slices.Contains(viewer.availabilitySent, fingerprint)
	viewer.availabilityMu.Unlock()
	if reported {
		t.Fatal("the room was told the viewer has the item's file")
	}
	if err := viewer.OfferPlaylistStream(itemID); err == nil {
		t.Fatal("the chosen file was offered as the item")
	}
	if err := viewer.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the chosen file did not play", func() bool { return playerSource(viewer) == other })
	waitFor(t, "the room's media is not the item's", func() bool {
		snapshot, _ := host.Snapshot()
		for _, participant := range snapshot.Participants {
			if participant.Media != nil && participant.Media.Fingerprint != fingerprint {
				return false
			}
		}
		return true
	})
	if err := viewer.StopForcingPlaylistItemFile(itemID); err != nil {
		t.Fatal(err)
	}
	if viewer.PlaylistAvailability()[itemID] {
		t.Fatal("the chosen file was not forgotten")
	}
}
