package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/buildinfo"
	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/invite"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	tailcattransport "github.com/Pouya-Amiri/Faro/internal/streamtransport/tailcat"
	"github.com/Pouya-Amiri/Faro/internal/syncer"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

func (s *Service) Connect(request ConnectionRequest) error {
	parsed, err := invite.Parse(request.Invite)
	if err != nil {
		return err
	}
	if strings.TrimSpace(request.Name) == "" {
		return errors.New("name is required")
	}
	// An attached window needs no platform-specific launcher discovery.
	if s.attachedPlayer {
		request.Player = "faro-player"
	} else if err := validatePlayer(request.Player); err != nil {
		return err
	}
	// Precached files are local copies the room's queue may need.
	s.loadPrecache()
	if request.ClientVersion == "" {
		request.ClientVersion = buildinfo.EffectiveVersion()
	}
	// Leaving the current room also cancels an attempt still in progress:
	// the newest Connect is the one that counts.
	s.Disconnect()
	ctx, cancel := context.WithCancel(s.root)
	s.mu.Lock()
	s.connectAttempt++
	attempt := s.connectAttempt
	s.connectCancel = cancel
	s.mu.Unlock()
	// A room this device owns is rejoined as its owner, whatever invite
	// leads there. A remembered capability the room no longer accepts, as
	// when it closed and someone else opened it again, is forgotten.
	ownerToken := parsed.OwnerToken
	if ownerToken == "" {
		ownerToken = s.savedOwnerToken(parsed)
	}
	connect := func(ownerToken string) (*faroclient.Client, error) {
		return faroclient.Connect(ctx, faroclient.Config{
			DialContext: tailcattransport.RoomDialer(parsed.Tailcat),
			Address:     parsed.Address, Fingerprint: parsed.Fingerprint,
			JoinToken: parsed.JoinToken, OwnerToken: ownerToken,
			Name: request.Name, Room: parsed.Room, ClientVersion: request.ClientVersion,
			Capabilities: roomCapabilities, Identity: s.identity,
		})
	}
	client, err := connect(ownerToken)
	if err != nil && ownerToken != "" && parsed.OwnerToken == "" && rejectedOwnerToken(err) {
		s.rememberOwnerToken(parsed, "")
		ownerToken = ""
		client, err = connect("")
	}
	s.mu.Lock()
	current := s.connectAttempt == attempt && ctx.Err() == nil
	if s.connectAttempt == attempt {
		s.connectCancel = nil
	}
	if !current || err != nil {
		s.mu.Unlock()
		if client != nil {
			_ = client.Close()
		}
		cancel()
		if !current {
			return ErrConnectCancelled
		}
		return err
	}
	if preferences := request.Preferences; preferences != nil {
		s.sponsorBlock, s.autoOffer = preferences.SponsorBlock, preferences.AutoOffer
		s.streamCache = cacheOptions(preferences.StreamCacheLimit)
		if preferences.EndOfFile.valid() {
			s.endOfFile = preferences.EndOfFile
		}
		if height := validHeight(preferences.YouTubeMaxHeight); height >= 0 {
			s.youtubeMaxHeight = height
		}
		for source, height := range preferences.YouTubeQualities {
			if youtube.IsURL(source) && validHeight(height) == height {
				s.youtubeQualities[source] = height
			}
		}
	}
	welcome := client.Welcome()
	s.sessionCtx, s.cancel, s.client, s.player, s.sync = ctx, cancel, client, nil, nil
	s.playerCancel = nil
	s.playerContext = nil
	s.playerDismissed = false
	s.playerCloseGeneration = 0
	s.wheelID = ""
	s.invite = parsed
	s.ownerToken = welcome.OwnerToken
	if s.ownerToken == "" {
		s.ownerToken = ownerToken
	}
	s.lastPlayer = player.State{}
	s.lastRemoteRevision = 0
	s.expectedPause, s.expectedSeek, s.expectedRate = nil, nil, nil
	s.selectedItem, s.selectedItemIdentity = "", ""
	s.currentSource = ""
	s.manualSource = ""
	// Substitutes belong to the queue items of one room session.
	s.substitutes = make(map[string]substitute)
	s.queueUndo = nil
	s.timeline, s.substituting = timeline{}, false
	s.sponsorSegments = nil
	s.lastSponsorEnd = 0
	s.openingMedia = false
	s.transitionPaused = nil
	s.localPlaybackPending = false
	s.request = request
	s.mu.Unlock()
	if request.Preferences != nil {
		s.SetChatOverlayEnabled(request.Preferences.ChatOverlay)
	}
	if ownerToken := s.currentOwnerToken(); ownerToken != "" {
		s.rememberOwnerToken(parsed, ownerToken)
	}
	s.log("room: connected")
	go s.restoreHostedQueue(client)
	go s.consumeClient(ctx, client)
	go s.applySelectedPlaylist(ctx, client)
	go s.reconcilePlaylistStreams(ctx, client)
	go s.syncLoop(ctx)
	s.emitConnection("connected", 0, "")
	s.emitSnapshot()
	return nil
}

