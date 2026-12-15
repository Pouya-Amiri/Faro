package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/invite"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/streamtransport"
	"github.com/Pouya-Amiri/Faro/internal/syncer"
)

type lifecyclePlayer struct {
	mu     sync.Mutex
	state  player.State
	events chan player.Event
}

func newLifecyclePlayer() *lifecyclePlayer {
	return &lifecyclePlayer{state: player.State{Paused: true, Rate: 1, ObservedAt: time.Now()}, events: make(chan player.Event, 4)}
}

func (p *lifecyclePlayer) Capabilities() player.Capabilities {
	return player.Capabilities{PlaybackRate: true, URLs: true}
}
func (p *lifecyclePlayer) State(context.Context) (player.State, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state, nil
}
func (p *lifecyclePlayer) SetPaused(_ context.Context, value bool) error {
	p.mu.Lock()
	p.state.Paused = value
	p.mu.Unlock()
	return nil
}
func (p *lifecyclePlayer) Seek(_ context.Context, value float64) error {
	p.mu.Lock()
	p.state.PositionSeconds = value
	p.mu.Unlock()
	return nil
}
func (p *lifecyclePlayer) SetRate(_ context.Context, value float64) error {
	p.mu.Lock()
	p.state.Rate = value
	p.mu.Unlock()
	return nil
}
func (p *lifecyclePlayer) Open(_ context.Context, source string) error {
	p.mu.Lock()
	p.state.Source = source
	p.state.Title = "Test media"
	p.state.DurationSeconds = 120
	p.state.ObservedAt = time.Now()
	p.mu.Unlock()
	return nil
}
func (p *lifecyclePlayer) Events() <-chan player.Event { return p.events }
func (p *lifecyclePlayer) Close() error                { return nil }

func TestEmbeddedServerCreatesLocalAndShareInvites(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "watch.example.test", Protected: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.StopServer)
	local, err := invite.Parse(status.LocalInvite)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := invite.Parse(status.ShareInvite)
	if err != nil {
		t.Fatal(err)
	}
	if local.JoinToken == "" || local.JoinToken != shared.JoinToken || local.Fingerprint != shared.Fingerprint {
		t.Fatalf("local and share invites do not describe one protected server: %#v %#v", local, shared)
	}
	if shared.Room != hostedRoomID || !strings.HasPrefix(shared.Address, "watch.example.test:") {
		t.Fatalf("unexpected share invite: %#v", shared)
	}
}

func TestAppStreamsOfferedFileThroughFakeTransport(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	host := New(context.Background(), nil)
	viewer := New(context.Background(), nil)
	host.streamFactory, viewer.streamFactory = network, network
	status, err := host.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "localhost",
		StreamingDERPMapURL: "https://derp.example.test/map.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Viewer", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	content := []byte(strings.Repeat("streamed-media-", 20000))
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.offerStreamForItem(path, 1, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var offerID string
	for offerID == "" {
		snapshot, snapshotErr := viewer.Snapshot()
		if snapshotErr != nil {
			t.Fatal(snapshotErr)
		}
		offers := snapshot.StreamOffers
		if len(offers) != 0 {
			offerID = offers[0].ID
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("viewer did not receive stream offer")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := viewer.StreamFromOffer(offerID); err != nil {
		t.Fatal(err)
	}
	var gatewayURL string
	for gatewayURL == "" {
		viewer.mu.RLock()
		if viewer.streamGatewayLocked() != nil {
			gatewayURL = viewer.streamGatewayLocked().URL()
		}
		viewer.mu.RUnlock()
		if gatewayURL != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("viewer stream gateway did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	request, err := http.NewRequest(http.MethodGet, gatewayURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", "bytes=1000-99999")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusPartialContent || string(body) != string(content[1000:100000]) {
		t.Fatalf("unexpected streamed response: status=%d bytes=%d", response.StatusCode, len(body))
	}
	viewer.mu.RLock()
	identity := viewer.streamMediaLocked()
	viewer.mu.RUnlock()
	if identity == nil || !strings.HasPrefix(identity.Fingerprint, "file-v1:") {
		t.Fatalf("viewer did not preserve file identity: %#v", identity)
	}
	// Switching players carries the stream over to the new player.
	waitFor(t, "the stream did not open in the player", func() bool { return playerSource(viewer) == gatewayURL })
	viewer.mu.RLock()
	first := viewer.player
	viewer.mu.RUnlock()
	if err := viewer.ChangePlayer("vlc", "", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stream did not open in the new player", func() bool {
		viewer.mu.RLock()
		current := viewer.player
		viewer.mu.RUnlock()
		return current != nil && current != first && playerSource(viewer) == gatewayURL
	})
	if err := viewer.StopStreaming(); err != nil {
		t.Fatal(err)
	}
}

func TestStreamInterruptedReconnectRestoresSyncWithoutPublishingDeadGateway(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	host.streamFactory, viewer.streamFactory = network, network
	status, err := host.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "localhost",
		StreamingDERPMapURL: "https://derp.example.test/map.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewerPlayer := newLifecyclePlayer()
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return viewerPlayer, nil }
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Viewer", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("streamed-media-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Movie", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	wait := func(message string, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal(message)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait("viewer did not receive playlist", func() bool {
		snapshot, snapshotErr := viewer.Snapshot()
		return snapshotErr == nil && snapshot.Playlist.Selected == 0 && len(snapshot.Playlist.Items) == 1
	})
	snapshot, _ := host.Snapshot()
	itemID := snapshot.Playlist.Items[0].ID
	if err := host.OfferPlaylistStream(itemID); err != nil {
		t.Fatal(err)
	}
	var deadGatewayURL string
	wait("viewer did not start initial stream", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		if viewer.streamGatewayLocked() == nil {
			return false
		}
		deadGatewayURL = viewer.streamGatewayLocked().URL()
		return viewer.sync != nil
	})
	viewer.mu.RLock()
	failed := viewer.client
	viewer.mu.RUnlock()
	if err := failed.Close(); err != nil {
		t.Fatal(err)
	}
	wait("viewer did not detach interrupted stream", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.client == nil && viewer.streamGatewayLocked() == nil
	})
	if err := host.StopOfferingStream(); err != nil {
		t.Fatal(err)
	}
	wait("viewer did not reconnect", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.client != nil && viewer.client != failed
	})
	viewer.mu.RLock()
	controller := viewer.sync
	currentSource, currentPlayerSource := viewer.currentSource, viewer.currentPlayerSource
	selectedItem, selectedIdentity := viewer.selectedItem, viewer.selectedItemIdentity
	viewer.mu.RUnlock()
	if controller == nil {
		t.Fatal("reconnect left the existing player without a sync controller")
	}
	if currentSource != "" || currentPlayerSource != "" || selectedItem != "" || selectedIdentity != "" {
		t.Fatalf("reconnect retained dead stream state: source=%q playerSource=%q item=%q identity=%q", currentSource, currentPlayerSource, selectedItem, selectedIdentity)
	}
	viewerSnapshot, err := viewer.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, participant := range viewerSnapshot.Participants {
		if participant.ID == viewerSnapshot.SelfID && participant.Media != nil {
			t.Fatalf("reconnect published dead gateway identity: %#v", participant.Media)
		}
	}
	state, err := viewerPlayer.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != deadGatewayURL {
		t.Fatalf("test player source = %q, want interrupted gateway %q", state.Source, deadGatewayURL)
	}
	if err := host.OfferPlaylistStream(itemID); err != nil {
		t.Fatal(err)
	}
	wait("viewer did not reacquire stream after reconnect", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.streamGatewayLocked() != nil
	})
	if err := host.Seek(37); err != nil {
		t.Fatal(err)
	}
	wait("remote seek was not applied after stream reacquisition", func() bool {
		state, stateErr := viewerPlayer.State(context.Background())
		return stateErr == nil && state.PositionSeconds == 37
	})
}

