package app

import (
	"errors"
	"math"
	"os"
	"path/filepath"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/mediaid"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
)

// A substitute is a file chosen to play for one queue item although it is
// another file, such as a different release of the same film. It plays for
// its chooser only: the room keeps seeing the item's own file, and the
// substitute is never shared, reported as available or published.
//
// Substitutes are kept by queue item, so two entries of the same file can
// play from different files, and they last as long as the room session.
type substitute struct {
	copy   localCopy
	timing SubstituteTiming
}

// SubstituteTiming lines a substitute's timeline up with the room's, for a
// file whose timeline differs from the item's: an extra or missing intro
// shifts it, and a copy converted to another frame rate (such as a 25 fps
// PAL release of a 23.976 fps film) runs at another speed. A position in
// the room maps to Speed × position + OffsetSeconds in the substitute.
type SubstituteTiming struct {
	// OffsetSeconds is positive when the substitute reaches the same scene
	// later than the item, for example because it has extra footage first.
	OffsetSeconds float64 `json:"offsetSeconds"`
	// Speed is how many seconds of the substitute pass per second of the
	// item; 0 means 1, the same speed.
	Speed float64 `json:"speed,omitempty"`
}

// Limits keep timings within what any real pair of releases needs.
const (
	maxSubstituteOffset = 6 * 60 * 60
	minSubstituteSpeed  = 0.5
	maxSubstituteSpeed  = 2
)

func (t SubstituteTiming) valid() error {
	if math.IsNaN(t.OffsetSeconds) || math.Abs(t.OffsetSeconds) > maxSubstituteOffset {
		return errors.New("the offset must be within six hours")
	}
	if math.IsNaN(t.Speed) || t.Speed != 0 && (t.Speed < minSubstituteSpeed || t.Speed > maxSubstituteSpeed) {
		return errors.New("the speed must be between half and twice the item's")
	}
	return nil
}

// timeline maps the room's timeline onto the media the player shows. Its
// zero value maps every position to itself, as for any media but a
// substitute with a timing.
type timeline struct {
	offset float64
	speed  float64
}

func timelineOf(timing SubstituteTiming) timeline {
	return timeline{offset: timing.OffsetSeconds, speed: timing.Speed}
}

func (t timeline) scale() float64 {
	if t.speed <= 0 {
		return 1
	}
	return t.speed
}

// toLocal is where position in the room is in the player's media. A room
// position before the media starts is its start.
func (t timeline) toLocal(position float64) float64 {
	return max(0, position*t.scale()+t.offset)
}

// toRoom is where position in the player's media is in the room.
func (t timeline) toRoom(position float64) float64 {
	return max(0, (position-t.offset)/t.scale())
}

// localRate is the speed the player plays at for the room's rate.
func (t timeline) localRate(rate float64) float64 { return rate * t.scale() }

// roomRate is the room's rate for the speed the player plays at.
func (t timeline) roomRate(rate float64) float64 { return rate / t.scale() }

// roomState expresses a player state on the room's timeline.
func (t timeline) roomState(state player.State) player.State {
	if t == (timeline{}) {
		return state
	}
	state.PositionSeconds = t.toRoom(state.PositionSeconds)
	state.Rate = t.roomRate(state.Rate)
	if state.DurationSeconds > 0 {
		state.DurationSeconds = t.toRoom(state.DurationSeconds)
	}
	chapters := make([]player.Chapter, len(state.Chapters))
	for index, chapter := range state.Chapters {
		chapter.StartSeconds = t.toRoom(chapter.StartSeconds)
		chapters[index] = chapter
	}
	state.Chapters = chapters
	return state
}

// currentTimeline returns the mapping of what the player shows now.
func (s *Service) currentTimeline() timeline {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.timeline
}

// substituteFor returns the substitute chosen for a queue item if its file
// is still there and unchanged.
func (s *Service) substituteFor(itemID string) (substitute, bool) {
	if itemID == "" {
		return substitute{}, false
	}
	s.mu.RLock()
	chosen, ok := s.substitutes[itemID]
	s.mu.RUnlock()
	if !ok || !chosen.copy.unchanged() {
		return substitute{}, false
	}
	return chosen, true
}

// substituteItem returns the queue item a substitute at path plays for, so
// the player showing it is announced as that item.
func (s *Service) substituteItem(client *faroclient.Client, path string) (protocol.PlaylistItem, bool) {
	s.mu.RLock()
	itemIDs := make(map[string]bool)
	for itemID, chosen := range s.substitutes {
		if chosen.copy.path == path {
			itemIDs[itemID] = true
		}
	}
	s.mu.RUnlock()
	// The selected item is the one a player shows, should two items have
	// the same substitute.
	playlist := client.Snapshot().Playlist
	if item, ok := selectedPlaylistItem(playlist); ok && itemIDs[item.ID] && item.Media != nil {
		return item, true
	}
	for _, item := range playlist.Items {
		if itemIDs[item.ID] && item.Media != nil {
			return item, true
		}
	}
	return protocol.PlaylistItem{}, false
}