// ErrConnectCancelled is returned by Connect after CancelConnect.
var ErrConnectCancelled = errors.New("connection cancelled")

// CancelConnect stops a connection attempt in progress, including starting
// the local server it would connect to. A connected room is not affected.
func (s *Service) CancelConnect() {
	s.mu.Lock()
	cancelConnect := s.connectCancel
	var cancelServer context.CancelFunc
	if s.serverStarting {
		cancelServer = s.serverCancel
	}
	s.mu.Unlock()
	if cancelConnect != nil {
		cancelConnect()
	}
	if cancelServer != nil {
		cancelServer()
	}
}

func (s *Service) consumeClient(ctx context.Context, client *faroclient.Client) {
	playlistUpdates := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-playlistUpdates:
				s.startSelectedPlaylist(ctx, client)
				s.showPlayerQueue(client.Snapshot().Playlist)
			case <-client.Done():
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		select {
		case event := <-client.Events():
			if event.Type == protocol.TypePong {
				// Clock samples change no room state; re-rendering the whole UI
				// every ping interval only causes flicker.
				continue
			}
			if event.StreamRequest != nil {
				go s.handleStreamRequest(ctx, client, *event.StreamRequest)
			}
			if event.StreamGrant != nil && !s.routePrecacheGrant(*event.StreamGrant) {
				go s.activateStream(ctx, client, *event.StreamGrant)
			}
			if event.StreamRevoked != nil {
				s.routePrecacheRevoked(*event.StreamRevoked)
				go s.handleStreamRevoked(client, *event.StreamRevoked)
			}
			if event.Type == protocol.TypePlaybackUpdated {
				snapshot := client.Snapshot()
				var err error
				if s.shouldApplyRemote(snapshot) {
					err = s.applyRemote(ctx, snapshot.Playback, snapshot.Playback.Seek)
				}
				if err != nil {
					s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "player_sync", Message: err.Error()}})
				}
			}
			if event.Type == protocol.TypePlaylistUpdated || event.Type == protocol.TypeStateSnapshot {
				select {
				case playlistUpdates <- struct{}{}:
				default:
				}
			}
			if event.Type == protocol.TypePlaylistUpdated || event.Type == protocol.TypeStateSnapshot || event.Type == protocol.TypeStreamOffersUpdated {
				go s.reconcilePlaylistStreams(ctx, client)
			}
			if event.Type == protocol.TypePlaylistUpdated || event.Type == protocol.TypePlaybackUpdated {
				s.keepHostedQueue(client)
			}
			switch event.Type {
			case protocol.TypePlaylistUpdated, protocol.TypeStateSnapshot, protocol.TypeStreamOffersUpdated,
				protocol.TypeMediaUpdated, protocol.TypeParticipantsUpdated:
				s.scheduleAutoOffer(ctx, client)
			}
			if event.Chat != nil {
				s.sink(Event{Kind: "chat", Chat: event.Chat})
				s.showChatInPlayer(event.Chat)
			}
			if event.Activity != nil {
				// The activity arrives after the playlist and playback updates
				// it describes, so the selected item is applied again once the
				// dismissal is lifted.
				if event.Activity.Action == protocol.ActivityPlaylistPlayed || event.Activity.Action == protocol.ActivityPlaybackResumed {
					s.resumeStreamingIntent()
				}
				if s.applyActivityPlaybackIntent(client, *event.Activity) {
					select {
					case playlistUpdates <- struct{}{}:
					default:
					}
					go s.reconcilePlaylistStreams(ctx, client)
				}
				s.sink(Event{Kind: "activity", Activity: event.Activity})
			}
			if event.Error != nil {
				if event.Error.Code == protocol.ErrorKicked {
					// The server closes the connection next; leaving now keeps
					// the client from reconnecting into the room it was
					// removed from.
					s.leaveAfterKick(client)
					s.sink(Event{Kind: "error", Error: event.Error})
					return
				}
				s.sink(Event{Kind: "error", Error: event.Error})
			}
			if event.Wheel != nil {
				s.applyWheelPlaybackIntent(*event.Wheel)
				s.sink(Event{Kind: "wheel", Wheel: event.Wheel, ServerNowUnixMs: client.ServerNow().UnixMilli()})
			}
			if changesRoomState(event.Type) {
				s.emitSnapshot()
			}
		case <-client.Done():
			if fatal := client.FatalError(); fatal != nil && fatal.Code == protocol.ErrorKicked {
				// The kick event is dropped when this loop was busy as the
				// connection closed; rejoining would undo the kick.
				s.leaveAfterKick(client)
				s.sink(Event{Kind: "error", Error: fatal})
				return
			}
			if ctx.Err() == nil {
				s.reconnect(ctx, client)
			}
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) applyRemote(ctx context.Context, playback protocol.Playback, forceSeek bool) error {
	s.syncApplyMu.Lock()
	defer s.syncApplyMu.Unlock()
	s.mu.RLock()
	controller := s.sync
	client := s.client
	mediaPlayer := s.player
	blocked := s.openingMedia || s.localPlaybackPending
	s.mu.RUnlock()
	if blocked {
		return nil
	}
	// An update can wait behind a local seek or a newer room update.
	// Applying it now would undo that command or restart an ended file.
	if controller == nil || client != nil && client.Snapshot().Playback.Revision > playback.Revision {
		return nil
	}
	applyCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if mediaPlayer != nil {
		// The user's own change wins: it is published once the player's
		// next event delivers it, and the room is followed again after.
		state, err := s.tracked(mediaPlayer).State(applyCtx)
		if err == nil && s.unobservedLocalChange(state) {
			return nil
		}
		if err == nil && client != nil && pastTheEnd(state, playback.PositionAt(client.ServerNow())) {
			// The player waits on the last frame; there is nothing past it
			// to follow, though the room's clock runs on.
			controller.Rest()
			return nil
		}
	}
	s.mu.RLock()
	live := s.currentLive
	s.mu.RUnlock()
	var err error
	if live {
		err = controller.FollowLive(applyCtx, playback)
	} else {
		err = controller.ApplyRemote(applyCtx, playback, forceSeek)
	}
	if err == nil {
		s.mu.Lock()
		s.lastRemoteRevision = playback.Revision
		s.mu.Unlock()
	}
	return err
}

