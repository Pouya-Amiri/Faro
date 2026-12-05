package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/mediaid"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

// mediaOperationTimeout bounds one attempt to load media into the player,
// including resolving a URL.
const mediaOperationTimeout = 90 * time.Second

// mediaLoad is one attempt to put a source in the player. Starting a load
// supersedes the previous one: its context is cancelled, so it stops at its
// next step, and it can no longer commit. Loads run one at a time under
// mediaLoadMu, but a superseded one gives way promptly instead of making the
// next selection wait for it.
//
// What the player shows is versioned separately by Service.mediaGen, which
// advances whenever a load commits or the shown media goes away (the player
// closed, the file ended, the stream it played was retired). Media is
// published under the generation it belongs to, so only the latest change
// reaches the room.
type mediaLoad struct {
	key    string // what it loads, to recognize a duplicate request
	ctx    context.Context
	cancel context.CancelFunc
	// done is guarded by Service.mu; transition belongs to the goroutine
	// running the load.
	done       bool
	transition bool
	// finished is closed once the load ends.
	finished chan struct{}
	// timeline maps the room's timeline onto the media it loads, which is
	// a substitute when substitute is set.
	timeline   timeline
	substitute bool
}

// beginLoad starts a load for key, superseding the load in progress. It
// returns nil when a load for the same key is already in progress, so a
// repeated room event does not restart it.
func (s *Service) beginLoad(parent context.Context, key string) *mediaLoad {
	ctx, cancel := context.WithTimeout(parent, mediaOperationTimeout)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.load != nil && !s.load.done && s.load.key == key && s.load.ctx.Err() == nil {
		cancel()
		return nil
	}
	if s.load != nil {
		s.load.cancel()
	}
	s.load = &mediaLoad{key: key, ctx: ctx, cancel: cancel, finished: make(chan struct{})}
	return s.load
}

// awaitLoad returns once the load in progress, if any, has ended.
func (s *Service) awaitLoad() {
	s.mu.RLock()
	load := s.load
	s.mu.RUnlock()
	if load != nil {
		// A load that was superseded or timed out is over for its callers
		// even while its goroutine winds down.
		select {
		case <-load.finished:
		case <-load.ctx.Done():
		}
	}
}

// superseded reports whether a newer load replaced load.
func (s *Service) superseded(load *mediaLoad) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.load != load
}

// cancelLoadLocked stops the load in progress, for a player that went away.
func (s *Service) cancelLoadLocked() {
	if s.load != nil {
		s.load.cancel()
	}
}

// endLoad releases a load. The caller still holds mediaLoadMu, so an
// unfinished media transition is ended before the next load can start one.
func (s *Service) endLoad(load *mediaLoad) {
	load.cancel()
	if load.transition {
		load.transition = false
		s.endMediaTransition()
	}
	s.mu.Lock()
	if !load.done {
		load.done = true
		close(load.finished)
	}
	s.mu.Unlock()
}

// loadOwnsPlayerLocked reports whether load may still commit: no newer load
// superseded it, and the session and player it loaded into are current.
func (s *Service) loadOwnsPlayerLocked(load *mediaLoad, client *faroclient.Client, mediaPlayer player.Player) bool {
	return load.ctx.Err() == nil && s.load == load && s.client == client && s.player == mediaPlayer
}

// invalidateMediaLocked records that the player no longer shows what was
// last committed: the player closed, the file ended, or the stream it
// played was retired. The selection is cleared so that playing the item
// again reloads it. A load in progress is newer than what went away and is
// left alone. It returns the new media generation.
func (s *Service) invalidateMediaLocked() uint64 {
	s.mediaGen++
	s.currentLive = false
	s.stopLiveChatLocked()
	s.selectedItem, s.selectedItemIdentity = "", ""
	s.currentSource, s.currentPlayerSource = "", ""
	s.timeline, s.substituting = timeline{}, false
	s.sponsorSegments, s.lastSponsorEnd = nil, 0
	s.setYouTubePlayingLocked(nil)
	return s.mediaGen
}

// setYouTubePlayingLocked records the quality of the YouTube link the player
// shows, nil when it shows none, and tells the page.
func (s *Service) setYouTubePlayingLocked(playing *YouTubePlaying) {
	if playing == nil && s.youtubePlaying == nil {
		return
	}
	s.youtubePlaying = playing
	event := Event{Kind: "youtube", YouTube: &YouTubePlaying{}}
	if playing != nil {
		copied := *playing
		event.YouTube = &copied
	}
	// The page is told outside the lock held here.
	go s.sink(event)
}

// YouTubePlaying returns the quality of the YouTube link the player shows.
func (s *Service) YouTubePlaying() YouTubePlaying {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.youtubePlaying == nil {
		return YouTubePlaying{}
	}
	return *s.youtubePlaying
}

// publishMedia tells the room what this participant's player shows. gen is
// the media generation the information belongs to: once anything newer has
// been loaded or the player's media was invalidated, it is dropped, so an
// abandoned load can never overwrite newer state. Publications are
// serialized, so the room receives them in generation order, and repeating
// what was already announced sends nothing.
func (s *Service) publishMedia(client *faroclient.Client, gen uint64, media *protocol.Media) error {
	s.mediaPublishMu.Lock()
	defer s.mediaPublishMu.Unlock()
	s.mu.RLock()
	current := s.client == client && s.mediaGen == gen
	repeated := s.published.client == client && s.published.gen == gen && sameMedia(s.published.media, media)
	s.mu.RUnlock()
	if !current || repeated {
		return nil
	}
	if err := client.SetMedia(protocol.MediaSet{Media: media}); err != nil {
		return err
	}
	s.mu.Lock()
	if s.mediaGen == gen {
		s.published = publishedMedia{client: client, gen: gen, media: cloneStreamMedia(media)}
	}
	s.mu.Unlock()
	return nil
}

func sameMedia(a, b *protocol.Media) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// loadResult is what loadSource put in the player.
type loadResult struct {
	source       string // the logical source: a path, gateway URL or video page URL
	playerSource string // what the player reports, such as a resolved CDN URL
	info         youtube.Info
	state        player.State
}

// loadSource opens source in mediaPlayer for load and moves it to the room's
// position and rate. It starts the media transition that finishLoad ends.
// If the load fails while it is still the newest, the selection is cleared:
// opening may already have unloaded what was playing, so playing that again
// must reload it.
func (s *Service) loadSource(load *mediaLoad, client *faroclient.Client, mediaPlayer player.Player, source string) (loadResult, error) {
	s.beginMediaTransition()
	load.transition = true
	s.mu.Lock()
	if s.load == load {
		// Events of the media being opened are on its own timeline.
		s.timeline, s.substituting = load.timeline, load.substitute
		s.lastPlayer = player.State{}
	}
	s.mu.Unlock()
	result, err := s.openSource(load, client, mediaPlayer, source)
	if err != nil {
		s.mu.Lock()
		if s.load == load && s.player == mediaPlayer {
			s.selectedItem, s.selectedItemIdentity = "", ""
			s.currentSource, s.currentPlayerSource = "", ""
		}
		s.mu.Unlock()
	}
	return result, err
}

