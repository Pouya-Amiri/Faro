package app

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pouya-Amiri/Faro/internal/player"
)

// A substitute plays for its chooser in the item's place, on the item's
// timeline through its timing, while the room keeps seeing the item's own
// file: the substitute is never reported, shared or published. Removing it
// stops it playing.
func TestSubstitutePlaysInPlaceOfTheItemForItsChooserOnly(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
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
	if err := viewer.SetSubstitute(itemID, other); err != nil {
		t.Fatal(err)
	}
	if !viewer.PlaylistAvailability()[itemID] {
		t.Fatal("the item is not playable from the chosen file")
	}
	if substitutes := viewer.Substitutes(); substitutes[itemID].Name != filepath.Base(other) {
		t.Fatalf("substitutes = %v", substitutes)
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
	// The substitute starts 30 seconds later and runs at 25/23.976 speed.
	speed := 25 / 23.976
	if err := host.Seek(100); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the viewer did not follow the seek", func() bool {
		snapshot, err := viewer.Snapshot()
		return err == nil && snapshot.Playback.PositionSeconds >= 99
	})
	if err := viewer.SetSubstituteTiming(itemID, SubstituteTiming{OffsetSeconds: 30, Speed: speed}); err != nil {
		t.Fatal(err)
	}
	raw := func() player.State {
		state, _ := players[len(players)-1].State(context.Background())
		return state
	}
	waitFor(t, "the substitute did not move to the room's place on its timeline", func() bool {
		return math.Abs(raw().PositionSeconds-(100*speed+30)) < 1
	})
	if rate := raw().Rate; math.Abs(rate-speed) > .001 {
		t.Fatalf("the substitute plays at %v, want %v", rate, speed)
	}
	if err := viewer.SetSubstituteTiming(itemID, SubstituteTiming{Speed: 3}); err == nil {
		t.Fatal("an impossible speed was accepted")
	}
	if err := viewer.RemoveSubstitute(itemID); err != nil {
		t.Fatal(err)
	}
	if viewer.PlaylistAvailability()[itemID] {
		t.Fatal("the substitute was not forgotten")
	}
	waitFor(t, "the substitute kept playing after it was removed", func() bool { return playerSource(viewer) != other })
}

func TestSubstituteTimelineMapsBothWays(t *testing.T) {
	mapping := timelineOf(SubstituteTiming{OffsetSeconds: -12, Speed: 2})
	if got := mapping.toLocal(100); got != 188 {
		t.Fatalf("toLocal(100) = %v", got)
	}
	if got := mapping.toRoom(188); got != 100 {
		t.Fatalf("toRoom(188) = %v", got)
	}
	if got := mapping.toLocal(2); got != 0 {
		t.Fatalf("a room position before the substitute starts maps to %v", got)
	}
	state := mapping.roomState(player.State{PositionSeconds: 188, Rate: 2, DurationSeconds: 388, Chapters: []player.Chapter{{StartSeconds: 28}}})
	if state.PositionSeconds != 100 || state.Rate != 1 || state.DurationSeconds != 200 || state.Chapters[0].StartSeconds != 20 {
		t.Fatalf("room state = %+v", state)
	}
	if (timeline{}).toLocal(42) != 42 {
		t.Fatal("the zero timeline is not the identity")
	}
}
