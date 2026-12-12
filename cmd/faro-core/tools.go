package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/Pouya-Amiri/Faro/internal/app"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

// Local choices never travel on the room protocol.
type settings struct {
	app.Preferences
	Account youtube.Account
}

func (p settings) apply(s *app.Service) error {
	if err := s.SetEndOfFile(p.EndOfFile); err != nil {
		return err
	}
	s.SetAutoOfferEnabled(p.AutoOffer)
	s.SetChatOverlayEnabled(p.ChatOverlay)
	s.SetSponsorBlockEnabled(p.SponsorBlock)
	s.SetStreamCacheLimit(p.StreamCacheLimit)
	if err := s.SetYouTubeMaxQuality(p.YouTubeMaxHeight); err != nil {
		return err
	}
	if _, err := s.SetYouTubeAccount(p.Account); err != nil {
		_, _ = s.SetYouTubeAccount(youtube.Account{})
		return err
	}
	return nil
}

func (r request) tool(s *app.Service) error {
	switch r.Op {
	case "settings":
		if r.Settings != nil {
			return r.Settings.apply(s)
		}
	case "mode":
		return s.SetRoomMode(protocol.RoomMode(r.Text))
	case "role":
		return s.SetRole(r.ID, protocol.Role(r.Text))
	case "kick":
		return s.KickParticipant(r.ID)
	case "ban":
		return s.BanParticipant(r.ID)
	case "unban":
		return s.LiftBan(r.ID)
	case "precache":
		return s.PrecacheItem(r.ID)
	case "cancel-cache":
		return s.CancelPrecache(r.ID)
	case "remove-cache":
		return s.RemovePrecache(r.ID)
	case "substitute":
		return s.SetSubstitute(r.ID, r.Text)
	case "remove-substitute":
		return s.RemoveSubstitute(r.ID)
	case "timing":
		return s.SetSubstituteTiming(r.ID, r.Timing)
	case "quality":
		snap, err := s.Snapshot()
		if err != nil {
			return err
		}
		for _, item := range snap.Playlist.Items {
			if item.ID == r.ID {
				return s.ChangeYouTubeQuality(item.URL, r.Index)
			}
		}
		return errors.New("video no longer in queue")
	case "shuffle", "shuffle-all":
		return s.ShufflePlaylist(r.Op == "shuffle", r.Revision)
	case "clear":
		return s.SetPlaylist(nil, &r.Revision)
	case "save":
		data, err := s.PlaylistFile()
		if err != nil {
			return err
		}
		return os.WriteFile(r.Text, data, 0600)
	case "load":
		inputs, err := app.ReadPlaylistFile(r.Text)
		if err != nil {
			return err
		}
		_, err = s.AppendPlaylist(inputs, false)
		return err
	}
	return errors.New("unknown room action")
}

func (r request) background(s *app.Service, send func(any)) {
	var message string
	var err error
	if r.Op == "index" {
		var count int
		count, err = s.IndexMediaDirectory(r.Text)
		message = fmt.Sprintf("Indexed %d media files", count)
	} else {
		var status youtube.AccountStatus
		status, err = s.CheckYouTubeAccount()
		message = status.Message
	}
	if err != nil {
		message = err.Error()
	}
	send(map[string]any{"notice": message, "availability": s.PlaylistAvailability(), "substitutes": s.Substitutes()})
}

func details(s *app.Service) map[string]any {
	videos := map[string]bool{}
	snap, _ := s.Snapshot()
	for _, item := range snap.Playlist.Items {
		if youtube.IsURL(item.URL) {
			videos[item.ID] = true
		}
	}
	return map[string]any{"availability": s.PlaylistAvailability(), "substitutes": s.Substitutes(), "cache": s.PrecacheStatuses(), "youtubeItems": videos, "canUndo": s.CanUndoPlaylist(), "canBan": s.BansAvailable(), "streaming": s.StreamingAvailable()}
}
