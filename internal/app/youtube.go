package app

import (
	"context"
	"errors"
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

const (
	// youtubeDetailsTimeout bounds filling in a queued link's details.
	youtubeDetailsTimeout = 2 * time.Minute
	// youtubeDetailLookups is how many queued links' details are looked up
	// at once. Each lookup runs yt-dlp, a heavy process, and YouTube limits
	// clients that ask too much at once, so a long playlist is worked
	// through a few links at a time.
	youtubeDetailLookups = 2
)

// errQueueUnchanged ends a queue edit that has nothing to change.
var errQueueUnchanged = errors.New("queue unchanged")

// YouTubeQuickInfo returns a video's title and channel quickly, without
// waiting for yt-dlp, so a link can be queued at once. It fails for links
// that have no quick title, such as a channel's /live address, which then
// need YouTubeInfo.
func (s *Service) YouTubeQuickInfo(source string) (youtube.QuickInfo, error) {
	quick, supported := s.youtube.(interface {
		QuickInfo(context.Context, string) (youtube.QuickInfo, error)
	})
	if !supported {
		return youtube.QuickInfo{}, errors.New("quick YouTube details are not available")
	}
	return quick.QuickInfo(s.root, source)
}

type youtubeAccounts interface {
	SetAccount(youtube.Account) error
	Account() youtube.Account
	CheckAccount(context.Context) (youtube.AccountStatus, error)
}

// SetYouTubeAccount chooses the browser or cookies file whose YouTube sign-in
// yt-dlp uses. The account never leaves this device: yt-dlp sends its
// cookies only to YouTube.
func (s *Service) SetYouTubeAccount(account youtube.Account) (youtube.Account, error) {
	accounts, supported := s.youtube.(youtubeAccounts)
	if !supported {
		return youtube.Account{}, errors.New("YouTube sign-in is not available")
	}
	if err := accounts.SetAccount(account); err != nil {
		return youtube.Account{}, err
	}
	return accounts.Account(), nil
}

// CheckYouTubeAccount reports whether yt-dlp finds a YouTube sign-in where
// the account says.
func (s *Service) CheckYouTubeAccount() (youtube.AccountStatus, error) {
	accounts, supported := s.youtube.(youtubeAccounts)
	if !supported {
		return youtube.AccountStatus{}, errors.New("YouTube sign-in is not available")
	}
	return accounts.CheckAccount(s.root)
}

// fillYouTubeDetails adds the duration and channel to YouTube links that
// were queued before yt-dlp had read them. The page queues a link as soon as
// its title is known; the rest of its details follow here. They are set only
// on the item this participant added, and only while still unknown.
func (s *Service) fillYouTubeDetails(client *faroclient.Client, items []protocol.PlaylistItem) {
	for _, item := range items {
		if item.URL == "" || !youtube.IsURL(item.URL) || item.Media == nil || item.Media.DurationSeconds > 0 && item.Channel != "" {
			continue
		}
		go s.fillYouTubeDuration(client, item.ID, item.URL)
	}
}

func (s *Service) fillYouTubeDuration(client *faroclient.Client, itemID, source string) {
	ctx, cancel := context.WithCancel(s.root)
	defer cancel()
	// Leaving the room ends the wait; another room has another queue.
	go func() {
		select {
		case <-client.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	select {
	case s.youtubeDetailSlots <- struct{}{}:
		defer func() { <-s.youtubeDetailSlots }()
	case <-ctx.Done():
		return
	}
	inspectCtx, cancelInspect := context.WithTimeout(ctx, youtubeDetailsTimeout)
	defer cancelInspect()
	info, err := s.youtube.Inspect(inspectCtx, source)
	if err != nil || inspectCtx.Err() != nil {
		return
	}
	duration := info.Duration
	if info.Live {
		// A live broadcast's duration is not its length.
		duration = 0
	}
	err = s.editPlaylist(client, false, func(items []protocol.PlaylistItem) ([]protocol.PlaylistItem, error) {
		for index := range items {
			item := &items[index]
			if item.ID != itemID {
				continue
			}
			if item.URL != source || item.Media == nil {
				return nil, errQueueUnchanged
			}
			changed := false
			if item.Media.DurationSeconds <= 0 && duration > 0 {
				item.Media.DurationSeconds = duration
				changed = true
			}
			if item.Channel == "" && info.Channel != "" {
				item.Channel = info.Channel
				changed = true
			}
			if !changed {
				return nil, errQueueUnchanged
			}
			return items, nil
		}
		return nil, errQueueUnchanged
	})
	if err != nil && !errors.Is(err, errQueueUnchanged) {
		s.log("youtube: could not add the details of a queued link: %v", err)
	}
}

// YtDlpVersion reports the installed yt-dlp's version and, when checkLatest
// is set, whether GitHub has a newer release.
func (s *Service) YtDlpVersion(checkLatest bool) (youtube.YtDlpVersion, error) {
	versions, supported := s.youtube.(interface {
		YtDlpVersion(context.Context, bool) (youtube.YtDlpVersion, error)
	})
	if !supported {
		return youtube.YtDlpVersion{}, errors.New("yt-dlp versions are not available")
	}
	ctx, cancel := context.WithTimeout(s.root, time.Minute)
	defer cancel()
	return versions.YtDlpVersion(ctx, checkLatest)
}