func (s *Service) openSource(load *mediaLoad, client *faroclient.Client, mediaPlayer player.Player, source string) (loadResult, error) {
	info, playerSource, err := s.openPlayerSource(load.ctx, mediaPlayer, source)
	if err != nil {
		return loadResult{}, err
	}
	// A live broadcast may never report a fixed duration; once it is open
	// there is nothing to wait for.
	state, err := s.waitForPlayerMedia(load.ctx, mediaPlayer, info.Duration > 0 || info.Live)
	if err != nil {
		return loadResult{}, err
	}
	if info.Live {
		// Positions in a live broadcast depend on when each viewer joined, so
		// the room's position means nothing here; play at normal speed from
		// where the player starts.
		_ = mediaPlayer.SetRate(load.ctx, 1)
	} else {
		playback := localClockSnapshot(client).Playback
		_ = mediaPlayer.Seek(load.ctx, load.timeline.toLocal(playback.PositionSeconds))
		_ = mediaPlayer.SetRate(load.ctx, load.timeline.localRate(normalizedRate(playback.Rate)))
	}
	if err := load.ctx.Err(); err != nil {
		return loadResult{}, err
	}
	if playerSource == "" {
		playerSource = source
	}
	return loadResult{source: source, playerSource: playerSource, info: info, state: state}, nil
}

// commitSourceLocked records a committed load's source as what the player
// shows and returns the media generation to publish it under.
func (s *Service) commitSourceLocked(result loadResult) uint64 {
	s.currentSource, s.currentPlayerSource = result.source, result.playerSource
	s.sponsorSegments = append([]youtube.Segment(nil), result.info.Segments...)
	s.lastSponsorEnd = 0
	s.mediaGen++
	s.currentLive = result.info.Live
	if youtube.IsURL(result.source) {
		s.setYouTubePlayingLocked(&YouTubePlaying{Source: result.source, Quality: result.info.Selected})
	} else {
		s.setYouTubePlayingLocked(nil)
	}
	if result.info.Live && youtube.IsURL(result.source) {
		s.followLiveChatLocked(result.source)
	} else {
		s.stopLiveChatLocked()
	}
	return s.mediaGen
}

// finishLoad ends a committed load's media transition: the player takes the
// newest pause state and publish, if given, announces it atomically with
// queued local controls.
func (s *Service) finishLoad(load *mediaLoad, mediaPlayer player.Player, fallbackPaused bool, publish func(bool) error) (bool, error) {
	load.transition = false
	return s.finishMediaTransition(load.ctx, mediaPlayer, fallbackPaused, publish)
}

// applySelectedPlaylist makes the player show the room's selected queue item
// and returns once it is loaded (or nothing needs loading).
func (s *Service) applySelectedPlaylist(ctx context.Context, client *faroclient.Client) {
	if plan, ok := s.planSelectedLoad(ctx, client); ok {
		s.loadSelectedItem(client, plan)
	}
}

// startSelectedPlaylist is applySelectedPlaylist for room events: the load
// runs in the background, so the next event can supersede a slow one.
func (s *Service) startSelectedPlaylist(ctx context.Context, client *faroclient.Client) {
	if plan, ok := s.planSelectedLoad(ctx, client); ok {
		go s.loadSelectedItem(client, plan)
	}
}

// selectedLoad is a decision to load a queue item.
type selectedLoad struct {
	load     *mediaLoad
	item     protocol.PlaylistItem
	identity string
	source   string
}

// planSelectedLoad decides what the selection needs and, when that is a
// load, starts it, superseding any other. Decisions are serialized and each
// reads the latest selection, so an older decision can never supersede a
// newer one.
func (s *Service) planSelectedLoad(ctx context.Context, client *faroclient.Client) (selectedLoad, bool) {
	s.selectionMu.Lock()
	defer s.selectionMu.Unlock()
	if ctx.Err() != nil {
		return selectedLoad{}, false
	}
	s.mu.RLock()
	current := s.client == client
	s.mu.RUnlock()
	if !current {
		return selectedLoad{}, false
	}
	item, ok := selectedPlaylistItem(client.Snapshot().Playlist)
	if !ok {
		s.stopSelectedPlayback(client, "")
		return selectedLoad{}, false
	}
	identity := playlistItemIdentity(item)
	s.mu.RLock()
	selected := item.ID == s.selectedItem && identity == s.selectedItemIdentity
	s.mu.RUnlock()
	if selected {
		return selectedLoad{}, false
	}
	source := s.itemSource(item)
	if source.location == "" {
		s.stopSelectedPlayback(client, item.ID)
		// Someone who has the file shares it (or is about to), and the stream
		// starts on its own; only a file nobody can provide is an error.
		fingerprint := ""
		if item.Media != nil {
			fingerprint = item.Media.Fingerprint
		}
		if !(s.StreamingAvailable() && awaitingSharedCopy(client.Snapshot(), fingerprint)) {
			s.sink(Event{Kind: "error", Error: &protocol.Error{
				Code: "media_missing", Message: fmt.Sprintf("Locate a local copy of %q before playing it", item.Label),
			}})
		}
		return selectedLoad{}, false
	}
	s.mu.RLock()
	dismissed := s.player == nil && s.playerDismissed
	s.mu.RUnlock()
	if dismissed {
		// The player was closed: it stays closed until someone plays.
		return selectedLoad{}, false
	}
	load := s.beginLoad(ctx, "item:"+item.ID+"|"+identity)
	if load == nil {
		return selectedLoad{}, false
	}
	load.timeline, load.substitute = source.timeline, source.substitute
	return selectedLoad{load: load, item: item, identity: identity, source: source.location}, true
}

