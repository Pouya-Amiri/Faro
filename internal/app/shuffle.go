package app

import (
	"errors"
	"math/rand/v2"
	"slices"
)

// ShufflePlaylist preserves item IDs, local matches and the server's selection.
// Publish against the displayed revision so a concurrent edit isn't overwritten.
func (s *Service) ShufflePlaylist(upcoming bool, revision uint64) error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	list := client.Snapshot().Playlist
	start := 0
	if upcoming {
		start = max(0, list.Selected+1)
	}
	if len(list.Items)-start < 2 {
		return errors.New("need at least two videos to shuffle")
	}
	items := slices.Clone(list.Items)
	// Even a two-item shuffle should visibly change the queue.
	for slices.Equal(items[start:], list.Items[start:]) {
		rand.Shuffle(len(items)-start, func(i, j int) {
			items[start+i], items[start+j] = items[start+j], items[start+i]
		})
	}
	return s.publishPlaylist(client, items, &revision, list.Items)
}