// SetSubstitute plays source for a queue item although it is not the
// item's file. The player follows the room in it like in any copy, through
// timing when the two timelines differ. A file that does match is located
// as the item's own instead.
func (s *Service) SetSubstitute(itemID, source string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	item, ok := playlistItemByID(client.Snapshot().Playlist, itemID)
	if !ok || item.Media == nil || item.URL != "" || item.Media.Fingerprint == "" {
		return errors.New("only a file in the queue can be played from another file")
	}
	identity, err := mediaid.Inspect(source, item.Label, item.Media.DurationSeconds)
	if err != nil {
		return err
	}
	if identity.Path == "" {
		return errors.New("choose a file on this device")
	}
	if identity.Media.Fingerprint == item.Media.Fingerprint {
		return s.LocatePlaylistItem(itemID, source)
	}
	if s.localSource(item.Media.Fingerprint) != "" {
		return errors.New("this device has the item's own file, which plays instead")
	}
	copy, err := statCopy(identity.Path)
	if err != nil {
		return errors.New("choose a file on this device")
	}
	s.mu.Lock()
	previous := s.substitutes[itemID]
	s.substitutes[itemID] = substitute{copy: copy, timing: previous.timing}
	s.mu.Unlock()
	s.reloadItem(client, item)
	return nil
}

// RemoveSubstitute stops playing a substitute for a queue item. If it is
// playing, the item reloads from its own file or a friend's, or stops.
func (s *Service) RemoveSubstitute(itemID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	s.mu.Lock()
	_, chosen := s.substitutes[itemID]
	delete(s.substitutes, itemID)
	s.mu.Unlock()
	if !chosen {
		return nil
	}
	if item, ok := playlistItemByID(client.Snapshot().Playlist, itemID); ok {
		s.reloadItem(client, item)
	}
	return nil
}

// SetSubstituteTiming lines a substitute's timeline up with the item's. A
// substitute that is playing moves to the new place at once.
func (s *Service) SetSubstituteTiming(itemID string, timing SubstituteTiming) error {
	if err := timing.valid(); err != nil {
		return err
	}
	if timing.Speed == 1 {
		timing.Speed = 0
	}
	s.mu.Lock()
	chosen, ok := s.substitutes[itemID]
	if !ok {
		s.mu.Unlock()
		return errors.New("this item does not play from another file")
	}
	chosen.timing = timing
	s.substitutes[itemID] = chosen
	playing := s.selectedItem == itemID && s.substituting
	if playing {
		s.timeline = timelineOf(timing)
	}
	client, controller := s.client, s.sync
	s.mu.Unlock()
	if playing && client != nil && controller != nil {
		// The player jumps to where the room is on the new timeline.
		if err := s.applyRemote(s.root, client.Snapshot().Playback, true); err != nil {
			return err
		}
	}
	return nil
}

// SubstituteInfo describes a queue item's substitute for the page.
type SubstituteInfo struct {
	Name   string           `json:"name"`
	Timing SubstituteTiming `json:"timing"`
}

// Substitutes describes, by queue item ID, the substitutes in effect: the
// ones whose file is still there, for items this device has no copy of.
func (s *Service) Substitutes() map[string]SubstituteInfo {
	result := make(map[string]SubstituteInfo)
	client, err := s.connected()
	if err != nil {
		return result
	}
	for _, item := range client.Snapshot().Playlist.Items {
		if item.Media == nil || s.localSource(item.Media.Fingerprint) != "" {
			continue
		}
		if chosen, ok := s.substituteFor(item.ID); ok {
			result[item.ID] = SubstituteInfo{Name: filepath.Base(chosen.copy.path), Timing: chosen.timing}
		}
	}
	return result
}

// reloadItem makes a queue item play from what now plays it, if it is the
// one selected: a substitute chosen or dropped, or a copy located.
func (s *Service) reloadItem(client *faroclient.Client, item protocol.PlaylistItem) {
	s.mu.Lock()
	reload := s.client == client && s.selectedItem == item.ID
	if reload {
		s.selectedItem, s.selectedItemIdentity = "", ""
	}
	sessionCtx := s.sessionCtx
	s.mu.Unlock()
	s.PlaylistAvailability()
	if sessionCtx == nil {
		return
	}
	if reload {
		// What showed the item no longer does: let go of it, so the new
		// source, a friend's stream or nothing at all takes its place.
		s.stopSelectedPlayback(client, "")
	}
	// A stream gives way to a file that now plays the item here, and one
	// starts for an item nothing here plays any more.
	s.reconcilePlaylistStreams(sessionCtx, client)
	s.applySelectedPlaylist(sessionCtx, client)
}

func playlistItemByID(playlist protocol.Playlist, itemID string) (protocol.PlaylistItem, bool) {
	for _, item := range playlist.Items {
		if item.ID == itemID {
			return item, true
		}
	}
	return protocol.PlaylistItem{}, false
}

// statCopy records a regular file with its size and modification time, to
// tell later whether it is still the same file.
func statCopy(path string) (localCopy, error) {
	info, err := os.Stat(path)
	if err != nil {
		return localCopy{}, err
	}
	if !info.Mode().IsRegular() {
		return localCopy{}, errors.New("not a regular file")
	}
	return localCopy{path: path, size: info.Size(), modified: info.ModTime()}, nil
}

// unchanged reports whether the file is still where it was, as it was.
func (c localCopy) unchanged() bool {
	info, err := os.Stat(c.path)
	return err == nil && info.Mode().IsRegular() && info.Size() == c.size && info.ModTime().Equal(c.modified)
}