func (s *Service) loadSelectedItem(client *faroclient.Client, plan selectedLoad) {
	load, item, identity, source := plan.load, plan.item, plan.identity, plan.source
	s.mediaLoadMu.Lock()
	defer s.mediaLoadMu.Unlock()
	defer s.endLoad(load)
	if load.ctx.Err() != nil {
		return
	}
	_, mediaPlayer, err := s.ensurePlayer(playerStartAutomatic)
	if err != nil {
		if !errors.Is(err, errPlayerDismissed) {
			s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "open_player", Message: err.Error()}})
		}
		return
	}
	result, err := s.loadSource(load, client, mediaPlayer, source)
	if err != nil {
		if load.ctx.Err() == nil {
			s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "open_media", Message: err.Error()}})
		}
		return
	}
	media := cloneStreamMedia(item.Media)
	if media == nil {
		media, _ = s.identifyAndRemember(source, item.Label, firstPositive(result.info.Duration, result.state.DurationSeconds))
	}
	if media != nil && !load.substitute {
		// What the player found out about the item's own media is news;
		// a substitute's is not the item's.
		if result.info.Title != "" {
			media.Title = result.info.Title
		}
		if duration := firstPositive(result.info.Duration, result.state.DurationSeconds); duration > 0 {
			media.DurationSeconds = duration
		}
		media.Live = result.info.Live
	}
	s.mu.Lock()
	latest, ok := selectedPlaylistItem(client.Snapshot().Playlist)
	if !s.loadOwnsPlayerLocked(load, client, mediaPlayer) || !ok || latest.ID != item.ID || playlistItemIdentity(latest) != identity {
		// A newer selection supersedes this load and takes over the player.
		s.mu.Unlock()
		return
	}
	gen := s.commitSourceLocked(result)
	s.selectedItem, s.selectedItemIdentity = item.ID, identity
	s.manualSource = ""
	s.mu.Unlock()
	if media != nil {
		_ = s.publishMedia(client, gen, media)
		if youtube.IsURL(source) {
			// Friends resolve the link themselves; a Play pressed meanwhile
			// starts the room once they have it open too.
			s.waitForFriendsToOpen(load.ctx, client, item.ID, media.Fingerprint)
		}
	}
	// Playback may have changed while loading (notably when Pause is pressed
	// just after a wheel spin). Re-read the authoritative state at the last
	// possible moment and finish atomically with queued local controls.
	paused, publish := localClockSnapshot(client).Playback.Paused, (func(bool) error)(nil)
	if revision, ok := s.takePendingResume(client, item.ID); ok {
		// Play was pressed while the item was opening: the room starts now,
		// from where it was paused, the beginning of the item, unless
		// someone changed playback meanwhile.
		paused = false
		publish = func(finalPaused bool) error {
			return s.dropConflict(client, publishPausedFrom(client, finalPaused, &revision))
		}
	}
	if _, err := s.finishLoad(load, mediaPlayer, paused, publish); err != nil {
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "player_sync", Message: err.Error()}})
	}
}

// stopSelectedPlayback retires what the player shows for a queue item other
// than selectedID ("" when nothing is selected), which has no local copy to
// play: a committed item, or one still loading. Media opened outside the
// queue is left alone, and so is a stream taking over the player for the
// selection.
func (s *Service) stopSelectedPlayback(client *faroclient.Client, selectedID string) {
	s.mu.Lock()
	if s.client != client {
		s.mu.Unlock()
		return
	}
	load := s.load
	inProgress := load != nil && !load.done && load.ctx.Err() == nil
	if inProgress && strings.HasPrefix(load.key, "stream:") {
		s.mu.Unlock()
		return
	}
	staleLoad := inProgress && strings.HasPrefix(load.key, "item:") && !strings.HasPrefix(load.key, "item:"+selectedID+"|")
	if staleLoad {
		load.cancel()
	}
	mediaPlayer := s.player
	release := mediaPlayer != nil && (staleLoad || s.selectedItem != "" && s.selectedItem != selectedID)
	s.mu.Unlock()
	if release {
		s.releasePlayer(mediaPlayer, "", false)
	}
}

// SetPlaylist replaces the room's queue. With baseRevision set it applies
// only if the queue is still at that revision, so a whole-queue edit computed
// from what this participant saw (a shuffle) never discards a change
// someone else made meanwhile; it fails with a conflict instead.
func (s *Service) SetPlaylist(inputs []PlaylistInput, baseRevision *uint64) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	items, skipped, err := s.resolvePlaylistInputs(inputs)
	if err != nil {
		return err
	}
	before := client.Snapshot().Playlist.Items
	if err := s.publishPlaylist(client, items, baseRevision, before); err != nil {
		return err
	}
	s.reportSkippedMedia(skipped)
	return nil
}

// AppendPlaylist adds items to the end of the room's queue and reports how
// many were added. The new items are inspected first and appended to the
// latest queue, so changes other participants made in the meantime are kept.
// With play set, the first new item is selected.
func (s *Service) AppendPlaylist(inputs []PlaylistInput, play bool) (int, error) {
	client, err := s.connected()
	if err != nil {
		return 0, err
	}
	additions, skipped, err := s.resolvePlaylistInputs(inputs)
	if err != nil {
		return 0, err
	}
	if len(additions) == 0 {
		return 0, errors.New("nothing to add")
	}
	// IDs chosen here let the new item be selected wherever it ends up.
	for index := range additions {
		if additions[index].ID == "" {
			if additions[index].ID, err = newPlaylistItemID(); err != nil {
				return 0, err
			}
		}
	}
	err = s.editPlaylist(client, func(items []protocol.PlaylistItem) ([]protocol.PlaylistItem, error) {
		return append(items, additions...), nil
	})
	if err != nil {
		return 0, err
	}
	s.reportSkippedMedia(skipped)
	s.fillYouTubeDetails(client, additions)
	if play {
		if err := client.SelectPlaylist(protocol.PlaylistSelect{ItemID: additions[0].ID, Index: len(client.Snapshot().Playlist.Items) - len(additions)}); err != nil {
			return len(additions), err
		}
	}
	return len(additions), nil
}

// RemovePlaylistItem removes an item from the queue wherever it is now. An
// item someone else already removed is not an error.
func (s *Service) RemovePlaylistItem(itemID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return s.editPlaylist(client, func(items []protocol.PlaylistItem) ([]protocol.PlaylistItem, error) {
		return slices.DeleteFunc(items, func(item protocol.PlaylistItem) bool { return item.ID == itemID }), nil
	})
}

// MovePlaylistItem moves an item to the place another item holds now, as
// dragging a row onto another does.
func (s *Service) MovePlaylistItem(itemID, targetID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return s.editPlaylist(client, func(items []protocol.PlaylistItem) ([]protocol.PlaylistItem, error) {
		from := slices.IndexFunc(items, func(item protocol.PlaylistItem) bool { return item.ID == itemID })
		to := slices.IndexFunc(items, func(item protocol.PlaylistItem) bool { return item.ID == targetID })
		if from < 0 || to < 0 {
			return nil, errors.New("that queue item was removed")
		}
		item := items[from]
		items = slices.Delete(items, from, from+1)
		return slices.Insert(items, to, item), nil
	})
}

// playlistEditAttempts bounds how often an edit is rebased onto a queue that
// keeps changing under it.
const playlistEditAttempts = 5

// editPlaylist applies change to the latest queue and publishes it on the
// condition that the queue has not changed meanwhile. When it has, the edit
// is redone on the newer queue, so an edit is never lost to another one.
func (s *Service) editPlaylist(client *faroclient.Client, change func([]protocol.PlaylistItem) ([]protocol.PlaylistItem, error)) error {
	for attempt := 1; ; attempt++ {
		playlist := client.Snapshot().Playlist
		items := make([]protocol.PlaylistItem, 0, len(playlist.Items)+1)
		for _, item := range playlist.Items {
			item.Media = cloneStreamMedia(item.Media)
			items = append(items, item)
		}
		items, err := change(items)
		if err != nil {
			return err
		}
		revision := playlist.Revision
		err = s.publishPlaylist(client, items, &revision, playlist.Items)
		var commandErr *faroclient.CommandError
		if err == nil || !errors.As(err, &commandErr) || commandErr.Code != protocol.ErrorPlaylistConflict || attempt == playlistEditAttempts {
			return err
		}
		waitForPlaylistRevision(client, revision)
	}
}