func (s *Service) shouldApplyRemote(snapshot protocol.Snapshot) bool {
	s.mu.RLock()
	blocked := s.openingMedia || s.localPlaybackPending
	controller := s.sync
	s.mu.RUnlock()
	return !blocked && controller != nil && mediaMatchesController(snapshot)
}

func (s *Service) syncLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastError := ""
	for {
		select {
		case <-ticker.C:
			client, _ := s.currentConnection()
			if client == nil {
				continue
			}
			snapshot := client.Snapshot()
			if !s.shouldApplyRemote(snapshot) {
				s.reportSync(SyncStatus{State: "idle"})
				continue
			}
			s.mu.RLock()
			force := snapshot.Playback.Seek && snapshot.Playback.SetBy != snapshot.SelfID && snapshot.Playback.Revision != s.lastRemoteRevision
			controller := s.sync
			s.mu.RUnlock()
			err := s.applyRemote(ctx, snapshot.Playback, force)
			if controller != nil {
				s.reportSync(syncStatusOf(controller.Status()))
			}
			if err != nil && err.Error() != lastError {
				lastError = err.Error()
				s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "player_sync", Message: lastError}})
			} else if err == nil {
				lastError = ""
			}
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) reconnect(ctx context.Context, failed *faroclient.Client) {
	s.mu.Lock()
	if s.client != failed || s.sessionCtx != ctx {
		s.mu.Unlock()
		return
	}
	streamInterrupted := s.stream != nil && s.stream.gateway != nil && s.currentSource == s.stream.gateway.URL()
	closeStreams := s.detachStreamingLocked()
	mediaPlayer := s.player
	// A failed client is no longer an authoritative snapshot source. Clear both
	// pointers before backoff so the player loop cannot repeatedly apply the
	// final state cached by the closed connection.
	s.client = nil
	s.sync = nil
	s.localPlaybackPending = false
	s.mu.Unlock()
	s.log("room: connection lost; reconnecting")
	closeStreams()
	if streamInterrupted && mediaPlayer != nil {
		pauseCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = mediaPlayer.SetPaused(pauseCtx, true)
		cancel()
	}
	for attempt := 1; ; attempt++ {
		s.mu.RLock()
		if s.sessionCtx != ctx || s.client != nil {
			s.mu.RUnlock()
			return
		}
		request, parsed, ownerToken := s.request, s.invite, s.ownerToken
		s.mu.RUnlock()
		delay := reconnectDelay(attempt)
		s.emitConnection("reconnecting", attempt, fmt.Sprintf("retrying in %s", delay))
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
		client, err := faroclient.Connect(ctx, faroclient.Config{
			DialContext: tailcattransport.RoomDialer(parsed.Tailcat),
			Address:     parsed.Address, Fingerprint: parsed.Fingerprint,
			JoinToken: parsed.JoinToken, OwnerToken: ownerToken,
			Name: request.Name, Room: parsed.Room, ClientVersion: request.ClientVersion,
			Capabilities: roomCapabilities, Identity: s.identity,
		})
		if err != nil && ownerToken != "" && rejectedOwnerToken(err) {
			// The room closed and someone else opened it again: rejoin it
			// as a member rather than not at all.
			s.rememberOwnerToken(parsed, "")
			s.mu.Lock()
			if s.sessionCtx == ctx {
				s.ownerToken = ""
			}
			s.mu.Unlock()
			continue
		}
		if err != nil {
			if message, permanent := permanentConnectFailure(err); permanent {
				s.emitConnection("disconnected", attempt, message)
				s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "connection_rejected", Message: message}})
				return
			}
			s.emitConnection("reconnecting", attempt, err.Error())
			continue
		}
		welcome := client.Welcome()
		s.mu.Lock()
		if s.sessionCtx != ctx || s.client != nil || ctx.Err() != nil {
			s.mu.Unlock()
			_ = client.Close()
			return
		}
		s.client = client
		mediaPlayer := s.player
		if mediaPlayer != nil {
			s.sync = syncer.New(s.tracked(mediaPlayer), client, client.ServerNow)
		} else {
			s.sync = nil
		}
		if welcome.OwnerToken != "" {
			s.ownerToken = welcome.OwnerToken
		}
		s.mu.Unlock()
		if welcome.OwnerToken != "" {
			s.rememberOwnerToken(parsed, welcome.OwnerToken)
		}
		if mediaPlayer != nil && !streamInterrupted {
			s.republishMedia(client)
		}
		s.emitConnection("connected", attempt, "connection restored")
		if streamInterrupted {
			s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "stream_unavailable", Message: "The connection changed, so the media stream must be requested again."}})
		}
		s.emitSnapshot()
		go s.consumeClient(ctx, client)
		go s.applySelectedPlaylist(ctx, client)
		go s.reconcilePlaylistStreams(ctx, client)
		return
	}
}

