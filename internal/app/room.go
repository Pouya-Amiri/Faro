package app

import (
	"context"
	"errors"
	"math"
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/invite"
	"github.com/Pouya-Amiri/Faro/internal/mediaid"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

func (s *Service) Snapshot() (protocol.Snapshot, error) {
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	if client == nil {
		return protocol.Snapshot{}, errors.New("not connected")
	}
	return localClockSnapshot(client), nil
}

func (s *Service) SendChat(message string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return client.SendChat(message)
}

func (s *Service) SetRoomMode(mode protocol.RoomMode) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return client.SetRoomMode(protocol.RoomModeSet{Mode: mode})
}

func (s *Service) SetRole(participantID string, role protocol.Role) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return client.SetRole(protocol.RoomRoleSet{ParticipantID: participantID, Role: role})
}

// KickParticipant removes a participant from the room.
func (s *Service) KickParticipant(participantID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return client.KickParticipant(protocol.RoomParticipantKick{ParticipantID: participantID})
}

// BansAvailable reports whether the room's server can ban participants.
func (s *Service) BansAvailable() bool {
	client, err := s.connected()
	return err == nil && client.Supports(protocol.CapabilityRoomBanV1)
}

// BanParticipant removes a participant from the room and keeps their
// installation from joining it again until the ban is lifted.
func (s *Service) BanParticipant(participantID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	if !client.Supports(protocol.CapabilityRoomBanV1) {
		return errors.New("this room's server can't ban people; update it to a newer Faro")
	}
	return client.KickParticipant(protocol.RoomParticipantKick{ParticipantID: participantID, Ban: true})
}

// LiftBan lets a banned person join the room again.
func (s *Service) LiftBan(banID string) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	return client.LiftBan(protocol.RoomBanLift{BanID: banID})
}

func (s *Service) SetPaused(paused bool) error {
	return s.setPaused(paused, true, nil)
}

// setPaused is SetPaused; deferrable lets a resume wait for the selected
// item to open, for this player and for friends. With base, the change
// applies only if playback is still at that revision.
func (s *Service) setPaused(paused, deferrable bool, base *uint64) error {
	if !paused {
		s.resumeStreamingIntent()
		// Play is an explicit wish to watch: a closed player opens again.
		s.mu.Lock()
		s.playerDismissed = false
		s.mu.Unlock()
		if deferrable && s.deferResume() {
			return nil
		}
	} else {
		s.mu.Lock()
		s.pendingResume = nil
		s.mu.Unlock()
	}
	client, mediaPlayer, err := s.playerWithMedia()
	if err != nil {
		client, err = s.connected()
		if err != nil {
			return err
		}
		if paused {
			return publishPausedFrom(client, paused, base)
		}
		shown, err := s.showRoomMedia(client)
		if err != nil {
			return err
		}
		if !shown {
			return errors.New("select an item before playing")
		}
		loadedClient, loadedPlayer, loadedErr := s.playerWithMedia()
		if loadedErr != nil {
			// The media is still on its way, such as a friend's stream
			// starting, or a newer load took over; it takes the room's
			// state when it opens.
			return publishPausedFrom(client, paused, base)
		}
		client, mediaPlayer = loadedClient, loadedPlayer
	}
	if s.queueTransitionPause(paused) {
		// Opening a wheel-selected item is a multi-command operation. Publishing
		// the user's intent immediately both records the pause in room activity
		// and lets the transition apply the newest state once loading finishes,
		// instead of racing a stale final "resume" command.
		return publishPausedFrom(client, paused, base)
	}
	ctx, cancel := context.WithTimeout(s.root, 3*time.Second)
	defer cancel()
	s.syncApplyMu.Lock()
	defer s.syncApplyMu.Unlock()
	mediaPlayer = s.tracked(mediaPlayer)
	if err := mediaPlayer.SetPaused(ctx, paused); err != nil {
		return err
	}
	state, err := mediaPlayer.State(ctx)
	if err != nil {
		return err
	}
	return client.SetPlayback(protocol.PlaybackSet{PositionSeconds: state.PositionSeconds, Paused: paused, Rate: publishedRate(client, state.Rate), BaseRevision: base})
}