// waitForPlaylistRevision waits briefly until the newer queue that caused a
// conflict has arrived.
func waitForPlaylistRevision(client *faroclient.Client, stale uint64) {
	deadline := time.Now().Add(2 * time.Second)
	for client.Snapshot().Playlist.Revision == stale && time.Now().Before(deadline) {
		select {
		case <-client.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func newPlaylistItemID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(data[:]), nil
}

// skippedMedia is a queue entry that could not be added, such as a file that
// was moved or cannot be read.
type skippedMedia struct {
	source string
	err    error
}

// resolvePlaylistInputs turns the page's queue entries into room items,
// identifying new local files and URLs. A local file that cannot be read is
// skipped instead of failing the whole batch; it is an error only when
// nothing new could be added at all.
func (s *Service) resolvePlaylistInputs(inputs []PlaylistInput) ([]protocol.PlaylistItem, []skippedMedia, error) {
	items := make([]protocol.PlaylistItem, 0, len(inputs))
	probes := make(map[int]string)
	var skipped []skippedMedia
	added := 0
	for _, input := range inputs {
		item := protocol.PlaylistItem{ID: input.ID, Label: strings.TrimSpace(input.Label), URL: input.URL, Channel: strings.TrimSpace(input.Channel), Media: cloneStreamMedia(input.Media)}
		localPath := ""
		if input.Source != "" || input.URL != "" {
			source := firstNonEmpty(input.Source, input.URL)
			result, inspectErr := mediaid.Inspect(source, item.Label, max(input.DurationSeconds, 0))
			if inspectErr != nil {
				skipped = append(skipped, skippedMedia{source: source, err: inspectErr})
				continue
			}
			added++
			item.URL, item.Media = result.URL, &result.Media
			if result.Path != "" {
				s.rememberSource(result.Media.Fingerprint, result.Path)
				localPath = result.Path
			}
		}
		if item.Label == "" && item.Media != nil {
			item.Label = item.Media.Title
		}
		// Fill in durations the queue does not know yet: new local files, and
		// items already in the queue for which this participant has a copy.
		if item.Media != nil && item.Media.DurationSeconds <= 0 {
			if input.DurationSeconds > 0 {
				item.Media.DurationSeconds = input.DurationSeconds
			} else if localPath == "" && item.URL == "" {
				localPath = s.localSource(item.Media.Fingerprint)
			}
			if item.Media.DurationSeconds <= 0 && localPath != "" {
				probes[len(items)] = localPath
			}
		}
		items = append(items, item)
	}
	if len(skipped) != 0 && added == 0 {
		return nil, nil, skipped[0].err
	}
	probePlaylistDurations(items, probes)
	return items, skipped, nil
}

// publishPlaylist sends the queue. The server delivers the queue update
// before acknowledging the edit, so the selection is applied at once: a
// removed item stops playing before this returns. A load the edit needs
// runs in the background, so the edit never waits behind one.
// publishPlaylist makes items the room's queue. An edit made here passes
// the queue it replaces as before, so it can be undone.
func (s *Service) publishPlaylist(client *faroclient.Client, items []protocol.PlaylistItem, baseRevision *uint64, before []protocol.PlaylistItem) error {
	// Items get their IDs here rather than from the server, so the queue
	// the edit made is known exactly.
	for index := range items {
		if items[index].ID == "" {
			id, err := newPlaylistItemID()
			if err != nil {
				return err
			}
			items[index].ID = id
		}
	}
	if err := client.SetPlaylist(protocol.PlaylistSet{Items: items, BaseRevision: baseRevision}); err != nil {
		return err
	}
	if before != nil {
		s.recordQueueEdit(client, before, items)
	}
	s.mu.RLock()
	sessionCtx := s.sessionCtx
	s.mu.RUnlock()
	if sessionCtx != nil {
		s.startSelectedPlaylist(sessionCtx, client)
	}
	if err := s.withdrawMissingOffer(client, items); err != nil {
		return err
	}
	// The event performs the same transfer reconciliation for every participant.
	go s.reconcilePlaylistStreams(s.root, client)
	return nil
}

func skipReason(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "the file no longer exists"
	case errors.Is(err, fs.ErrPermission):
		return "Faro is not allowed to read it"
	}
	return err.Error()
}

// reportSkippedMedia tells the page which entries of an otherwise successful
// batch were left out.
func (s *Service) reportSkippedMedia(skipped []skippedMedia) {
	if len(skipped) == 0 {
		return
	}
	name := filepath.Base(skipped[0].source)
	message := fmt.Sprintf("%s could not be added: %s", name, skipReason(skipped[0].err))
	if len(skipped) > 1 {
		message = fmt.Sprintf("%d files could not be added because they are missing or unreadable, including %s", len(skipped), name)
	}
	s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "playlist_skipped", Message: message}})
}

// probePlaylistDurations reads durations for the given item indexes in
// parallel. Container headers are read directly and are fast; the ffprobe
// fallback for other formats is not, so a large folder drop is spread out.
func probePlaylistDurations(items []protocol.PlaylistItem, paths map[int]string) {
	if len(paths) == 0 {
		return
	}
	type job struct {
		index int
		path  string
	}
	jobs := make(chan job)
	var wait sync.WaitGroup
	for range min(8, len(paths)) {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for next := range jobs {
				if duration := mediaid.ProbeDuration(next.path); duration > 0 {
					items[next.index].Media.DurationSeconds = duration
				}
			}
		}()
	}
	for index, path := range paths {
		jobs <- job{index: index, path: path}
	}
	close(jobs)
	wait.Wait()
}

// SelectPlaylist selects the queue item with itemID wherever it is now; index
// is used on its own only when itemID is empty or the server predates IDs.
func (s *Service) SelectPlaylist(index int, itemID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	s.resumeStreamingIntent()
	return client.SelectPlaylist(protocol.PlaylistSelect{Index: index, ItemID: itemID})
}

// PlayPlaylistItem selects the queue item with itemID and starts the room on
// it. The start belongs to that selection: if someone selects another item
// or changes playback first, their change stands.
func (s *Service) PlayPlaylistItem(index int, itemID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	s.resumeStreamingIntent()
	if err := client.SelectPlaylist(protocol.PlaylistSelect{Index: index, ItemID: itemID}); err != nil {
		return err
	}
	snapshot := client.Snapshot()
	item, ok := selectedPlaylistItem(snapshot.Playlist)
	if !ok || itemID != "" && item.ID != itemID {
		return nil
	}
	revision := snapshot.Playback.Revision
	return s.dropConflict(client, s.setPaused(false, true, &revision))
}