// republishMedia announces what the player shows through a new connection.
// The server's record of this participant starts empty after a reconnect,
// so the media committed before the connection dropped is announced again,
// exactly as it was: the queue item's identity, not whatever the file on
// disk would identify as.
func (s *Service) republishMedia(client *faroclient.Client) {
	s.mu.RLock()
	gen, last := s.mediaGen, s.published
	s.mu.RUnlock()
	if last.media == nil || last.gen != gen {
		return
	}
	if err := s.publishMedia(client, gen, last.media); err != nil {
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "media_publish", Message: err.Error()}})
	}
}

func (s *Service) currentConnection() (*faroclient.Client, *syncer.Controller) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.client, s.sync
}

func (s *Service) emitConnection(state string, attempt int, message string) {
	s.sink(Event{Kind: "connection", Connection: &ConnectionStatus{State: state, Attempt: attempt, Message: message}})
}

func (s *Service) connected() (*faroclient.Client, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil {
		return nil, errors.New("not connected")
	}
	return s.client, nil
}

type playerStartIntent uint8

const (
	playerStartAutomatic playerStartIntent = iota
	playerStartExplicit
)

var errPlayerDismissed = errors.New("player was closed; Open player brings it back")

func (s *Service) applyWheelPlaybackIntent(wheel protocol.PlaylistWheel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch wheel.Phase {
	case protocol.PlaylistWheelStarted:
		s.wheelID = wheel.ID
		s.wheelCloseGeneration = s.playerCloseGeneration
	case protocol.PlaylistWheelCompleted:
		if s.wheelID != wheel.ID || s.wheelCloseGeneration == s.playerCloseGeneration {
			s.playerDismissed = false
		}
		s.wheelID = ""
	case protocol.PlaylistWheelCancelled:
		if s.wheelID == wheel.ID {
			s.wheelID = ""
		}
	}
}

