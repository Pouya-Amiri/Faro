package app

import (
	"context"
	"fmt"
	"math"
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
)

// EndOfFile is what happens when the media plays to its end.
type EndOfFile string

const (
	// EndStop unloads the media; the player waits for what plays next.
	EndStop EndOfFile = "stop"
	// EndPause keeps the last frame and pauses the room there.
	EndPause EndOfFile = "pause"
	// EndNext plays the next queue item.
	EndNext EndOfFile = "next"
	// EndReplay plays the item again from the start.
	EndReplay EndOfFile = "replay"
	// EndClose closes the player, as if its window was closed, without
	// pausing the room.
	EndClose EndOfFile = "close"
)

func (action EndOfFile) valid() bool {
	switch action {
	case EndStop, EndPause, EndNext, EndReplay, EndClose:
		return true
	}
	return false
}

// holds reports whether the player keeps the last frame for action: to show
// it paused, and to move on from it without unloading in between.
func (action EndOfFile) holds() bool {
	return action == EndPause || action == EndNext || action == EndReplay
}

// SetEndOfFile chooses what happens when the media plays to its end. Moving
// the room (pausing it, playing the next item or the same one again) is up
// to whoever controls playback, so it happens when the first of them gets
// there; for anyone else the player stays on the last frame.
func (s *Service) SetEndOfFile(action EndOfFile) error {
	if action == "" {
		action = EndStop
	}
	if !action.valid() {
		return fmt.Errorf("unknown end of file behavior %q", action)
	}
	s.mu.Lock()
	s.endOfFile = action
	mediaPlayer := s.player
	s.mu.Unlock()
	if mediaPlayer != nil {
		s.applyEndHold(mediaPlayer)
	}
	return nil
}

func (s *Service) endOfFileAction() EndOfFile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.endOfFile == "" {
		return EndStop
	}
	return s.endOfFile
}

// applyEndHold tells mediaPlayer whether to keep the last frame at the end.
// A player that cannot unloads the media, as when stopping.
func (s *Service) applyEndHold(mediaPlayer player.Player) {
	holder, ok := mediaPlayer.(player.EndHolder)
	hold := s.endOfFileAction().holds()
	held := false
	if ok {
		ctx, cancel := context.WithTimeout(s.root, 3*time.Second)
		err := holder.HoldAtEnd(ctx, hold)
		cancel()
		if err != nil && hold {
			s.log("player: cannot stay on the last frame: %v", err)
		}
		held = err == nil && hold
	}
	s.mu.Lock()
	if s.player == mediaPlayer {
		s.endHeld = held
	}
	s.mu.Unlock()
}

// endPause reports whether a pause observed from previous to current is the
// player stopping at the end of the media rather than the user pausing.
func endPause(previous, current player.State) bool {
	if !current.Paused || previous.Paused {
		return false
	}
	return current.Ended || current.DurationSeconds > 0 && current.PositionSeconds >= current.DurationSeconds-.25
}

// handleEnded carries out the end of file behavior for media that
// mediaPlayer played to its end.
func (s *Service) handleEnded(client *faroclient.Client, mediaPlayer player.Player, state player.State) {
	action := s.endOfFileAction()
	s.mu.RLock()
	current := s.client == client && s.player == mediaPlayer && s.currentSource != "" && !s.openingMedia
	live, held := s.currentLive, s.endHeld
	s.mu.RUnlock()
	if !current || live || action == EndStop {
		return
	}
	if action == EndClose {
		s.closePlayerAtEnd(mediaPlayer)
		return
	}
	snapshot := localClockSnapshot(client)
	if !canControlPlayback(snapshot) || snapshot.Playback.Paused {
		// Moving the room is for those who control it; the room may also
		// have been paused or moved on already.
		return
	}
	revision := snapshot.Playback.Revision
	var err error
	switch action {
	case EndPause:
		err = client.SetPlayback(protocol.PlaybackSet{
			PositionSeconds: math.Max(0, state.DurationSeconds), Paused: true,
			Rate: normalizedRate(snapshot.Playback.Rate), BaseRevision: &revision,
		})
	case EndReplay:
		err = client.SetPlayback(protocol.PlaybackSet{
			PositionSeconds: 0, Paused: false, Rate: normalizedRate(snapshot.Playback.Rate),
			Seek: true, BaseRevision: &revision,
		})
		if err == nil && !held {
			// The player let go of the media at the end: open it again.
			s.reopenSelection(client)
		}
	case EndNext:
		err = s.playNextAfterEnd(client, snapshot, revision)
	}
	if err = s.dropConflict(client, err); err != nil {
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "end_of_file", Message: err.Error()}})
	}
}

// playNextAfterEnd selects the queue item after the selected one and starts
// the room on it, provided playback is still at revision.
func (s *Service) playNextAfterEnd(client *faroclient.Client, snapshot protocol.Snapshot, revision uint64) error {
	playlist := snapshot.Playlist
	if playlist.Selected < 0 || playlist.Selected+1 >= len(playlist.Items) {
		// The queue is over: the player waits on the last frame.
		return nil
	}
	next := playlist.Items[playlist.Selected+1]
	if err := client.SelectPlaylist(protocol.PlaylistSelect{Index: playlist.Selected + 1, ItemID: next.ID, PlaybackRevision: &revision}); err != nil {
		return err
	}
	selected := client.Snapshot()
	if item, ok := selectedPlaylistItem(selected.Playlist); !ok || item.ID != next.ID {
		return nil
	}
	started := selected.Playback.Revision
	return s.setPaused(false, true, &started)
}

// reopenSelection loads the selected item again, from where the room is.
func (s *Service) reopenSelection(client *faroclient.Client) {
	s.mu.Lock()
	s.selectedItem, s.selectedItemIdentity = "", ""
	sessionCtx := s.sessionCtx
	s.mu.Unlock()
	if sessionCtx != nil {
		s.startSelectedPlaylist(sessionCtx, client)
	}
}

// closePlayerAtEnd closes the player as if its window was closed: it stays
// closed until something is played, but the room plays on.
func (s *Service) closePlayerAtEnd(mediaPlayer player.Player) {
	s.releasePlayer(mediaPlayer, "", false)
	s.mu.Lock()
	if s.player == nil {
		s.playerDismissed = true
		s.playerCloseGeneration++
	}
	s.mu.Unlock()
	s.log("player: closed at the end of the media")
}

// pastTheEnd reports whether the player is at the last frame and the room, at
// position now, is there or beyond: there is nothing to follow then. Ended
// alone can miss it, since asking a held player to play may clear it.
func pastTheEnd(state player.State, position float64) bool {
	return state.DurationSeconds > 0 && position >= state.DurationSeconds-1 &&
		(state.Ended || state.PositionSeconds >= state.DurationSeconds-.25)
}