func (s *Service) SpinPlaylistWheel() error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return client.SpinPlaylistWheel()
}

// OpenPlayer opens the player on what the room shows, where the room is,
// such as after the player was closed. The room's playback is not touched,
// so it needs no control over it. With nothing to show, the player opens
// empty.
func (s *Service) OpenPlayer() error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	shown, err := s.showRoomMedia(client)
	if err != nil || shown {
		return err
	}
	_, _, err = s.ensurePlayer(playerStartExplicit)
	return err
}

// showRoomMedia opens the player on what the room shows, where the room is,
// leaving the room's playback alone: the selected queue item from wherever
// it plays here, or media opened outside the queue. It reports false when
// there is nothing to show. Media that arrives later, such as a friend's
// stream just requested, opens on its own.
func (s *Service) showRoomMedia(client *faroclient.Client) (bool, error) {
	s.mu.Lock()
	s.playerDismissed = false
	manual, sessionCtx := s.manualSource, s.sessionCtx
	s.mu.Unlock()
	if sessionCtx == nil {
		return false, errors.New("not connected")
	}
	item, ok := selectedPlaylistItem(client.Snapshot().Playlist)
	if ok && s.itemSource(item).location != "" {
		s.applySelectedPlaylist(sessionCtx, client)
		return true, nil
	}
	if gateway := s.activeStreamGateway(); gateway != "" {
		// A friend's stream under way, of the selection or of a file they
		// offered.
		return true, s.openAtRoomClock(client, gateway)
	}
	if !ok {
		if manual == "" {
			return false, nil
		}
		return true, s.openAtRoomClock(client, manual)
	}
	if item.Media == nil {
		return false, errors.New("locate a playable copy of the selected item")
	}
	s.reconcilePlaylistStreams(sessionCtx, client)
	s.mu.RLock()
	requesting := s.stream != nil
	s.mu.RUnlock()
	// A friend who has the file shares it automatically a moment after it
	// is selected, and a failed offer is retried after a pause; the stream
	// then opens the player on its own.
	if !requesting && !(s.StreamingAvailable() && awaitingSharedCopy(client.Snapshot(), item.Media.Fingerprint)) {
		return false, errors.New("locate a local copy or ask someone to offer the selected item")
	}
	return true, nil
}

// openAtRoomClock opens source, which is media opened outside the queue or
// a friend's stream of the selected item, where the room is, and announces
// it. The room's playback is left alone.
func (s *Service) openAtRoomClock(client *faroclient.Client, source string) error {
	s.mu.RLock()
	sessionCtx := s.sessionCtx
	s.mu.RUnlock()
	if sessionCtx == nil {
		return errors.New("not connected")
	}
	load := s.beginLoad(sessionCtx, "reopen:"+source)
	if load == nil {
		return nil
	}
	s.mediaLoadMu.Lock()
	defer s.mediaLoadMu.Unlock()
	defer s.endLoad(load)
	client, mediaPlayer, err := s.ensurePlayer(playerStartExplicit)
	if err != nil {
		return err
	}
	identity, err := mediaid.Inspect(source, "", 0)
	if err != nil {
		return err
	}
	streamed := false
	s.mu.RLock()
	if stream := s.stream; stream != nil && stream.gateway != nil && source == stream.gateway.URL() {
		identity.Media, streamed = stream.media, true
	}
	s.mu.RUnlock()
	queued, queueSource := s.streamedSelection(client, source)
	result, err := s.loadSource(load, client, mediaPlayer, source)
	if err != nil {
		if s.superseded(load) {
			// A newer load owns the player.
			return nil
		}
		if load.ctx.Err() != nil {
			return errors.New("opening media was interrupted")
		}
		return err
	}
	if result.info.Title != "" {
		identity.Media.Title = result.info.Title
	} else if result.state.Title != "" && identity.Media.Title == "" {
		identity.Media.Title = result.state.Title
	}
	if duration := firstPositive(result.info.Duration, result.state.DurationSeconds); duration > 0 {
		identity.Media.DurationSeconds = duration
	}
	identity.Media.Live = identity.Media.Live || result.info.Live
	if identity.Path != "" {
		s.rememberSource(identity.Media.Fingerprint, identity.Path)
	}
	item, stillQueued := s.streamedSelection(client, source)
	s.mu.Lock()
	if s.load != load {
		s.mu.Unlock()
		return nil
	}
	if !s.loadOwnsPlayerLocked(load, client, mediaPlayer) || queueSource && (!stillQueued || item.ID != queued.ID) {
		s.mu.Unlock()
		return errors.New("selected item changed while opening media")
	}
	gen := s.commitSourceLocked(result)
	switch {
	case queueSource:
		s.selectedItem, s.selectedItemIdentity = item.ID, playlistItemIdentity(item)
		s.manualSource = ""
	case streamed:
		// A stream is reopened from the stream itself, while it lasts.
		s.selectedItem, s.selectedItemIdentity = "", ""
		s.manualSource = ""
	default:
		s.selectedItem, s.selectedItemIdentity = "", ""
		s.manualSource = source
	}
	s.mu.Unlock()
	if err := s.publishMedia(client, gen, &identity.Media); err != nil {
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "media_publish", Message: err.Error()}})
	}
	_, err = s.finishLoad(load, mediaPlayer, localClockSnapshot(client).Playback.Paused, nil)
	return err
}

// streamedSelection returns the selected queue item if source is the
// friend's stream of it.
func (s *Service) streamedSelection(client *faroclient.Client, source string) (protocol.PlaylistItem, bool) {
	item, ok := selectedPlaylistItem(client.Snapshot().Playlist)
	if !ok || s.streamGateway(item) != source {
		return protocol.PlaylistItem{}, false
	}
	return item, true
}

func (s *Service) LocatePlaylistItem(itemID, source string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	snapshot := client.Snapshot()
	var wanted *protocol.PlaylistItem
	for index := range snapshot.Playlist.Items {
		if snapshot.Playlist.Items[index].ID == itemID {
			wanted = &snapshot.Playlist.Items[index]
			break
		}
	}
	if wanted == nil || wanted.Media == nil {
		return errors.New("playlist item has no local media identity")
	}
	identity, err := mediaid.Inspect(source, wanted.Label, wanted.Media.DurationSeconds)
	if err != nil {
		return err
	}
	if identity.Media.Fingerprint != wanted.Media.Fingerprint {
		return errors.New("selected file does not match the room playlist item")
	}
	s.rememberSource(identity.Media.Fingerprint, identity.Path)
	// A local copy replaces the stream of the same file, whatever stage the
	// stream is at.
	s.mu.RLock()
	stream, sessionCtx := s.stream, s.sessionCtx
	s.mu.RUnlock()
	if stream != nil && stream.media.Fingerprint == identity.Media.Fingerprint {
		s.retireStream(client, stream, nil)
	}
	// The item's own file replaces a substitute playing for it.
	s.mu.RLock()
	substituteShown := s.substituting && s.selectedItem != ""
	s.mu.RUnlock()
	if item, ok := selectedPlaylistItem(client.Snapshot().Playlist); ok && substituteShown && itemFingerprint(item) == identity.Media.Fingerprint {
		s.reloadItem(client, item)
		return nil
	}
	if sessionCtx != nil {
		s.applySelectedPlaylist(sessionCtx, client)
	}
	return nil
}