// applyActivityPlaybackIntent lifts a closed player's dismissal when someone
// else starts playback, by playing a queue item or resuming the room, the way
// a wheel winner does. It reports whether the dismissal was lifted.
func (s *Service) applyActivityPlaybackIntent(client *faroclient.Client, activity protocol.ActivityMessage) bool {
	if activity.Action != protocol.ActivityPlaylistPlayed && activity.Action != protocol.ActivityPlaybackResumed {
		return false
	}
	if activity.ParticipantID == "" || activity.ParticipantID == client.Snapshot().SelfID {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != client || !s.playerDismissed || s.player != nil {
		return false
	}
	s.playerDismissed = false
	return true
}

func (s *Service) ensurePlayer(intent playerStartIntent) (*faroclient.Client, player.Player, error) {
	s.playerLifecycleMu.Lock()
	defer s.playerLifecycleMu.Unlock()

	s.mu.RLock()
	client, mediaPlayer, sessionCtx, request := s.client, s.player, s.sessionCtx, s.request
	dismissed := s.playerDismissed
	s.mu.RUnlock()
	if client == nil || sessionCtx == nil {
		return nil, nil, errors.New("not connected")
	}
	if mediaPlayer == nil && dismissed && intent == playerStartAutomatic {
		return nil, nil, errPlayerDismissed
	}
	if mediaPlayer != nil {
		checkCtx, cancel := context.WithTimeout(sessionCtx, time.Second)
		_, err := mediaPlayer.State(checkCtx)
		cancel()
		if err == nil {
			return client, mediaPlayer, nil
		}
		s.mu.Lock()
		oldCancel := s.playerCancel
		s.player, s.playerCancel, s.sync = nil, nil, nil
		s.playerContext = nil
		s.playerDismissed = intent == playerStartAutomatic
		s.cancelLoadLocked()
		s.invalidateMediaLocked()
		s.mu.Unlock()
		if oldCancel != nil {
			oldCancel()
		}
		_ = mediaPlayer.Close()
		s.sink(Event{Kind: "player", Player: &PlayerStatus{}})
		if intent == playerStartAutomatic {
			return nil, nil, errPlayerDismissed
		}
	}
	s.mu.Lock()
	s.playerDismissed = false
	s.mu.Unlock()
	started, err := s.startPlayerFor(client, sessionCtx, request, nil)
	if err != nil {
		return nil, nil, err
	}
	return client, started, nil
}

// startPlayerFor starts a player for request and makes it the player of
// the session, in place of replaced, which the caller then closes. The
// caller holds playerLifecycleMu.
func (s *Service) startPlayerFor(client *faroclient.Client, sessionCtx context.Context, request ConnectionRequest, replaced player.Player) (player.Player, error) {
	playerCtx, playerCancel := context.WithCancel(sessionCtx)
	started, err := s.startPlayer(playerCtx, request)
	if err != nil {
		playerCancel()
		return nil, err
	}
	s.mu.Lock()
	if s.client != client || s.sessionCtx != sessionCtx || s.player != replaced {
		s.mu.Unlock()
		playerCancel()
		_ = started.Close()
		return nil, errors.New("connection changed while starting player")
	}
	if replaced != nil {
		// What the old player showed is gone with it.
		s.cancelLoadLocked()
		s.invalidateMediaLocked()
	}
	s.player, s.playerCancel = started, playerCancel
	s.playerContext = playerCtx
	s.playerDismissed = false
	s.request = request
	s.sync = syncer.New(s.tracked(started), client, client.ServerNow)
	s.lastPlayer = player.State{}
	s.lastRemoteRevision = 0
	s.expectedPause, s.expectedSeek, s.expectedRate = nil, nil, nil
	s.endHeld = false
	s.mu.Unlock()
	go s.applyEndHold(started)
	go s.consumePlayer(playerCtx, started)
	go s.showPlayerQueue(client.Snapshot().Playlist)
	s.sink(Event{Kind: "player", Player: &PlayerStatus{Open: true}})
	return started, nil
}

// ChangePlayer switches the media player this participant uses in the room.
// A player that is open is replaced only once the new one has started, so a
// player that fails to start leaves the working one alone and the error is
// returned. What the room shows then opens in the new player where the room
// is; the room's playback is not touched. Outside a room there is nothing
// to switch: the next room starts with the request's player.
func (s *Service) ChangePlayer(name, executable string, args []string) error {
	if err := validatePlayer(name); err != nil {
		return err
	}
	s.playerLifecycleMu.Lock()
	s.mu.Lock()
	if s.sessionCtx == nil {
		s.mu.Unlock()
		s.playerLifecycleMu.Unlock()
		return nil
	}
	request := s.request
	request.Player, request.Executable = name, strings.TrimSpace(executable)
	request.PlayerArgs = append([]string(nil), args...)
	current, client, sessionCtx, oldCancel := s.player, s.client, s.sessionCtx, s.playerCancel
	if current == nil {
		// Nothing is open: the new player starts when something plays.
		s.request = request
		s.mu.Unlock()
		s.playerLifecycleMu.Unlock()
		return nil
	}
	s.mu.Unlock()
	s.log("player: switching to %s", name)
	_, err := s.startPlayerFor(client, sessionCtx, request, current)
	s.playerLifecycleMu.Unlock()
	if err != nil {
		s.log("player: %s did not start: %v", name, err)
		return err
	}
	if oldCancel != nil {
		oldCancel()
	}
	_ = current.Close()
	if _, err := s.showRoomMedia(client); err != nil {
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "open_media", Message: err.Error()}})
	}
	return nil
}