var errLiveControl = errors.New("this is a live broadcast: everyone watches from where they joined, so position and speed are not shared; seek in your own player to watch earlier")

// playingLive reports whether the player shows a live broadcast.
func (s *Service) playingLive() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.currentLive
}

// deferResume holds back a resume of a queue item the open player has not
// loaded yet, such as one just selected. Resuming the room at once would
// start its clock while yt-dlp resolves the link, which takes several
// seconds, and the player would then join that far into the video. The
// item's load resumes the room when the item is ready instead. A YouTube
// link this player already shows waits only for friends still opening it.
// It reports whether the resume was deferred.
func (s *Service) deferResume() bool {
	client, err := s.connected()
	if err != nil {
		return false
	}
	snapshot := client.Snapshot()
	item, ok := selectedPlaylistItem(snapshot.Playlist)
	if !ok || !snapshot.Playback.Paused {
		return false
	}
	if s.itemSource(item).location == "" {
		// A friend's stream starts on its own; the room resumes meanwhile.
		return false
	}
	s.mu.Lock()
	sessionCtx := s.sessionCtx
	if sessionCtx == nil || s.playerDismissed {
		s.mu.Unlock()
		return false
	}
	if item.ID == s.selectedItem {
		fingerprint := ""
		if youtube.IsURL(item.URL) {
			fingerprint = itemFingerprint(item)
		}
		if fingerprint == "" || friendsOpening(snapshot, fingerprint) == 0 {
			s.mu.Unlock()
			return false
		}
		s.pendingResume = &pendingResume{itemID: item.ID, revision: snapshot.Playback.Revision}
		s.mu.Unlock()
		go s.resumeWhenFriendsOpen(sessionCtx, client, item.ID, fingerprint)
		return true
	}
	s.pendingResume = &pendingResume{itemID: item.ID, revision: snapshot.Playback.Revision}
	open := s.player != nil
	s.mu.Unlock()
	if !open {
		// Play opens the player: it returns once the item shows, whichever
		// load shows it.
		s.applySelectedPlaylist(sessionCtx, client)
		s.awaitLoad()
		return true
	}
	// The selection's own event normally starts the load; this starts it
	// when nothing else will, such as after an earlier load failed. A load
	// of the item already under way is left to finish.
	go s.startSelectedPlaylist(sessionCtx, client)
	return true
}

// takePendingResume reports whether a deferred resume of itemID still
// stands: nothing about playback changed since Play was pressed.
// It returns the playback revision the resume was decided on, for the
// room to apply it only if playback is still there.
func (s *Service) takePendingResume(client *faroclient.Client, itemID string) (uint64, bool) {
	s.mu.Lock()
	pending := s.pendingResume
	if pending == nil || pending.itemID != itemID {
		s.mu.Unlock()
		return 0, false
	}
	s.pendingResume = nil
	s.mu.Unlock()
	playback := client.Snapshot().Playback
	return pending.revision, playback.Paused && playback.Revision == pending.revision
}

// startTogetherTimeout bounds how long a deferred Play waits for friends to
// open a YouTube link, so one who cannot play it does not hold the room.
var startTogetherTimeout = 15 * time.Second

// waitForFriendsToOpen holds a deferred Play of a YouTube link until the
// friends who are watching have the link open too. Each participant's Faro
// resolves the link with yt-dlp, which takes seconds and longer on some
// devices than on others; starting the room as soon as this player is ready
// made everyone slower join seconds into the video. A friend counts as
// watching while their player shows something, and as ready once it shows
// fingerprint. It returns early when the Play is cancelled.
func (s *Service) waitForFriendsToOpen(ctx context.Context, client *faroclient.Client, itemID, fingerprint string) {
	if fingerprint == "" {
		return
	}
	deadline := time.NewTimer(startTogetherTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.RLock()
		pending := s.pendingResume != nil && s.pendingResume.itemID == itemID
		s.mu.RUnlock()
		if !pending {
			return
		}
		waiting := friendsOpening(client.Snapshot(), fingerprint)
		if waiting == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			s.log("play: %d friend(s) did not open the link in time; starting without them", waiting)
			return
		case <-ticker.C:
		}
	}
}