func (s *Service) beginMediaTransition() {
	s.mediaTransitionMu.Lock()
	defer s.mediaTransitionMu.Unlock()
	s.mu.Lock()
	s.suppressUntil = time.Now().Add(3 * time.Second)
	s.openingMedia = true
	s.transitionPaused = nil
	s.lastSponsorEnd = 0
	s.mu.Unlock()
}

func (s *Service) endMediaTransition() {
	s.mediaTransitionMu.Lock()
	defer s.mediaTransitionMu.Unlock()
	s.clearMediaTransition()
}

func (s *Service) clearMediaTransition() {
	s.mu.Lock()
	s.suppressUntil = time.Time{}
	s.openingMedia = false
	s.transitionPaused = nil
	s.mu.Unlock()
}

func (s *Service) queueTransitionPause(paused bool) bool {
	s.mediaTransitionMu.Lock()
	defer s.mediaTransitionMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.openingMedia {
		return false
	}
	value := paused
	s.transitionPaused = &value
	return true
}

// finishMediaTransition serializes the last player command and authoritative
// publication with SetPaused. A pause that arrives before this method is
// queued and wins over the stale state captured when loading began; a pause
// that arrives afterwards observes openingMedia=false and runs normally.
func (s *Service) finishMediaTransition(ctx context.Context, mediaPlayer player.Player, fallbackPaused bool, publish func(bool) error) (bool, error) {
	s.mediaTransitionMu.Lock()
	defer s.mediaTransitionMu.Unlock()
	s.mu.RLock()
	queued := s.transitionPaused
	s.mu.RUnlock()
	paused := fallbackPaused
	if queued != nil {
		paused = *queued
	}
	err := s.tracked(mediaPlayer).SetPaused(ctx, paused)
	if err == nil && publish != nil {
		err = publish(paused)
	}
	s.clearMediaTransition()
	return paused, err
}

// openPlayerSource opens source in mediaPlayer, resolving a YouTube page to
// its streams first. It returns what the player reports as its source when
// that differs from source, such as a resolved CDN URL.
func (s *Service) openPlayerSource(ctx context.Context, mediaPlayer player.Player, source string) (youtube.Info, string, error) {
	if !youtube.IsURL(source) {
		return youtube.Info{}, "", mediaPlayer.Open(ctx, source)
	}
	height := s.youtubeHeight(source)
	if info, ok := s.openPrecachedYouTube(ctx, mediaPlayer, source, height); ok {
		loadedState, _ := mediaPlayer.State(ctx)
		return info, loadedState.Source, nil
	}
	if mediaPlayer.Capabilities().ResolvesYouTube {
		return s.openYouTubeInPlayer(ctx, mediaPlayer, source, height)
	}
	stream, err := s.youtube.Resolve(ctx, source, height)
	if err != nil {
		return youtube.Info{}, "", err
	}
	if resolvedPlayer, ok := mediaPlayer.(player.ResolvedStreamPlayer); ok {
		err = resolvedPlayer.OpenResolved(ctx, player.ResolvedStream{
			VideoURL: stream.VideoURL, AudioURL: stream.AudioURL, CombinedURL: stream.CombinedURL, Title: stream.Info.Title,
		})
	} else if stream.CombinedURL != "" {
		err = mediaPlayer.Open(ctx, stream.CombinedURL)
	} else {
		err = errors.New("this player cannot combine separate high-quality YouTube video and audio streams")
	}
	if err != nil {
		if ctx.Err() != nil {
			return youtube.Info{}, "", ctx.Err()
		}
		fallbackResolver, supported := s.youtube.(interface {
			ResolveFallback(context.Context, string, int) (youtube.Stream, error)
		})
		if !supported {
			return youtube.Info{}, "", err
		}
		fallback, fallbackErr := fallbackResolver.ResolveFallback(ctx, source, height)
		if fallbackErr != nil {
			return youtube.Info{}, "", fmt.Errorf("high-quality YouTube stream failed to open (%v); web_safari fallback failed: %w", err, fallbackErr)
		}
		if resolvedPlayer, ok := mediaPlayer.(player.ResolvedStreamPlayer); ok {
			fallbackErr = resolvedPlayer.OpenResolved(ctx, player.ResolvedStream{CombinedURL: fallback.CombinedURL, Title: fallback.Info.Title})
		} else {
			fallbackErr = mediaPlayer.Open(ctx, fallback.CombinedURL)
		}
		if fallbackErr != nil {
			return youtube.Info{}, "", fmt.Errorf("web_safari fallback failed to open: %w", fallbackErr)
		}
		stream = fallback
	}
	loadedState, _ := mediaPlayer.State(ctx)
	return stream.Info, loadedState.Source, nil
}

// openYouTubeInPlayer opens a YouTube page in a player that resolves it
// itself. Faro still resolves the page, at the same time, for what only it
// uses: SponsorBlock segments, live status and the duration to wait for.
// Without that metadata the video still plays.
func (s *Service) openYouTubeInPlayer(ctx context.Context, mediaPlayer player.Player, source string, height int) (youtube.Info, string, error) {
	type resolved struct {
		stream youtube.Stream
		err    error
	}
	metadata := make(chan resolved, 1)
	go func() {
		stream, err := s.youtube.Resolve(ctx, source, height)
		metadata <- resolved{stream, err}
	}()
	if err := mediaPlayer.Open(ctx, source); err != nil {
		return youtube.Info{}, "", err
	}
	select {
	case result := <-metadata:
		if result.err != nil {
			s.log("youtube: metadata for %s unavailable: %v", source, result.err)
			return youtube.Info{}, "", nil
		}
		return result.stream.Info, "", nil
	case <-ctx.Done():
		return youtube.Info{}, "", ctx.Err()
	}
}

func (s *Service) YouTubeInfo(source string) (youtube.Info, error) {
	if !youtube.IsURL(source) {
		return youtube.Info{}, errors.New("a YouTube URL is required")
	}
	ctx, cancel := s.mediaOperationContext(s.root)
	defer cancel()
	return s.youtube.Inspect(ctx, source)
}

// YouTubeSupport reports whether this device can play YouTube links.
func (s *Service) YouTubeSupport() youtube.Support {
	checker, supported := s.youtube.(interface {
		Support(context.Context) youtube.Support
	})
	if !supported {
		return youtube.Support{}
	}
	ctx, cancel := context.WithTimeout(s.root, 10*time.Second)
	defer cancel()
	return checker.Support(ctx)
}