// releasePlayer closes target if it is still the player. closedByUser means
// the player went away on its own (its window was closed or it exited):
// automatic playback stays off until someone plays something, and the room
// is paused, since this participant stopped watching. Otherwise an obsolete
// player is being retired automatically, which must not touch the room's
// playback that the current selection now owns.
func (s *Service) releasePlayer(target player.Player, message string, closedByUser bool) {
	s.playerLifecycleMu.Lock()
	defer s.playerLifecycleMu.Unlock()
	s.mu.Lock()
	if s.player != target {
		s.mu.Unlock()
		return
	}
	client, cancel := s.client, s.playerCancel
	s.player, s.playerCancel, s.sync = nil, nil, nil
	s.playerContext = nil
	s.playerDismissed = closedByUser
	if closedByUser {
		s.playerCloseGeneration++
	} else {
		s.manualSource = ""
	}
	s.cancelLoadLocked()
	gen := s.invalidateMediaLocked()
	s.localPlaybackPending = false
	s.lastPlayer = player.State{}
	s.lastRemoteRevision = 0
	s.expectedPause, s.expectedSeek, s.expectedRate = nil, nil, nil
	s.openingMedia = false
	s.transitionPaused = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	_ = target.Close()
	if client != nil {
		if closedByUser {
			snapshot := localClockSnapshot(client)
			if canControlPlayback(snapshot) && !snapshot.Playback.Paused {
				_ = client.SetPlayback(protocol.PlaybackSet{
					PositionSeconds: snapshot.Playback.PositionSeconds, Paused: true,
					Rate: normalizedRate(snapshot.Playback.Rate),
				})
			}
		}
		_ = s.publishMedia(client, gen, nil)
	}
	s.sink(Event{Kind: "player", Player: &PlayerStatus{}})
	if message != "" {
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "player_closed", Message: message}})
	}
}