// resumeWhenFriendsOpen resumes the room for a deferred Play of a link this
// player already shows, once friends have it open too.
func (s *Service) resumeWhenFriendsOpen(ctx context.Context, client *faroclient.Client, itemID, fingerprint string) {
	s.waitForFriendsToOpen(ctx, client, itemID, fingerprint)
	revision, ok := s.takePendingResume(client, itemID)
	if ctx.Err() != nil || !ok {
		return
	}
	if err := s.dropConflict(client, s.setPaused(false, false, &revision)); err != nil {
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "player_sync", Message: err.Error()}})
	}
}

// friendsOpening counts the other participants whose player shows
// something other than fingerprint: friends watching along who have not
// opened it yet.
func friendsOpening(snapshot protocol.Snapshot, fingerprint string) int {
	waiting := 0
	for _, person := range snapshot.Participants {
		if person.ID != snapshot.SelfID && person.Media != nil && person.Media.Fingerprint != fingerprint {
			waiting++
		}
	}
	return waiting
}

// itemFingerprint is the identity a queue item's media is published under.
func itemFingerprint(item protocol.PlaylistItem) string {
	if item.Media != nil && item.Media.Fingerprint != "" {
		return item.Media.Fingerprint
	}
	if item.URL == "" {
		return ""
	}
	identity, err := mediaid.Inspect(item.URL, "", 0)
	if err != nil {
		return ""
	}
	return identity.Media.Fingerprint
}

// publishPaused tells the room to pause or resume at its current position.
func publishPaused(client *faroclient.Client, paused bool) error {
	return publishPausedFrom(client, paused, nil)
}

// publishPausedFrom is publishPaused that applies only if playback is still
// at revision base, when given.
func publishPausedFrom(client *faroclient.Client, paused bool, base *uint64) error {
	snapshot := localClockSnapshot(client)
	return client.SetPlayback(protocol.PlaybackSet{
		PositionSeconds: snapshot.Playback.PositionSeconds, Paused: paused,
		Rate: normalizedRate(snapshot.Playback.Rate), BaseRevision: base,
	})
}

// dropConflict passes err on unless it is a playback change refused because
// someone changed playback first. That change wins: the player follows it.
func (s *Service) dropConflict(client *faroclient.Client, err error) error {
	var commandErr *faroclient.CommandError
	if !errors.As(err, &commandErr) || commandErr.Code != protocol.ErrorPlaybackConflict {
		return err
	}
	s.log("play: playback changed before the deferred Play; it stands")
	go func() {
		if err := s.applyRemote(s.root, client.Snapshot().Playback, true); err != nil {
			s.log("play: following the room: %v", err)
		}
	}()
	return nil
}

// streamGateway returns where a friend's stream of a queue item plays from,
// once it is under way.
func (s *Service) streamGateway(item protocol.PlaylistItem) string {
	if item.Media == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if stream := s.stream; s.streamUnderwayLocked() && stream.media.Fingerprint == item.Media.Fingerprint {
		return stream.gateway.URL()
	}
	return ""
}

// activeStreamGateway returns where the friend's stream under way plays
// from, whatever it is of.
func (s *Service) activeStreamGateway() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.streamUnderwayLocked() {
		return s.stream.gateway.URL()
	}
	return ""
}

func (s *Service) streamUnderwayLocked() bool {
	stream := s.stream
	return stream != nil && stream.gateway != nil && (stream.phase == streamActive || stream.phase == streamResuming)
}

// playerWithMedia returns the player when it shows media or is loading it.
// A player with nothing loaded, such as after the file ended, is treated
// like no player: room controls are published, and Play opens the media.
func (s *Service) playerWithMedia() (*faroclient.Client, player.Player, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil || s.player == nil || s.currentSource == "" && !s.openingMedia {
		return nil, nil, errors.New("no media is loaded")
	}
	return s.client, s.player, nil
}