func (s *Service) SetYouTubeQuality(source string, height int) error {
	if !youtube.IsURL(source) {
		return errors.New("a YouTube URL is required")
	}
	if validHeight(height) != height {
		return errors.New("YouTube quality must be Auto or a valid video height")
	}
	s.mu.Lock()
	if height == 0 {
		delete(s.youtubeQualities, source)
	} else {
		s.youtubeQualities[source] = height
	}
	s.mu.Unlock()
	return nil
}

// SetYouTubeMaxQuality caps the quality of YouTube links left on Auto, from
// the next link opened on. 0 leaves it uncapped. A quality chosen for a
// particular link still applies to it.
func (s *Service) SetYouTubeMaxQuality(height int) error {
	if validHeight(height) != height {
		return errors.New("the YouTube quality limit must be a valid video height")
	}
	s.mu.Lock()
	s.youtubeMaxHeight = height
	s.mu.Unlock()
	return nil
}

// youtubeHeight is the most video height to play source at; 0 is the best.
func (s *Service) youtubeHeight(source string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if height := s.youtubeQualities[source]; height > 0 {
		return height
	}
	return s.youtubeMaxHeight
}

// validHeight returns height when it is a usable video height or 0 (Auto),
// and -1 otherwise.
func validHeight(height int) int {
	if height < 0 || height > 8640 {
		return -1
	}
	return height
}

// ChangeYouTubeQuality reloads the video playing at another quality. The
// player returns to the room's position, so the change never moves anyone
// else; a newer selection made meanwhile supersedes it.
func (s *Service) ChangeYouTubeQuality(source string, height int) error {
	if err := s.SetYouTubeQuality(source, height); err != nil {
		return err
	}
	s.mu.RLock()
	client, mediaPlayer, current, sessionCtx := s.client, s.player, s.currentSource, s.sessionCtx
	s.mu.RUnlock()
	if client == nil || mediaPlayer == nil || current != source || sessionCtx == nil {
		return nil
	}
	load := s.beginLoad(sessionCtx, fmt.Sprintf("quality:%s:%d", source, height))
	if load == nil {
		return nil
	}
	s.mediaLoadMu.Lock()
	defer s.mediaLoadMu.Unlock()
	defer s.endLoad(load)
	s.mu.RLock()
	still := s.currentSource == source && s.player == mediaPlayer && load.ctx.Err() == nil
	s.mu.RUnlock()
	if !still {
		return nil
	}
	result, err := s.loadSource(load, client, mediaPlayer, source)
	if err != nil {
		if load.ctx.Err() != nil {
			return nil
		}
		return err
	}
	s.mu.Lock()
	if !s.loadOwnsPlayerLocked(load, client, mediaPlayer) {
		s.mu.Unlock()
		return nil
	}
	s.commitSourceLocked(result)
	// Reloading cleared the selection in case it failed; it succeeded.
	if item, ok := selectedPlaylistItem(client.Snapshot().Playlist); ok && item.URL == source {
		s.selectedItem, s.selectedItemIdentity = item.ID, playlistItemIdentity(item)
	}
	s.mu.Unlock()
	_, err = s.finishLoad(load, mediaPlayer, localClockSnapshot(client).Playback.Paused, nil)
	return err
}

// waitForPlayerMedia bridges the asynchronous load semantics of mpv-family
// players. Open only acknowledges the load command; duration and chapters are
// populated shortly afterwards. Publishing the first state too early leaves
// the UI with a disabled timeline until the same file is opened again. With
// sourceEnough (the duration is known already, or there is none to wait
// for), the player reporting its source is enough. It fails only if ctx
// ends: an abandoned load must not be committed.
func (s *Service) waitForPlayerMedia(ctx context.Context, mediaPlayer player.Player, sourceEnough bool) (player.State, error) {
	var latest player.State
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := mediaPlayer.State(ctx)
		if err == nil {
			latest = state
			if state.DurationSeconds > 0 || sourceEnough && state.Source != "" {
				return latest, nil
			}
		}
		select {
		case <-ctx.Done():
			return latest, ctx.Err()
		case <-deadline.C:
			return latest, nil
		case <-ticker.C:
		}
	}
}

func (s *Service) SetSponsorBlockEnabled(enabled bool) {
	s.mu.Lock()
	s.sponsorBlock = enabled
	s.mu.Unlock()
}

func (s *Service) TimelineSegments() []TimelineSegment {
	s.mu.RLock()
	mediaPlayer := s.player
	sponsorSegments := append([]youtube.Segment(nil), s.sponsorSegments...)
	s.mu.RUnlock()

	result := make([]TimelineSegment, 0, len(sponsorSegments)+8)
	for _, segment := range sponsorSegments {
		result = append(result, TimelineSegment{
			StartSeconds: segment.Start, EndSeconds: segment.End, Title: segment.Title,
			Category: segment.Category, Kind: "sponsorblock",
		})
	}
	if mediaPlayer != nil {
		ctx, cancel := context.WithTimeout(s.root, 2*time.Second)
		state, err := s.tracked(mediaPlayer).State(ctx)
		cancel()
		if err == nil {
			for index, chapter := range state.Chapters {
				end := state.DurationSeconds
				if index+1 < len(state.Chapters) {
					end = state.Chapters[index+1].StartSeconds
				}
				title := strings.TrimSpace(chapter.Title)
				if title == "" {
					title = fmt.Sprintf("Chapter %d", index+1)
				}
				result = append(result, TimelineSegment{
					StartSeconds: chapter.StartSeconds, EndSeconds: end, Title: title, Kind: "chapter",
				})
			}
		}
	}
	slices.SortFunc(result, func(a, b TimelineSegment) int {
		switch {
		case a.StartSeconds < b.StartSeconds:
			return -1
		case a.StartSeconds > b.StartSeconds:
			return 1
		default:
			return 0
		}
	})
	return result
}

func firstPositive(values ...float64) float64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func (s *Service) identifyAndRemember(source, title string, duration float64) (*protocol.Media, error) {
	// A substitute plays as the queue item it was chosen for.
	if client, err := s.connected(); err == nil {
		if item, ok := s.substituteItem(client, source); ok {
			return cloneStreamMedia(item.Media), nil
		}
	}
	identity, err := mediaid.Inspect(source, title, duration)
	if err != nil {
		return nil, err
	}
	if identity.Path != "" {
		s.rememberSource(identity.Media.Fingerprint, identity.Path)
	}
	return &identity.Media, nil
}

// localCopy is a file known to hold a media fingerprint, with the size and
// modification time it had when it was identified.
type localCopy struct {
	path     string
	size     int64
	modified time.Time
}

func (s *Service) rememberSource(fingerprint, source string) {
	if fingerprint == "" || source == "" {
		return
	}
	copy, err := statCopy(source)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.sources[fingerprint] = copy
	s.mu.Unlock()
}