// PlayerOpen reports whether a player is open in the room.
func (s *Service) PlayerOpen() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.player != nil
}

func (s *Service) leaveAfterKick(client *faroclient.Client) {
	s.mu.RLock()
	current := s.client == client
	s.mu.RUnlock()
	if current {
		s.Disconnect()
	}
}

func (s *Service) emitSnapshot() {
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	if client == nil {
		return
	}
	snapshot := localClockSnapshot(client)
	s.sink(Event{Kind: "snapshot", Snapshot: &snapshot, ServerNowUnixMs: client.ServerNow().UnixMilli()})
}

func localClockSnapshot(client *faroclient.Client) protocol.Snapshot {
	snapshot := client.Snapshot()
	snapshot.Playback.PositionSeconds = client.PlaybackPosition()
	snapshot.Playback.UpdatedAtUnixMs = time.Now().UnixMilli()
	return snapshot
}

// Disconnect leaves the room, cancelling a connection attempt in progress.
func (s *Service) Disconnect() {
	s.playerLifecycleMu.Lock()
	s.mu.Lock()
	cancel, playerCancel, client, mediaPlayer := s.cancel, s.playerCancel, s.client, s.player
	connectCancel := s.connectCancel
	s.connectAttempt++
	s.connectCancel = nil
	closeStreams := s.detachStreamingLocked()
	s.cancelLoadLocked()
	s.invalidateMediaLocked()
	s.sessionCtx, s.cancel, s.playerCancel, s.client, s.player, s.sync = nil, nil, nil, nil, nil, nil
	s.playerContext = nil
	s.playerDismissed = false
	s.syncState, s.syncDrift = "", 0
	s.mu.Unlock()
	s.playerLifecycleMu.Unlock()
	if connectCancel != nil {
		connectCancel()
	}
	if cancel != nil {
		cancel()
		s.log("room: left")
	}
	if playerCancel != nil {
		playerCancel()
	}
	if client != nil {
		_ = client.Close()
	}
	if mediaPlayer != nil {
		_ = mediaPlayer.Close()
	}
	closeStreams()
}

// InRoom reports whether this participant is in a room, including while it
// reconnects to one.
func (s *Service) InRoom() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessionCtx != nil
}

// Shutdown leaves the room as Faro quits. A room this Faro hosts closes,
// but is kept to be hosted again with the same invite.
func (s *Service) Shutdown() {
	s.leaveRoom(true)
	s.cancelPrecacheJobs()
}

// LeaveRoom leaves the room on purpose. A room this Faro hosts closes for
// good: its invites stop working.
func (s *Service) LeaveRoom() {
	s.leaveRoom(false)
}