func (s *Service) Seek(seconds float64) error {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return errors.New("seek position must be a number")
	}
	seconds = max(seconds, 0)
	client, mediaPlayer, err := s.playerWithMedia()
	if err != nil {
		// Like pause and speed, the position is room state: with no local
		// player it is still published, and players follow it when opened.
		client, err = s.connected()
		if err != nil {
			return err
		}
		snapshot := localClockSnapshot(client)
		return client.SetPlayback(protocol.PlaybackSet{
			PositionSeconds: seconds, Paused: snapshot.Playback.Paused,
			Rate: normalizedRate(snapshot.Playback.Rate), Seek: true,
		})
	}
	if s.playingLive() {
		return errLiveControl
	}
	ctx, cancel := context.WithTimeout(s.root, 3*time.Second)
	defer cancel()
	s.syncApplyMu.Lock()
	defer s.syncApplyMu.Unlock()
	mediaPlayer = s.tracked(mediaPlayer)
	if err := mediaPlayer.Seek(ctx, seconds); err != nil {
		return err
	}
	state, err := mediaPlayer.State(ctx)
	if err != nil {
		return err
	}
	return client.SetPlayback(protocol.PlaybackSet{PositionSeconds: seconds, Paused: state.Paused, Rate: publishedRate(client, state.Rate), Seek: true})
}

func (s *Service) SetRate(rate float64) error {
	if rate < MinPlaybackRate || rate > MaxPlaybackRate {
		return errors.New("playback rate must be between 0.25 and 4")
	}
	rate = math.Round(rate*100) / 100
	client, mediaPlayer, err := s.playerWithMedia()
	if err != nil {
		// Speed is room state: with no local player it is still published, and
		// every player (including this one, once opened) follows it.
		client, err = s.connected()
		if err != nil {
			return err
		}
		snapshot := localClockSnapshot(client)
		return client.SetPlayback(protocol.PlaybackSet{PositionSeconds: snapshot.Playback.PositionSeconds, Paused: snapshot.Playback.Paused, Rate: rate})
	}
	if s.playingLive() {
		return errLiveControl
	}
	ctx, cancel := context.WithTimeout(s.root, 3*time.Second)
	defer cancel()
	s.syncApplyMu.Lock()
	defer s.syncApplyMu.Unlock()
	mediaPlayer = s.tracked(mediaPlayer)
	if err := mediaPlayer.SetRate(ctx, rate); err != nil {
		return err
	}
	state, err := mediaPlayer.State(ctx)
	if err != nil {
		return err
	}
	return client.SetPlayback(protocol.PlaybackSet{PositionSeconds: state.PositionSeconds, Paused: state.Paused, Rate: rate})
}

func (s *Service) ParticipantInvite() (string, error) {
	s.mu.RLock()
	value, hosted := s.invite, s.serverStatus
	s.mu.RUnlock()
	if hosted.Running && hosted.ShareInvite != "" {
		if shared, err := invite.Parse(hosted.ShareInvite); err == nil {
			value = shared
		}
	}
	if value.Address == "" {
		return "", errors.New("not connected")
	}
	value.OwnerToken = ""
	return invite.Format(value)
}

// Playback rates every participant's player can follow: the room protocol
// accepts 0.25 to 4 times normal speed.
const (
	MinPlaybackRate = 0.25
	MaxPlaybackRate = 4.0
)

// RateRange describes the playback speeds the page may offer.
type RateRange struct {
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
	Supported bool    `json:"supported"`
}

// PlaybackRateRange reports the speeds this participant can set. A player
// without rate control (for example a VLC build whose remote interface lacks
// the rate command) cannot change speed at all.
func (s *Service) PlaybackRateRange() RateRange {
	s.mu.RLock()
	mediaPlayer := s.player
	s.mu.RUnlock()
	supported := mediaPlayer == nil || mediaPlayer.Capabilities().PlaybackRate
	return RateRange{Min: MinPlaybackRate, Max: MaxPlaybackRate, Supported: supported}
}