// localSource returns the local copy of fingerprint if it is still there
// and unchanged. A copy that was moved, deleted or modified since it was
// identified is forgotten, so playback falls back to a stream instead of
// failing, and the queue shows the item as missing.
func (s *Service) localSource(fingerprint string) string {
	if fingerprint == "" {
		return ""
	}
	s.mu.RLock()
	known, ok := s.sources[fingerprint]
	s.mu.RUnlock()
	if !ok {
		return ""
	}
	if known.unchanged() {
		return known.path
	}
	s.mu.Lock()
	if s.sources[fingerprint] == known {
		delete(s.sources, fingerprint)
	}
	s.mu.Unlock()
	return ""
}

// itemSource is what plays a queue item on this device, if anything does
// here: its link, the item's own file, or the substitute chosen for it, in
// that order. A friend's stream is not one; see streamGateway.
func (s *Service) itemSource(item protocol.PlaylistItem) playSource {
	if item.URL != "" {
		return playSource{location: item.URL}
	}
	if item.Media == nil {
		return playSource{}
	}
	if path := s.localSource(item.Media.Fingerprint); path != "" {
		return playSource{location: path}
	}
	if chosen, ok := s.substituteFor(item.ID); ok {
		return playSource{location: chosen.copy.path, substitute: true, timeline: timelineOf(chosen.timing)}
	}
	return playSource{}
}

// playSource is where a queue item plays from.
type playSource struct {
	location string
	// substitute is set for a file chosen to play in place of the item's,
	// whose timeline maps onto the room's through timeline.
	substitute bool
	timeline   timeline
}

func (s *Service) forgetSource(fingerprint string) {
	s.mu.Lock()
	delete(s.sources, fingerprint)
	s.mu.Unlock()
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func (s *Service) PlaylistAvailability() map[string]bool {
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	result := make(map[string]bool)
	if client == nil {
		return result
	}
	// The room learns only of the files that are what the queue says: a
	// substitute is not one friends could be streamed.
	shared := make(map[string]bool)
	for _, item := range client.Snapshot().Playlist.Items {
		source := s.itemSource(item)
		result[item.ID] = source.location != ""
		shared[item.ID] = source.location != "" && !source.substitute
	}
	s.publishAvailability(client, shared)
	return result
}

// IndexMediaDirectory identifies the media files in directory so queue items
// they match play locally. Indexing in a room stops when the room is left.
func (s *Service) IndexMediaDirectory(directory string) (int, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return 0, errors.New("media directory is required")
	}
	s.mu.RLock()
	ctx, client := s.sessionCtx, s.client
	s.mu.RUnlock()
	if ctx == nil {
		ctx = s.root
	}
	count := 0
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return skipUnreadable(directory, path, entry, walkErr)
		}
		if entry.IsDir() || !isMediaExtension(filepath.Ext(entry.Name())) {
			return nil
		}
		if count >= 10000 {
			return errors.New("media directory exceeds the 10000-file indexing limit")
		}
		identity, err := mediaid.Inspect(path, "", 0)
		if err != nil {
			return nil
		}
		s.rememberSource(identity.Media.Fingerprint, identity.Path)
		count++
		return nil
	})
	if err != nil {
		return count, fmt.Errorf("index media directory: %w", err)
	}
	// A joining participant commonly has no player yet, and the selected item
	// may only now have a local copy: apply the selection again. The room
	// must still be the one indexing started in.
	if client != nil {
		s.mu.RLock()
		current := s.client == client
		s.mu.RUnlock()
		if current {
			s.applySelectedPlaylist(ctx, client)
		}
	}
	return count, nil
}

func playlistItemIdentity(item protocol.PlaylistItem) string {
	if item.URL != "" {
		return "url:" + item.URL
	}
	if item.Media != nil && item.Media.Fingerprint != "" {
		return "media:" + item.Media.Fingerprint
	}
	return ""
}

// MediaExtensions are the file types Faro adds from a folder, a drop or the
// file picker, and indexes in saved media folders. They cover what mpv and
// VLC play and what the Linux desktop file offers to open; playlists are
// left out, since they are loaded as a queue rather than played.
var MediaExtensions = []string{
	".mkv", ".mk3d", ".mp4", ".m4v", ".mov", ".webm", ".avi", ".divx", ".wmv", ".asf", ".flv", ".f4v",
	".ts", ".mts", ".m2ts", ".mpg", ".mpeg", ".m2v", ".vob", ".3gp", ".3g2", ".ogv", ".ogm", ".rm", ".rmvb",
	".mp3", ".m4a", ".aac", ".flac", ".ogg", ".oga", ".opus", ".wav", ".wma", ".mka", ".ac3", ".mp2", ".ra",
	".aif", ".aiff",
}

func isMediaExtension(extension string) bool {
	return slices.Contains(MediaExtensions, strings.ToLower(extension))
}

// skipUnreadable lets a directory walk continue past a subfolder or file it
// cannot read, such as "System Volume Information" or a folder without
// permission. Only an unreadable starting folder fails the walk.
func skipUnreadable(root, path string, entry fs.DirEntry, walkErr error) error {
	if path == root {
		return walkErr
	}
	if entry != nil && entry.IsDir() {
		return fs.SkipDir
	}
	return nil
}

func MediaFilesInDirectory(directory string, maximum int) ([]string, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return nil, errors.New("media directory is required")
	}
	if maximum <= 0 {
		maximum = 500
	}
	files := make([]string, 0)
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return skipUnreadable(directory, path, entry, walkErr)
		}
		if entry.IsDir() || !isMediaExtension(filepath.Ext(entry.Name())) {
			return nil
		}
		if len(files) >= maximum {
			return fmt.Errorf("folder has more media files than the %d queue slots available", maximum)
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return files, fmt.Errorf("read media directory: %w", err)
	}
	slices.Sort(files)
	return files, nil
}

func ExpandMediaPaths(paths []string, maximum int) ([]string, error) {
	if maximum <= 0 {
		maximum = 500
	}
	files := make([]string, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("inspect dropped media: %w", err)
		}
		if !info.IsDir() {
			if isMediaExtension(filepath.Ext(path)) {
				files = append(files, path)
			}
			continue
		}
		remaining := maximum - len(files)
		if remaining <= 0 {
			return nil, fmt.Errorf("dropped media exceeds the %d-item queue limit", maximum)
		}
		directoryFiles, err := MediaFilesInDirectory(path, remaining)
		if err != nil {
			return nil, err
		}
		files = append(files, directoryFiles...)
	}
	if len(files) > maximum {
		return nil, fmt.Errorf("dropped media exceeds the %d-item queue limit", maximum)
	}
	return files, nil
}

// Closing the player must cancel URL resolution and loading immediately,
// without cancelling the room connection.
func (s *Service) mediaOperationContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, mediaOperationTimeout)
	s.mu.RLock()
	playerContext := s.playerContext
	s.mu.RUnlock()
	if playerContext == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(playerContext, cancel)
	return ctx, func() { stop(); cancel() }
}
