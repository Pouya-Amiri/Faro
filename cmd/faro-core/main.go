// Command faro-core runs one room for a Faro Player window. Stdin EOF leaves
// the room. Stdout carries only newline-delimited replies and service events.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/Pouya-Amiri/Faro/internal/app"
	"github.com/Pouya-Amiri/Faro/internal/identity"
)

type request struct {
	Op       string
	Name     string
	Text     string
	ID       string
	Target   string
	Index    int
	Sources  []string
	Revision uint64
	Settings *settings
	Timing   app.SubstituteTiming
}

func (r request) run(s *app.Service) error {
	switch r.Op {
	case "chat":
		return s.SendChat(r.Text)
	case "add":
		inputs := make([]app.PlaylistInput, len(r.Sources))
		for i, source := range r.Sources {
			inputs[i].Source = source
		}
		_, err := s.AppendPlaylist(inputs, false)
		return err
	case "spin":
		return s.SpinPlaylistWheel()
	case "play":
		return s.PlayPlaylistItem(r.Index, r.ID)
	case "move":
		return s.MovePlaylistItem(r.ID, r.Target)
	case "remove":
		return s.RemovePlaylistItem(r.ID)
	case "undo":
		return s.UndoPlaylist()
	case "stop-share":
		return s.StopOfferingStream()
	case "share":
		return s.OfferPlaylistStream(r.ID)
	case "locate":
		return s.LocatePlaylistItem(r.ID, r.Text)
	default:
		return r.tool(s)
	}
}

func connect(s *app.Service, r request) (string, error) {
	if strings.TrimSpace(r.Name) == "" {
		return "", errors.New("enter a display name")
	}
	switch r.Op {
	case "host":
		status, err := s.StartServer(app.ServerRequest{Mode: "peer"})
		if err != nil {
			return "", err
		}
		r.Text = status.LocalInvite
	case "join":
	default:
		return "", errors.New("expected host or join")
	}
	prefs := &app.Preferences{ChatOverlay: true, EndOfFile: app.EndNext}
	if r.Settings != nil {
		prefs = &r.Settings.Preferences
	}
	err := s.Connect(app.ConnectionRequest{
		Name: r.Name, Invite: r.Text,
		Preferences: prefs,
	})
	if err != nil {
		return "", err
	}
	return s.ParticipantInvite()
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: faro-core <player-ipc>")
		os.Exit(2)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	enc := json.NewEncoder(os.Stdout)
	send := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		if enc.Encode(v) != nil {
			cancel()
		}
	}
	// Availability can publish a room update, so refresh outside the event callback.
	refresh := make(chan struct{}, 1)
	cacheChanged := make(chan struct{}, 1)
	s := app.NewAttached(ctx, func(e app.Event) {
		if e.Precache {
			select {
			case cacheChanged <- struct{}{}:
			default:
			}
			return
		}
		send(e)
		if e.Snapshot != nil {
			select {
			case refresh <- struct{}{}:
			default:
			}
		}
	}, os.Args[1])
	defer s.Shutdown()
	if id, err := identity.Load(); err == nil {
		s.SetIdentity(id)
	}
	commands := make(chan request, 32)
	go func() {
		defer cancel()
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Buffer(nil, 4<<20)
		for scanner.Scan() {
			var r request
			if json.Unmarshal(scanner.Bytes(), &r) != nil {
				return
			}
			select {
			case commands <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		return
	case first := <-commands:
		if first.Settings != nil {
			if _, err := s.SetYouTubeAccount(first.Settings.Account); err != nil {
				send(map[string]string{"warning": err.Error()})
			}
		}
		invite, err := connect(s, first)
		if err != nil {
			send(map[string]string{"fatal": err.Error()})
			return
		}
		send(map[string]string{"invite": invite})
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh:
			send(details(s))
		case <-cacheChanged:
			send(map[string]any{"cache": s.PrecacheStatuses()})
		case r := <-commands:
			if r.Op == "index" || r.Op == "check-account" {
				go r.background(s, send)
				continue
			}
			if err := r.run(s); err != nil {
				send(map[string]string{"warning": err.Error()})
			} else {
				if r.Op == "save" {
					send(map[string]string{"notice": "Playlist saved"})
				}
				if r.Op == "quality" {
					send(map[string]any{"qualityId": r.ID, "height": r.Index})
				}
				if r.Op != "chat" {
					select {
					case refresh <- struct{}{}:
					default:
					}
				}
			}
		}
	}
}
