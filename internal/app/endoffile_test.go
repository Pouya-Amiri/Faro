package app

import (
	"context"
	"testing"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/player"
)

// endingRoom plays the first of two links in a room of one, sets action
// and lets the first link play to its end.
func endingRoom(t *testing.T, action EndOfFile) (*Service, *lifecyclePlayer, []string) {
	t.Helper()
	s, current := liveRoom(t, nil)
	if err := s.SetEndOfFile(action); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlaylist([]PlaylistInput{{URL: "https://example.test/one.mp4", Label: "one"}, {URL: "https://example.test/two.mp4", Label: "two"}}, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := s.Snapshot()
	ids := []string{snapshot.Playlist.Items[0].ID, snapshot.Playlist.Items[1].ID}
	if err := s.PlayPlaylistItem(0, ids[0]); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first item did not start", func() bool {
		snapshot, _ := s.Snapshot()
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.selectedItem == ids[0] && !s.openingMedia && !snapshot.Playback.Paused
	})
	// Simulate reaching the end on the room clock too. Otherwise the sync
	// loop can legitimately pull the fake player back to the start.
	if err := s.Seek(119.9); err != nil {
		t.Fatal(err)
	}
	mediaPlayer := current()
	mediaPlayer.mu.Lock()
	mediaPlayer.state.PositionSeconds, mediaPlayer.state.Paused, mediaPlayer.state.Ended = 120, true, action.holds()
	state := mediaPlayer.state
	mediaPlayer.mu.Unlock()
	mediaPlayer.events <- player.Event{Kind: player.EventEnded, State: state}
	return s, mediaPlayer, ids
}

func TestTheEndOfAFileStopsByDefault(t *testing.T) {
	s, _, ids := endingRoom(t, "")
	time.Sleep(150 * time.Millisecond)
	snapshot, _ := s.Snapshot()
	if item, _ := selectedPlaylistItem(snapshot.Playlist); item.ID != ids[0] || snapshot.Playback.Paused {
		t.Fatalf("the room moved at the end: %+v", snapshot.Playback)
	}
}

func TestTheEndOfAFilePlaysTheNextItem(t *testing.T) {
	s, _, ids := endingRoom(t, EndNext)
	waitFor(t, "the next item did not start", func() bool {
		snapshot, _ := s.Snapshot()
		item, ok := selectedPlaylistItem(snapshot.Playlist)
		return ok && item.ID == ids[1] && !snapshot.Playback.Paused
	})
}

func TestTheEndOfAFilePausesTheRoomOnTheLastFrame(t *testing.T) {
	s, mediaPlayer, _ := endingRoom(t, EndPause)
	waitFor(t, "the room did not pause at the end", func() bool {
		snapshot, _ := s.Snapshot()
		return snapshot.Playback.Paused && snapshot.Playback.PositionSeconds >= 119
	})
	if state, _ := mediaPlayer.State(context.Background()); !state.Paused || state.Source == "" {
		t.Fatal("the player did not stay on the last frame")
	}
}

func TestTheEndOfAFileReplaysIt(t *testing.T) {
	s, _, ids := endingRoom(t, EndReplay)
	waitFor(t, "the item did not start again", func() bool {
		snapshot, _ := s.Snapshot()
		item, _ := selectedPlaylistItem(snapshot.Playlist)
		return item.ID == ids[0] && !snapshot.Playback.Paused && snapshot.Playback.Seek && snapshot.Playback.PositionSeconds < 5
	})
}

func TestTheEndOfAFileClosesThePlayerButNotTheRoom(t *testing.T) {
	s, _, _ := endingRoom(t, EndClose)
	waitFor(t, "the player did not close", func() bool { return !s.PlayerOpen() })
	snapshot, _ := s.Snapshot()
	if snapshot.Playback.Paused {
		t.Fatal("closing the player at the end paused the room")
	}
	s.mu.RLock()
	dismissed := s.playerDismissed
	s.mu.RUnlock()
	if !dismissed {
		t.Fatal("the player closed at the end would reopen on its own")
	}
}

func TestTheEndPauseIsNotTheUsersPause(t *testing.T) {
	playing := player.State{Source: "a", PositionSeconds: 119.9, DurationSeconds: 120, Rate: 1, ObservedAt: time.Now()}
	ended := playing
	ended.Paused, ended.Ended = true, true
	if !endPause(playing, ended) {
		t.Fatal("stopping at the end was taken for a pause")
	}
	early := playing
	early.PositionSeconds = 30
	paused := early
	paused.Paused = true
	if endPause(early, paused) {
		t.Fatal("a pause in the middle was taken for the end")
	}
}