func TestOfferStreamRejectsConnectionWithoutSessionContext(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	service.streamFactory = streamtransport.NewFakeNetwork()
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte("media"), 0o600); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	service.sessionCtx = nil
	service.mu.Unlock()
	if err := service.offerStreamForItem(path, 1, ""); err == nil || !strings.Contains(err.Error(), "connection changed") {
		t.Fatalf("offerStream with detached session context returned %v", err)
	}
}

func TestLeaveRoomStopsEmbeddedServer(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host"}); err != nil {
		t.Fatal(err)
	}
	service.LeaveRoom()
	if service.ServerStatus().Running {
		t.Fatal("embedded server remained active after leaving its room")
	}
	if _, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"}); err != nil {
		t.Fatalf("hosting again after leaving failed: %v", err)
	}
}

func TestSelectedPlaylistItemReloadsWhenIdentityChanges(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	mediaPlayer := newLifecyclePlayer()
	service.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return mediaPlayer, nil }
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(t.TempDir(), "first.mkv")
	second := filepath.Join(t.TempDir(), "second.mkv")
	if err := os.WriteFile(first, []byte("first media"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("different media"), 0o600); err != nil {
		t.Fatal(err)
	}
	const stableID = "same-item"
	if err := service.SetPlaylist([]PlaylistInput{{ID: stableID, Label: "Movie", Source: first}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitForSource := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			state, stateErr := mediaPlayer.State(context.Background())
			if stateErr == nil && state.Source == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("player source did not become %q; last state=%#v error=%v", want, state, stateErr)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitForSource(first)
	if err := service.SetPlaylist([]PlaylistInput{{ID: stableID, Label: "Replacement", Source: second}}, nil); err != nil {
		t.Fatal(err)
	}
	waitForSource(second)
}

func TestPlayAfterRemovingClosedPlayerSourceOpensSelectedItem(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	var playersMu sync.Mutex
	var players []*lifecyclePlayer
	service.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) {
		mediaPlayer := newLifecyclePlayer()
		playersMu.Lock()
		players = append(players, mediaPlayer)
		playersMu.Unlock()
		return mediaPlayer, nil
	}
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	removed := filepath.Join(directory, "removed.mkv")
	winner := filepath.Join(directory, "winner.mkv")
	for path, contents := range map[string]string{removed: "removed media", winner: "winning media"} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.SetPlaylist([]PlaylistInput{{Label: "Removed", Source: removed}, {Label: "Winner", Source: winner}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var first *lifecyclePlayer
	for first == nil {
		playersMu.Lock()
		if len(players) > 0 {
			first = players[0]
		}
		playersMu.Unlock()
		if first != nil {
			state, _ := first.State(context.Background())
			if state.Source == removed {
				break
			}
			first = nil
		}
		if time.Now().After(deadline) {
			t.Fatal("first playlist item did not open")
		}
		time.Sleep(10 * time.Millisecond)
	}
	service.releasePlayer(first, "", true)
	if err := service.SetPlaylist([]PlaylistInput{{Label: "Winner", Source: winner}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	playersMu.Lock()
	if len(players) != 2 {
		playersMu.Unlock()
		t.Fatalf("started %d players, want 2", len(players))
	}
	second := players[1]
	playersMu.Unlock()
	state, err := second.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != winner {
		t.Fatalf("reopened stale source %q, want selected item %q", state.Source, winner)
	}
}

func TestLocalWheelSpinPreservesDismissalUntilWinner(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPlaylist([]PlaylistInput{
		{Label: "One", Source: "https://example.com/one.mp4"},
		{Label: "Two", Source: "https://example.com/two.mp4"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	service.playerDismissed = true
	service.mu.Unlock()
	if err := service.SpinPlaylistWheel(); err != nil {
		t.Fatal(err)
	}
	service.mu.RLock()
	dismissed := service.playerDismissed
	service.mu.RUnlock()
	if !dismissed {
		t.Fatal("wheel spin cleared dismissal before a winner was chosen")
	}
}

func TestWheelWinnerReopensDismissedPlayersButCancellationDoesNot(t *testing.T) {
	for _, phase := range []protocol.PlaylistWheelPhase{protocol.PlaylistWheelCompleted, protocol.PlaylistWheelCancelled} {
		s := New(context.Background(), nil)
		s.playerDismissed = true
		s.applyWheelPlaybackIntent(protocol.PlaylistWheel{ID: "wheel", Phase: protocol.PlaylistWheelStarted})
		s.applyWheelPlaybackIntent(protocol.PlaylistWheel{ID: "wheel", Phase: phase})
		if got, want := s.playerDismissed, phase == protocol.PlaylistWheelCancelled; got != want {
			t.Fatalf("phase %s: dismissed=%t, want %t", phase, got, want)
		}
	}
	s := New(context.Background(), nil)
	s.playerDismissed = true
	s.applyWheelPlaybackIntent(protocol.PlaylistWheel{ID: "wheel", Phase: protocol.PlaylistWheelStarted})
	s.playerCloseGeneration++
	s.applyWheelPlaybackIntent(protocol.PlaylistWheel{ID: "wheel", Phase: protocol.PlaylistWheelCompleted})
	if !s.playerDismissed {
		t.Fatal("closing the player during a spin did not preserve dismissal")
	}
}

func TestOthersStartingPlaybackReopensDismissedPlayer(t *testing.T) {
	cases := []struct {
		activity protocol.ActivityMessage
		reopens  bool
	}{
		{protocol.ActivityMessage{Action: protocol.ActivityPlaylistPlayed, ParticipantID: "other"}, true},
		{protocol.ActivityMessage{Action: protocol.ActivityPlaybackResumed, ParticipantID: "other"}, true},
		{protocol.ActivityMessage{Action: protocol.ActivityPlaybackPaused, ParticipantID: "other"}, false},
		{protocol.ActivityMessage{Action: protocol.ActivityPlaylistUpdated, ParticipantID: "other"}, false},
		{protocol.ActivityMessage{Action: protocol.ActivityPlaylistPlayed}, false},
	}
	for _, test := range cases {
		client := &faroclient.Client{}
		s := New(context.Background(), nil)
		s.client = client
		s.playerDismissed = true
		if got := s.applyActivityPlaybackIntent(client, test.activity); got != test.reopens || s.playerDismissed == test.reopens {
			t.Fatalf("%s: reopened=%t dismissed=%t, want reopened=%t", test.activity.Action, got, s.playerDismissed, test.reopens)
		}
	}
	s := New(context.Background(), nil)
	s.client = &faroclient.Client{}
	s.playerDismissed = true
	if s.applyActivityPlaybackIntent(&faroclient.Client{}, protocol.ActivityMessage{Action: protocol.ActivityPlaylistPlayed, ParticipantID: "other"}) {
		t.Fatal("an activity from a previous connection lifted the dismissal")
	}
}

func TestDismissedPlayerReopensWhenAnotherParticipantPlaysAnItem(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	for index, s := range []*Service{host, viewer} {
		name := "Host"
		if index == 1 {
			name = "Viewer"
		}
		if err := s.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: name, Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "episode.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("episode-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Episode", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := host.Snapshot()
	viewer.rememberSource(snapshot.Playlist.Items[0].Media.Fingerprint, path)
	viewer.mu.Lock()
	viewer.playerDismissed = true
	viewer.mu.Unlock()
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		viewer.mu.RLock()
		mediaPlayer, dismissed := viewer.player, viewer.playerDismissed
		viewer.mu.RUnlock()
		if mediaPlayer != nil && !dismissed {
			if state, _ := mediaPlayer.State(context.Background()); state.Source == path {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the viewer's closed player did not reopen when the host played an item")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestKickedParticipantLeavesAndDoesNotRejoin(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	kicked := make(chan string, 1)
	host := New(context.Background(), nil)
	viewer := New(context.Background(), func(event Event) {
		if event.Error != nil && event.Error.Code == protocol.ErrorKicked {
			kicked <- event.Error.Message
		}
	})
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Viewer", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := viewer.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := viewer.KickParticipant(snapshot.SelfID); err == nil {
		t.Fatal("a participant removed themselves")
	}
	if err := host.KickParticipant(snapshot.SelfID); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-kicked:
		if !strings.Contains(message, "Host") {
			t.Fatalf("kick message %q does not say who removed the viewer", message)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer was not told it was removed")
	}
	if viewer.InRoom() {
		t.Fatal("the removed viewer is still in the room")
	}
	// The first reconnect attempt would come within 1.2 seconds.
	time.Sleep(1500 * time.Millisecond)
	snapshot, err = host.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Participants) != 1 {
		t.Fatalf("room has %d participants after the kick, want 1", len(snapshot.Participants))
	}
}

// A kick that arrives while the app is still busy with an earlier event can
// miss the event loop, which then sees only a closed connection; the
// participant must still leave rather than reconnect.
func TestKickedParticipantDoesNotRejoinWhenBusy(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	kicked := make(chan struct{}, 1)
	var busy atomic.Bool
	host := New(context.Background(), nil)
	viewer := New(context.Background(), func(event Event) {
		// Longer than the client waits for the app to take its last event.
		if event.Kind == "chat" && busy.CompareAndSwap(true, false) {
			time.Sleep(2 * time.Second)
		}
		if event.Error != nil && event.Error.Code == protocol.ErrorKicked {
			kicked <- struct{}{}
		}
	})
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Viewer", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := viewer.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	busy.Store(true)
	if err := host.SendChat("hello"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the viewer did not receive the chat message", func() bool { return !busy.Load() })
	if err := host.KickParticipant(snapshot.SelfID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-kicked:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer was not told it was removed")
	}
	if viewer.InRoom() {
		t.Fatal("the removed viewer is still in the room")
	}
	// The first reconnect attempt would come within 1.2 seconds.
	time.Sleep(1500 * time.Millisecond)
	snapshot, err = host.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Participants) != 1 {
		t.Fatalf("room has %d participants after the kick, want 1", len(snapshot.Participants))
	}
}

// A banned participant is removed and cannot join again with the same
// invite, under any name, until the ban is lifted.
func TestBannedParticipantCannotRejoinUntilTheBanIsLifted(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	host.SetIdentity(strings.Repeat("h", 43))
	viewer.SetIdentity(strings.Repeat("v", 43))
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Viewer", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if !host.BansAvailable() {
		t.Fatal("the room's server does not offer bans")
	}
	snapshot, err := viewer.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := host.BanParticipant(snapshot.SelfID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the banned viewer stayed in the room", func() bool { return !viewer.InRoom() })
	err = viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Someone else", Player: "mpv"})
	if message, permanent := permanentConnectFailure(err); !permanent || !strings.Contains(message, "banned") {
		t.Fatalf("rejoining after a ban returned %v", err)
	}
	snapshot, err = host.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Room.Bans) != 1 || snapshot.Room.Bans[0].Name != "Viewer" {
		t.Fatalf("the room lists bans %+v", snapshot.Room.Bans)
	}
	if err := host.LiftBan(snapshot.Room.Bans[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Viewer", Player: "mpv"}); err != nil {
		t.Fatalf("rejoining after the ban was lifted: %v", err)
	}
}

func TestRemovingSelectedFileStopsPlaybackAndCannotReopenIt(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	s := New(context.Background(), nil)
	status, err := s.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	var starts int
	s.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) {
		starts++
		return newLifecyclePlayer(), nil
	}
	if err := s.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "removed.mkv")
	if err := os.WriteFile(path, []byte("removed file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlaylist([]PlaylistInput{{Label: "Removed", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.RLock()
		selected, open := s.selectedItem, s.player != nil
		s.mu.RUnlock()
		if selected != "" && open {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("selected file did not open")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlaylist(nil, nil); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		s.mu.RLock()
		open := s.player != nil
		s.mu.RUnlock()
		if !open {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("removed selected file kept its player open")
		}
		time.Sleep(10 * time.Millisecond)
	}
	client, _ := s.connected()
	if item, ok := selectedPlaylistItem(client.Snapshot().Playlist); ok {
		t.Fatalf("removed selection is still selected: %+v", item)
	}
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Playback.Paused {
		t.Fatal("room continued playing after selected file was removed")
	}
	if err := s.SetPaused(false); err == nil {
		t.Fatal("Play reopened a removed file")
	}
	if starts != 1 {
		t.Fatalf("started %d players after removal, want 1", starts)
	}
	if err := s.SetPlaylist([]PlaylistInput{{Label: "Returned", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	var selectedPlayer player.Player
	for selectedPlayer == nil {
		s.mu.RLock()
		if s.selectedItem != "" {
			selectedPlayer = s.player
		}
		s.mu.RUnlock()
		if time.Now().After(deadline) {
			t.Fatal("returned selection did not open")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.releasePlayer(selectedPlayer, "", true)
	if err := s.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	s.mu.RLock()
	reopenedItem := s.selectedItem
	s.mu.RUnlock()
	if reopenedItem == "" {
		t.Fatal("explicit Play did not retain queue ownership")
	}
	if err := s.SetPlaylist(nil, nil); err != nil {
		t.Fatal(err)
	}
	s.mu.RLock()
	reopenedPlayer := s.player
	s.mu.RUnlock()
	if reopenedPlayer != nil {
		t.Fatal("removal kept a queue item reopened by Play")
	}
}

func TestExplicitPlayRequestsAvailableStreamForDismissedViewer(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	played := make(chan struct{}, 1)
	host := New(context.Background(), nil)
	viewer := New(context.Background(), func(event Event) {
		if event.Activity != nil && event.Activity.Action == protocol.ActivityPlaylistPlayed {
			select {
			case played <- struct{}{}:
			default:
			}
		}
	})
	host.streamFactory, viewer.streamFactory = network, network
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost", StreamingDERPMapURL: "https://derp.example.test/map.json"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	for index, s := range []*Service{host, viewer} {
		name := "Host"
		if index == 1 {
			name = "Viewer"
		}
		if err := s.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: name, Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "shared.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("shared-media-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Shared", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	// The viewer closes its player after the host played the item, so only an
	// explicit Play may start the stream that is offered afterwards.
	select {
	case <-played:
	case <-time.After(5 * time.Second):
		t.Fatal("viewer did not see the host play the item")
	}
	viewer.mu.Lock()
	viewer.playerDismissed = true
	viewer.mu.Unlock()
	snapshot, _ := host.Snapshot()
	if err := host.OfferPlaylistStream(snapshot.Playlist.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		snapshot, _ = viewer.Snapshot()
		if snapshot.Playlist.Selected == 0 && len(snapshot.StreamOffers) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("viewer did not receive the selected stream offer")
		}
		time.Sleep(10 * time.Millisecond)
	}
	viewer.mu.RLock()
	activeBeforePlay := viewer.streamGatewayLocked() != nil || viewer.player != nil
	viewer.mu.RUnlock()
	if activeBeforePlay {
		t.Fatal("dismissed viewer started streaming before explicit Play")
	}
	if err := viewer.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	for {
		viewer.mu.RLock()
		active := viewer.streamGatewayLocked() != nil && viewer.player != nil
		viewer.mu.RUnlock()
		if active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("explicit Play did not activate the stream")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPlaylistStreamConnectsAutomaticallyAndStopsWhenRemoved(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	host.streamFactory, viewer.streamFactory = network, network
	status, err := host.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "localhost",
		StreamingDERPMapURL: "https://derp.example.test/map.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Viewer", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("streamed-media-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	const nextURL = "https://example.test/next.mp4"
	if err := host.SetPlaylist([]PlaylistInput{
		{Label: "Movie", Source: path},
		{Label: "Next", URL: nextURL},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitForState := func(message string, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal(message)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitForState("viewer did not receive selected playlist item", func() bool {
		snapshot, snapshotErr := viewer.Snapshot()
		return snapshotErr == nil && snapshot.Playlist.Selected == 0 && len(snapshot.Playlist.Items) == 2
	})
	snapshot, _ := host.Snapshot()
	if err := host.OfferPlaylistStream(snapshot.Playlist.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	waitForState("viewer did not connect to the offered stream automatically", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.streamGatewayLocked() != nil
	})
	if err := host.SetPlaylist([]PlaylistInput{{
		ID: snapshot.Playlist.Items[1].ID, Label: snapshot.Playlist.Items[1].Label,
		URL: snapshot.Playlist.Items[1].URL, Media: snapshot.Playlist.Items[1].Media,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	waitForState("removed queue file kept streaming", func() bool {
		host.mu.RLock()
		hostStopped := host.streamPublisher == nil
		host.mu.RUnlock()
		viewer.mu.RLock()
		viewerStopped := viewer.streamGatewayLocked() == nil
		viewer.mu.RUnlock()
		return hostStopped && viewerStopped
	})
	viewer.mu.RLock()
	staleSource, staleSelection := viewer.currentSource, viewer.selectedItem
	viewer.mu.RUnlock()
	if staleSource != "" || staleSelection != "" {
		t.Fatalf("removed stream retained playback identity: source=%q selected=%q", staleSource, staleSelection)
	}
	// Re-add the same queue identity, stream it again, and stop the offer
	// explicitly. This covers the revocation path as well as removal cleanup.
	if err := host.SetPlaylist([]PlaylistInput{
		{ID: snapshot.Playlist.Items[1].ID, Label: snapshot.Playlist.Items[1].Label,
			URL: snapshot.Playlist.Items[1].URL, Media: snapshot.Playlist.Items[1].Media},
		{ID: snapshot.Playlist.Items[0].ID, Label: snapshot.Playlist.Items[0].Label,
			URL: snapshot.Playlist.Items[0].URL, Media: snapshot.Playlist.Items[0].Media},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(1, ""); err != nil {
		t.Fatal(err)
	}
	if err := host.OfferPlaylistStream(snapshot.Playlist.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	waitForState("viewer did not reconnect and cache the file after it was added back", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		gateway := viewer.streamGatewayLocked()
		return gateway != nil && gateway.Complete()
	})
	if err := host.StopOfferingStream(); err != nil {
		t.Fatal(err)
	}
	// The whole file is already cached, so the viewer keeps playing it
	// without a provider instead of stopping.
	waitForState("viewer did not keep playing the fully cached stream after the offer ended", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.stream != nil && viewer.stream.cached && viewer.streamGatewayLocked() != nil
	})
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitForState("viewer kept playing the removed stream instead of the next item", func() bool {
		viewer.mu.RLock()
		mediaPlayer := viewer.player
		viewer.mu.RUnlock()
		if mediaPlayer == nil {
			return false
		}
		state, stateErr := mediaPlayer.State(context.Background())
		return stateErr == nil && state.Source == nextURL
	})
	// Loading the next item and retiring the stream both follow the same
	// queue change but run separately, so either can finish first.
	waitForState("the cached stream outlived its queue selection", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.stream == nil
	})
}

func TestRemovedPlaylistOfferIsWithdrawnAfterPlayerWasClosed(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	host := New(context.Background(), nil)
	host.streamFactory = network
	status, err := host.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "localhost",
		StreamingDERPMapURL: "https://derp.example.test/map.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("streamed-media-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Movie", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := host.Snapshot()
	if err := host.OfferPlaylistStream(snapshot.Playlist.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	host.playerDismissed = true
	host.mu.Unlock()
	if err := host.SetPlaylist(nil, nil); err != nil {
		t.Fatal(err)
	}
	host.mu.RLock()
	stopped := host.streamPublisher == nil && host.streamOfferID == "" && host.streamOfferItemID == ""
	host.mu.RUnlock()
	if !stopped {
		t.Fatal("SetPlaylist returned before withdrawing the removed offer")
	}
	other := filepath.Join(t.TempDir(), "other.mkv")
	if err := os.WriteFile(other, []byte("another file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Other", Source: other}}, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = host.Snapshot()
	if err := host.OfferPlaylistStream(snapshot.Playlist.Items[0].ID); err != nil {
		t.Fatalf("replacement offer failed after playlist cleanup: %v", err)
	}
	host.mu.RLock()
	offerID := host.streamOfferID
	host.mu.RUnlock()
	client, _ := host.connected()
	if err := client.WithdrawStreamOffer(offerID); err != nil {
		t.Fatal(err)
	}
	if err := host.StopOfferingStream(); err != nil {
		t.Fatalf("already withdrawn offer retained the local publisher: %v", err)
	}
	if err := host.OfferPlaylistStream(snapshot.Playlist.Items[0].ID); err != nil {
		t.Fatalf("already withdrawn offer blocked a new offer: %v", err)
	}
}

func TestOfferPresenceRequiresMatchingMedia(t *testing.T) {
	s := New(context.Background(), nil)
	s.streamOfferID = "offer"
	s.streamOfferItemID = "reused"
	s.streamOfferMedia = &protocol.Media{Fingerprint: "file-v1:old"}
	items := []protocol.PlaylistItem{{ID: "reused", Label: "New", Media: &protocol.Media{Fingerprint: "file-v1:new"}}}
	if !s.offeredItemMissing(items) {
		t.Fatal("reused item ID retained an offer for different media")
	}
	items[0].Media.Fingerprint = "file-v1:old"
	if s.offeredItemMissing(items) {
		t.Fatal("matching item and media incorrectly withdrew the offer")
	}
}

func TestEmbeddedServerWildcardListenAddressUsesLocalhost(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: ":0", PublicHost: "watch.example.test", Protected: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.StopServer)
	local, err := invite.Parse(status.LocalInvite)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(local.Address, "localhost:") {
		t.Fatalf("wildcard listener should produce localhost invite, got %s", local.Address)
	}
}

func TestEmbeddedServerSpecificAddressUsesActualHost(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	specificIP := firstNonLoopbackIPv4(t)
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: specificIP + ":0", PublicHost: specificIP,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.StopServer)
	local, err := invite.Parse(status.LocalInvite)
	if err != nil {
		t.Fatal(err)
	}
	host, _, _ := net.SplitHostPort(local.Address)
	if host != specificIP {
		t.Fatalf("specific-interface listener should produce %s invite, got %s", specificIP, local.Address)
	}
}

func TestEmbeddedServerSelfConnect(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	specificIP := firstNonLoopbackIPv4(t)
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: specificIP + ":0", PublicHost: specificIP,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.StopServer)
	parsed, err := invite.Parse(status.LocalInvite)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := faroclient.Connect(ctx, faroclient.Config{
		Address: parsed.Address, Fingerprint: parsed.Fingerprint,
		Name: "self", Room: parsed.Room, ClientVersion: "test",
	})
	if err != nil {
		t.Fatalf("self-connect via localInvite (%s) failed: %v", parsed.Address, err)
	}
	defer client.Close()
	if client.Snapshot().SelfID == "" {
		t.Fatal("connected but received no SelfID")
	}
}

func TestPlayerStartsLazilyAndClosingItKeepsSessionConnected(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)

	fake := newLifecyclePlayer()
	starts := 0
	service.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) {
		starts++
		return fake, nil
	}
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Ada", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if starts != 0 {
		t.Fatalf("connecting eagerly started %d players", starts)
	}
	mediaPath := t.TempDir() + "/movie.mkv"
	if err := os.WriteFile(mediaPath, []byte("media"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := openThroughQueue(t, service, mediaPath); err != nil {
		t.Fatal(err)
	}
	if starts != 1 {
		t.Fatalf("opening media started %d players", starts)
	}
	fake.events <- player.Event{Kind: player.EventClosed}
	deadline := time.Now().Add(2 * time.Second)
	for {
		service.mu.RLock()
		attached := service.player != nil
		service.mu.RUnlock()
		if !attached {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closed player stayed attached")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := service.Snapshot(); err != nil {
		t.Fatalf("closing player disconnected the session: %v", err)
	}
	if err := service.SetPaused(false); err != nil {
		t.Fatalf("pressing play did not reopen the player: %v", err)
	}
	if starts != 2 {
		t.Fatalf("playing after close did not start a fresh player: starts=%d", starts)
	}
}

func TestIndexingSavedDirectoryStartsPlayerForSelectedRemoteItem(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host := New(context.Background(), nil)
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	mediaPath := filepath.Join(directory, "movie.mkv")
	if err := os.WriteFile(mediaPath, []byte("matching media"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Movie", Source: mediaPath}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}

	guest := New(context.Background(), nil)
	t.Cleanup(guest.Shutdown)
	guestPlayer := newLifecyclePlayer()
	starts := 0
	guest.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) {
		starts++
		return guestPlayer, nil
	}
	if err := guest.Connect(ConnectionRequest{Invite: status.ShareInvite, Name: "Guest", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if starts != 0 {
		t.Fatalf("guest player started before a matching local file was available: %d", starts)
	}
	if _, err := guest.IndexMediaDirectory(directory); err != nil {
		t.Fatal(err)
	}
	state, err := guestPlayer.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if starts != 1 || state.Source != mediaPath {
		t.Fatalf("indexed selected item did not open: starts=%d state=%#v", starts, state)
	}
}

func firstNonLoopbackIPv4(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skip("cannot enumerate interfaces:", err)
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() && ipNet.IP.To4() != nil {
			return ipNet.IP.String()
		}
	}
	t.Skip("no non-loopback IPv4 interface found")
	return ""
}

func TestPlaylistAvailabilitySharedAndClosedSelectionWaitsForExplicitPlay(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, guest := New(context.Background(), nil), New(context.Background(), nil)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	guest.startPlayer = host.startPlayer
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown()
	defer guest.Shutdown()
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host"}); err != nil {
		t.Fatal(err)
	}
	if err := guest.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Guest"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte("a matching file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	wait := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal("state did not converge")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait(func() bool { snapshot, _ := guest.Snapshot(); return len(snapshot.Playlist.Items) == 1 })
	snapshot, _ := guest.Snapshot()
	id := snapshot.Playlist.Items[0].ID
	if guest.PlaylistAvailability()[id] {
		t.Fatal("guest incorrectly has host's file")
	}
	if !host.PlaylistAvailability()[id] {
		t.Fatal("host lost its file")
	}
	wait(func() bool {
		snapshot, _ := guest.Snapshot()
		for _, p := range snapshot.Participants {
			if p.Name == "Host" {
				return len(p.AvailableMedia) == 1
			}
		}
		return false
	})
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { host.mu.RLock(); defer host.mu.RUnlock(); return host.selectedItem == id })
	host.mu.RLock()
	first := host.player
	host.mu.RUnlock()
	host.releasePlayer(first, "", true)
	// Room reconciliation must respect the user's decision to close the player.
	client, _ := host.connected()
	host.applySelectedPlaylist(context.Background(), client)
	host.mu.RLock()
	reopened := host.player
	host.mu.RUnlock()
	if reopened != nil {
		t.Fatal("selected playlist item reopened a player the user closed")
	}
	if err := host.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	host.mu.RLock()
	reopened = host.player
	host.mu.RUnlock()
	if reopened == nil || reopened == first {
		t.Fatal("explicit Play did not reopen the selected media")
	}
}

func TestPeerHostingInviteIntegration(t *testing.T) {
	if os.Getenv("FARO_TAILCAT_INTEGRATION") != "1" {
		t.Skip("set FARO_TAILCAT_INTEGRATION=1 for live peer hosting")
	}
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, guest := New(context.Background(), nil), New(context.Background(), nil)
	defer host.Shutdown()
	defer guest.Shutdown()
	status, err := host.StartServer(ServerRequest{})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := invite.Parse(status.ShareInvite)
	if err != nil || shared.Tailcat == "" || shared.JoinToken == "" {
		t.Fatalf("invalid peer invite: %v", err)
	}
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host"}); err != nil {
		t.Fatal(err)
	}
	if err := guest.Connect(ConnectionRequest{Invite: status.ShareInvite, Name: "Guest"}); err != nil {
		t.Fatal(err)
	}
	snap, err := guest.Snapshot()
	if err != nil || len(snap.Participants) != 2 {
		t.Fatalf("peer room did not connect: %v", err)
	}
}

func TestReconnectInvalidatesFailedConnectionBeforeBackoff(t *testing.T) {
	service := New(context.Background(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	failed := &faroclient.Client{}
	service.sessionCtx = ctx
	service.client = failed
	service.sync = &syncer.Controller{}

	done := make(chan struct{})
	go func() {
		service.reconnect(ctx, failed)
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for {
		client, controller := service.currentConnection()
		if client == nil && controller == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed client remained visible during reconnect backoff")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reconnect did not stop after its session was cancelled")
	}
}

func TestPausingDuringDriftCorrectionPublishesRoomRate(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	fake := newLifecyclePlayer()
	service.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return fake, nil }
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Ada", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(mediaPath, []byte("media"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := openThroughQueue(t, service, mediaPath); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	// The sync controller is catching up: the player runs 3% fast.
	fake.mu.Lock()
	fake.state.Rate = 1.03
	fake.mu.Unlock()
	for _, action := range []func() error{
		func() error { return service.SetPaused(true) },
		func() error { return service.Seek(12) },
	} {
		if err := action(); err != nil {
			t.Fatal(err)
		}
		snapshot, err := service.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Playback.Rate != 1 {
			t.Fatalf("drift correction leaked into the room rate: %v", snapshot.Playback.Rate)
		}
	}
}

// minimalMP4 builds the smallest file the duration probe accepts: ftyp and a
// moov box whose mvhd declares the duration.
func minimalMP4(timescale, duration uint32) []byte {
	box := func(kind string, payload []byte) []byte {
		size := uint32(8 + len(payload))
		return append([]byte{byte(size >> 24), byte(size >> 16), byte(size >> 8), byte(size), kind[0], kind[1], kind[2], kind[3]}, payload...)
	}
	be := func(value uint32) []byte {
		return []byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)}
	}
	mvhd := append(append(append([]byte{0, 0, 0, 0}, make([]byte, 8)...), be(timescale)...), be(duration)...)
	mvhd = append(mvhd, make([]byte, 80)...)
	return append(box("ftyp", []byte("isom\x00\x00\x02\x00")), box("moov", box("mvhd", mvhd))...)
}

func TestSetPlaylistFillsInDurations(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	service := New(context.Background(), nil)
	status, err := service.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Ada", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(t.TempDir(), "episode.mp4")
	if err := os.WriteFile(mediaPath, minimalMP4(1000, 1_425_000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPlaylist([]PlaylistInput{
		{Label: "Episode", Source: mediaPath},
		{Label: "Talk", URL: "https://www.youtube.com/watch?v=abc", DurationSeconds: 3601},
	}, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := snapshot.Playlist.Items[0].Media.DurationSeconds; got != 1425 {
		t.Fatalf("local file duration = %v, want 1425", got)
	}
	if got := snapshot.Playlist.Items[1].Media.DurationSeconds; got != 3601 {
		t.Fatalf("link duration = %v, want 3601", got)
	}
}

func TestSelectedFileIsSharedAutomaticallyWithParticipantsWithoutIt(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	host.streamFactory, viewer.streamFactory = network, network
	status, err := host.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "localhost",
		StreamingDERPMapURL: "https://derp.example.test/map.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	for _, participant := range []struct {
		service *Service
		name    string
	}{{host, "Host"}, {viewer, "Viewer"}} {
		if err := participant.service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: participant.name, Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("streamed-media-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Movie", Source: path}, {Label: "Next", URL: "https://example.test/next.mp4"}}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor := func(message string, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal(message)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	offering := func() bool {
		host.mu.RLock()
		defer host.mu.RUnlock()
		return host.streamPublisher != nil
	}
	receiving := func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.streamGatewayLocked() != nil
	}

	// Selecting the file (as clicking it or a wheel win does) shares it
	// without anyone pressing "Share file", and the viewer streams it.
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitFor("the selected file was not shared automatically", offering)
	waitFor("the viewer did not stream the automatically shared file", receiving)

	// Moving to another item withdraws the automatic offer.
	if err := host.SelectPlaylist(1, ""); err != nil {
		t.Fatal(err)
	}
	waitFor("the automatic offer outlived its selection", func() bool { return !offering() })

	// An explicit stop is respected until the selection changes.
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitFor("the file was not shared again when reselected", offering)
	if err := host.StopOfferingStream(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * autoOfferStagger / 3)
	if offering() {
		t.Fatal("automatic sharing overrode an explicit stop")
	}

	// Turning the preference off withdraws the automatic offer at once, and
	// afterwards nothing is shared.
	if err := host.SelectPlaylist(1, ""); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitFor("the file was not shared again on a new selection", offering)
	host.SetAutoOfferEnabled(false)
	waitFor("turning automatic sharing off left the automatic offer up", func() bool { return !offering() })
	if err := host.SelectPlaylist(1, ""); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * autoOfferStagger / 3)
	if offering() {
		t.Fatal("a file was shared although automatic sharing is off")
	}
}

// A viewer who is streaming one of a friend's files can pick another one the
// friend has: the friend's automatic offer moves to it and the viewer
// streams it, without anyone sharing it by hand.
func TestViewerSwitchesToAnotherFileAFriendHas(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	host.streamFactory, viewer.streamFactory = network, network
	status, err := host.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "localhost",
		StreamingDERPMapURL: "https://derp.example.test/map.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	for _, participant := range []struct {
		service *Service
		name    string
	}{{host, "Host"}, {viewer, "Viewer"}} {
		if err := participant.service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: participant.name, Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.mkv"), filepath.Join(dir, "second.mkv")
	for path, content := range map[string]string{first: "first-episode-", second: "second-episode-"} {
		if err := os.WriteFile(path, []byte(strings.Repeat(content, 1000)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "First", Source: first}, {Label: "Second", Source: second}}, nil); err != nil {
		t.Fatal(err)
	}
	// The queue reaches the viewer a moment after the host sets it.
	var snapshot protocol.Snapshot
	waitFor(t, "the viewer did not receive the queue", func() bool {
		snapshot, err = viewer.Snapshot()
		return err == nil && len(snapshot.Playlist.Items) == 2
	})
	streaming := func(fingerprint string) func() bool {
		return func() bool {
			viewer.mu.RLock()
			defer viewer.mu.RUnlock()
			media := viewer.streamMediaLocked()
			return viewer.streamGatewayLocked() != nil && media != nil && media.Fingerprint == fingerprint
		}
	}
	if err := viewer.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the viewer did not stream the first file", streaming(snapshot.Playlist.Items[0].Media.Fingerprint))
	if err := viewer.SelectPlaylist(1, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the viewer did not stream the second file", streaming(snapshot.Playlist.Items[1].Media.Fingerprint))
}

func TestLeaveRoomForgetsInvites(t *testing.T) {
	service := New(context.Background(), nil)
	service.invite = invite.Invite{Address: "127.0.0.1:8999", Room: "movie-night", Fingerprint: strings.Repeat("a", 64)}
	service.ownerToken = strings.Repeat("o", 43)
	if _, err := service.ParticipantInvite(); err != nil {
		t.Fatalf("invite unavailable before leaving: %v", err)
	}
	service.LeaveRoom()
	if value, err := service.ParticipantInvite(); err == nil {
		t.Fatalf("invite still available after leaving: %q", value)
	}
}

func TestReconnectStopsOnlyOnPermanentFailures(t *testing.T) {
	for _, test := range []struct {
		err       error
		permanent bool
	}{
		{fmt.Errorf("connect: %w", faroclient.ErrFingerprintMismatch), true},
		{&faroclient.RejectedError{Code: "unauthorized"}, true},
		{&faroclient.RejectedError{Code: "invalid_owner_token"}, true},
		{&faroclient.RejectedError{Code: "room_full"}, false},
		{errors.New("connection refused"), false},
	} {
		if message, permanent := permanentConnectFailure(test.err); permanent != test.permanent || permanent && message == "" {
			t.Fatalf("%v: permanent = %v (%q), want %v", test.err, permanent, message, test.permanent)
		}
	}
	for attempt := 1; attempt <= 20; attempt++ {
		base := time.Duration(min(attempt, 15)) * time.Second
		if delay := reconnectDelay(attempt); delay < base*8/10 || delay > base*12/10 {
			t.Fatalf("attempt %d waits %v, want within 20%% of %v", attempt, delay, base)
		}
	}
}

type countingFactory struct {
	streamtransport.Factory
	created, closed atomic.Int32
}

type countedViewer struct {
	streamtransport.Viewer
	factory *countingFactory
	once    sync.Once
}

func (f *countingFactory) NewViewer() (streamtransport.Viewer, error) {
	time.Sleep(20 * time.Millisecond) // widen the window between check and claim
	viewer, err := f.Factory.NewViewer()
	if err != nil {
		return nil, err
	}
	f.created.Add(1)
	return &countedViewer{Viewer: viewer, factory: f}, nil
}

func (v *countedViewer) Close() error {
	v.once.Do(func() { v.factory.closed.Add(1) })
	return v.Viewer.Close()
}

func TestConcurrentStreamRequestsClaimTheOfferOnce(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	network := streamtransport.NewFakeNetwork()
	host := New(context.Background(), nil)
	viewer := New(context.Background(), nil)
	counting := &countingFactory{Factory: network}
	host.streamFactory, viewer.streamFactory = network, counting
	status, err := host.StartServer(ServerRequest{Mode: "advanced",
		ListenAddress: "127.0.0.1:0", PublicHost: "localhost",
		StreamingDERPMapURL: "https://derp.example.test/map.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	for _, service := range []*Service{host, viewer} {
		if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Person", Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("streamed-media-", 20000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.offerStreamForItem(path, 1, ""); err != nil {
		t.Fatal(err)
	}
	var offerID string
	waitFor(t, "viewer did not receive the stream offer", func() bool {
		snapshot, err := viewer.Snapshot()
		if err == nil && len(snapshot.StreamOffers) > 0 {
			offerID = snapshot.StreamOffers[0].ID
		}
		return offerID != ""
	})
	var wait sync.WaitGroup
	var succeeded atomic.Int32
	for range 8 {
		wait.Go(func() {
			if viewer.StreamFromOffer(offerID) == nil {
				succeeded.Add(1)
			}
		})
	}
	wait.Wait()
	if succeeded.Load() != 1 {
		t.Fatalf("%d concurrent requests claimed the offer, want 1", succeeded.Load())
	}
	if created, closed := counting.created.Load(), counting.closed.Load(); closed != created-1 {
		t.Fatalf("%d viewers prepared but only %d of the losing ones closed", created, closed)
	}
	// The winning request must still be tracked, so its grant starts the
	// stream instead of being revoked as unwanted.
	waitFor(t, "the claimed stream never started", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.streamGatewayLocked() != nil
	})
}

// openThroughQueue plays a local file the way the page does: add it to the
// queue, select it, and wait for the player to open it.
func openThroughQueue(t *testing.T, service *Service, path string) error {
	t.Helper()
	if err := service.SetPlaylist([]PlaylistInput{{Label: filepath.Base(path), Source: path}}, nil); err != nil {
		return err
	}
	if err := service.SelectPlaylist(0, ""); err != nil {
		return err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		service.mu.RLock()
		mediaPlayer, source := service.player, service.currentSource
		service.mu.RUnlock()
		if mediaPlayer != nil && source == path {
			if state, err := mediaPlayer.State(context.Background()); err == nil && state.Source == path {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return errors.New("the selected queue item never opened in the player")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// After a reconnect the server's record of the participant starts without
// media, so the media the player shows is announced again through the new
// connection, as the queue item it was published as.
func TestReconnectRepublishesCommittedMedia(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost", DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	for _, service := range []*Service{host, viewer} {
		if err := service.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Person", Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("local-media-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.IndexMediaDirectory(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Movie", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	viewerMedia := func() *protocol.Media {
		snapshot, err := host.Snapshot()
		if err != nil {
			return nil
		}
		for _, person := range snapshot.Participants {
			if person.ID != snapshot.SelfID {
				return person.Media
			}
		}
		return nil
	}
	waitFor(t, "the viewer never announced its media", func() bool { return viewerMedia() != nil })
	announced := *viewerMedia()
	viewer.mu.RLock()
	failed := viewer.client
	viewer.mu.RUnlock()
	_ = failed.Close()
	waitFor(t, "the viewer did not reconnect", func() bool {
		viewer.mu.RLock()
		defer viewer.mu.RUnlock()
		return viewer.client != nil && viewer.client != failed
	})
	waitFor(t, "the viewer's media was not announced again after reconnecting", func() bool {
		media := viewerMedia()
		return media != nil && *media == announced
	})
}

// A member of a moderated room who closed their player opens it again where
// the room is, without needing control of the room's playback.
func TestMemberReopensAClosedPlayerWhereTheRoomIs(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, viewer := New(context.Background(), nil), New(context.Background(), nil)
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(viewer.Shutdown)
	host.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	var players []*lifecyclePlayer
	var playersMu sync.Mutex
	viewer.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) {
		mediaPlayer := newLifecyclePlayer()
		playersMu.Lock()
		players = append(players, mediaPlayer)
		playersMu.Unlock()
		return mediaPlayer, nil
	}
	latest := func() *lifecyclePlayer {
		playersMu.Lock()
		defer playersMu.Unlock()
		return players[len(players)-1]
	}
	for index, s := range []*Service{host, viewer} {
		name := "Host"
		if index == 1 {
			name = "Viewer"
		}
		if err := s.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: name, Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := host.SetRoomMode(protocol.RoomModerated); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "episode.mkv")
	if err := os.WriteFile(path, []byte(strings.Repeat("episode-", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{Label: "Episode", Source: path}}, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := host.Snapshot()
	viewer.rememberSource(snapshot.Playlist.Items[0].Media.Fingerprint, path)
	if err := host.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the item did not open", func() bool { return playerSource(viewer) == path && playerSource(host) == path })
	if err := host.Seek(120); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the room did not start", func() bool {
		snapshot, err := viewer.Snapshot()
		return err == nil && !snapshot.Playback.Paused && snapshot.Playback.PositionSeconds >= 120
	})
	viewer.mu.RLock()
	closed := viewer.player
	viewer.mu.RUnlock()
	viewer.releasePlayer(closed, "", true)
	if viewer.PlayerOpen() {
		t.Fatal("the closed player is still open")
	}
	if err := viewer.OpenPlayer(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the player did not reopen on the item", func() bool { return playerSource(viewer) == path })
	waitFor(t, "the player did not reopen where the room is, playing", func() bool {
		state, _ := latest().State(context.Background())
		return state.PositionSeconds >= 120 && !state.Paused
	})
	if snapshot, _ := host.Snapshot(); snapshot.Playback.Paused {
		t.Fatal("reopening the player changed the room's playback")
	}
}