func (s *Service) leaveRoom(keepHosted bool) {
	if keepHosted {
		// Save the queue as it is now: an edit still waiting to be written,
		// and how far playback got, would otherwise be lost.
		s.mu.RLock()
		client := s.client
		s.mu.RUnlock()
		if client != nil {
			s.saveHostedQueue(client)
		}
	}
	s.Disconnect()
	s.mu.Lock()
	hosted := s.hosting
	s.hosting = hosting{}
	if s.hostedQueueTimer != nil {
		s.hostedQueueTimer.Stop()
		s.hostedQueueTimer = nil
	}
	s.mu.Unlock()
	if hosted.key != "" {
		if keepHosted {
			s.updateHostedRoom(hosted.key, func(room *hostedRoom) { room.Seen = time.Now() })
		} else {
			s.updateHostedRoom(hosted.key, nil)
		}
	}
	s.StopServer()
	// Invites describe the room just left; copying one afterwards would hand
	// out a stale (or, with the owner token, sensitive) link.
	s.mu.Lock()
	s.invite, s.ownerToken = invite.Invite{}, ""
	s.mu.Unlock()
}

// reconnectDelay grows by a second per attempt up to 15 s, with jitter so a
// room whose server restarted is not hit by every client at once.
func reconnectDelay(attempt int) time.Duration {
	base := time.Duration(min(attempt, 15)) * time.Second
	return time.Duration(float64(base) * (0.8 + 0.4*rand.Float64()))
}

// roomCapabilities are the protocol extensions this app asks rooms for.
var roomCapabilities = []protocol.Capability{protocol.CapabilityMediaStreamV1, protocol.CapabilityMediaAvailabilityV1, protocol.CapabilityRoomBanV1}

// permanentConnectFailure explains a reconnect failure that retrying cannot
// fix, such as a host restarting Easy hosting (new join token and address).
func permanentConnectFailure(err error) (string, bool) {
	if errors.Is(err, faroclient.ErrFingerprintMismatch) {
		return "The server's identity changed since this invite was made. Ask for a new invite to rejoin.", true
	}
	var rejected *faroclient.RejectedError
	if !errors.As(err, &rejected) || !rejected.Permanent() {
		return "", false
	}
	switch rejected.Code {
	case "unauthorized":
		return "This invite no longer works; the host may have restarted hosting. Ask for a new invite to rejoin.", true
	case protocol.ErrorBanned:
		return "You were banned from this room.", true
	}
	return "This version of Faro cannot rejoin the room: " + rejected.Message, true
}

// changesRoomState reports whether a server message can change the room
// snapshot. Chat, activity, errors and directed stream messages carry their
// own events; sending the whole snapshot for them only re-renders the UI.
func changesRoomState(messageType protocol.MessageType) bool {
	switch messageType {
	case protocol.TypeChatMessage, protocol.TypeActivityMessage, protocol.TypeError,
		protocol.TypeStreamRequested, protocol.TypeStreamGranted, protocol.TypeStreamRevoked:
		return false
	}
	return true
}

func syncStatusOf(status syncer.Status) SyncStatus {
	switch {
	case status.MeasuredAt.IsZero():
		return SyncStatus{State: "idle"}
	case status.Buffering:
		return SyncStatus{State: "buffering"}
	case status.Live:
		return SyncStatus{State: "live"}
	case status.InSync():
		return SyncStatus{State: "synced", DriftSeconds: status.DriftSeconds}
	}
	return SyncStatus{State: "catching-up", DriftSeconds: status.DriftSeconds}
}

// reportSync tells the page when the sync state changes, or when the drift
// its tooltip shows has moved by a visible amount. Drift jitter below that is
// not worth a message every second.
func (s *Service) reportSync(status SyncStatus) {
	s.mu.Lock()
	changed := s.syncState != status.State || math.Abs(s.syncDrift-status.DriftSeconds) >= syncDriftStep
	if changed {
		s.syncState, s.syncDrift = status.State, status.DriftSeconds
	}
	s.mu.Unlock()
	if changed {
		s.sink(Event{Kind: "sync", Sync: &status})
	}
}

// syncDriftStep is the smallest drift change worth showing in the tooltip.
const syncDriftStep = 0.05
