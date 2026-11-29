package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/buildinfo"
	"github.com/Pouya-Amiri/Faro/internal/invite"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	faroserver "github.com/Pouya-Amiri/Faro/internal/server"
	tailcattransport "github.com/Pouya-Amiri/Faro/internal/streamtransport/tailcat"
)

func (s *Service) StartServer(request ServerRequest) (LocalServerStatus, error) {
	if request.Mode != "" && request.Mode != "peer" && request.Mode != "advanced" {
		return LocalServerStatus{}, errors.New("unknown hosting mode")
	}
	peer := request.Mode != "advanced"
	if peer {
		request.ListenAddress = "127.0.0.1:0"
		request.PublicHost = "localhost"
		request.Protected = true
	}
	request.ListenAddress = strings.TrimSpace(request.ListenAddress)
	request.PublicHost = strings.TrimSpace(request.PublicHost)
	request.Room = strings.TrimSpace(request.Room)
	if request.ListenAddress == "" {
		request.ListenAddress = ":8999"
	}
	if request.PublicHost == "" {
		request.PublicHost = "localhost"
	}
	if request.Room == "" {
		request.Room = "watch"
	}
	s.mu.Lock()
	if s.localServer != nil || s.serverStarting {
		s.mu.Unlock()
		return LocalServerStatus{}, errors.New("a local Faro server is already running")
	}
	ctx, cancel := context.WithCancel(s.root)
	s.serverCancel = cancel
	s.serverStarting = true
	s.mu.Unlock()
	started := false
	defer func() {
		if started {
			return
		}
		s.mu.Lock()
		s.serverStarting = false
		s.serverCancel = nil
		s.mu.Unlock()
		cancel()
	}()
	listener, err := net.Listen("tcp", request.ListenAddress)
	if err != nil {
		return LocalServerStatus{}, fmt.Errorf("start local server: %w", err)
	}
	// A room hosted within the last day comes back with the same invite.
	key := hostedRoomKey(request, peer)
	kept, resumed := s.resumableRoom(key)
	joinToken := ""
	if request.Protected {
		joinToken = kept.JoinToken
		if joinToken == "" {
			joinToken, err = secureToken()
			if err != nil {
				_ = listener.Close()
				return LocalServerStatus{}, err
			}
		}
	}
	cfg := faroserver.DefaultConfig()
	cfg.Address = listener.Addr().String()
	cfg.JoinToken = joinToken
	cfg.InviteHost = request.PublicHost
	cfg.InviteRoom = request.Room
	cfg.PrintInvite = true
	cfg.StreamingDERPMapURL = strings.TrimSpace(request.StreamingDERPMapURL)
	cfg.StreamingEnabled = !request.DisableStreaming
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server, err := faroserver.New(cfg, buildinfo.EffectiveVersion(), logger)
	if err != nil {
		_ = listener.Close()
		return LocalServerStatus{}, err
	}
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		_ = listener.Close()
		return LocalServerStatus{}, err
	}
	localURL, err := invite.Format(invite.Invite{
		Address: net.JoinHostPort(localInviteHost(listener.Addr()), port), Room: request.Room,
		Fingerprint: server.Fingerprint(), JoinToken: joinToken,
	})
	if err != nil {
		_ = listener.Close()
		return LocalServerStatus{}, err
	}
	shareInvite := server.InviteURL()
	roomIdentity := kept.Tailcat
	if peer {
		endpoint, started, startErr := tailcattransport.StartRoom(ctx, listener.Addr().String(), kept.Tailcat)
		if startErr != nil && resumed {
			// A damaged identity must not keep the room from opening.
			endpoint, started, startErr = tailcattransport.StartRoom(ctx, listener.Addr().String(), tailcattransport.RoomIdentity{})
			resumed = false
		}
		if startErr != nil {
			cancel()
			_ = listener.Close()
			return LocalServerStatus{}, startErr
		}
		roomIdentity = started
		shared, _ := invite.Parse(localURL)
		shared.Address = "peer:8999"
		shared.Tailcat = endpoint
		shareInvite, err = invite.Format(shared)
		if err != nil {
			cancel()
			_ = listener.Close()
			return LocalServerStatus{}, err
		}
	}
	status := LocalServerStatus{
		Running: true, ListenAddress: listener.Addr().String(), ShareInvite: shareInvite,
		LocalInvite: localURL, Fingerprint: server.Fingerprint(), Resumed: resumed,
	}
	current := hosting{key: key, room: request.Room, fingerprint: server.Fingerprint()}
	if resumed {
		// The room's owner stays its owner, whoever rejoins first.
		server.ReserveOwner(request.Room, s.savedOwnerToken(invite.Invite{Fingerprint: server.Fingerprint(), Room: request.Room}))
		current.restore = kept.Queue
	}
	s.updateHostedRoom(key, func(room *hostedRoom) {
		room.JoinToken, room.Tailcat, room.Seen = joinToken, roomIdentity, time.Now()
		if !resumed {
			room.Queue = nil
		}
	})
	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		_ = listener.Close()
		return LocalServerStatus{}, ctx.Err()
	}
	done := make(chan struct{})
	s.localServer, s.serverCancel, s.serverStatus, s.serverStarting = server, cancel, status, false
	s.serverDone = done
	s.hosting = current
	s.mu.Unlock()
	started = true
	go s.markHostedRoomSeen(key, ctx.Done())
	go func() {
		defer close(done)
		defer cancel()
		err := server.ServeListener(ctx, listener)
		// The address is free again once this returns, so the room can be
		// hosted again on it straight away.
		_ = listener.Close()
		server.Wait()
		s.mu.Lock()
		if s.localServer == server {
			s.localServer, s.serverCancel = nil, nil
			s.serverStatus.Running = false
		}
		s.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "local_server", Message: err.Error(), Fatal: true}})
		}
	}()
	return status, nil
}

func (s *Service) ServerStatus() LocalServerStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.serverStatus
}

// StopServer closes the room this Faro hosts and returns once its address
// is free, so it can be hosted again at once.
func (s *Service) StopServer() {
	s.mu.Lock()
	server, cancel, done := s.localServer, s.serverCancel, s.serverDone
	s.localServer, s.serverCancel, s.serverDone = nil, nil, nil
	s.serverStatus.Running = false
	s.hosting = hosting{}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if server != nil {
		_ = server.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
}

func secureToken() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func localInviteHost(listenerAddr net.Addr) string {
	if listenerAddr == nil {
		return "localhost"
	}
	host, _, err := net.SplitHostPort(listenerAddr.String())
	if err != nil {
		return "localhost"
	}
	host = strings.Trim(host, "[]")
	switch host {
	case "", "0.0.0.0", "::":
		return "localhost"
	default:
		return host
	}
}
