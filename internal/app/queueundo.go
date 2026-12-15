package app

import (
	"errors"
	"slices"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
)

// maxQueueUndo bounds how many queue edits can be undone.
const maxQueueUndo = 20

// queueEdit is a change this participant made to the queue: the queue
// before it, and the items, by ID, it left.
type queueEdit struct {
	client *faroclient.Client
	before []protocol.PlaylistItem
	after  []string
}

var errUndoStale = errors.New("the queue changed since your last edit, so it can no longer be undone")

func (s *Service) recordQueueEdit(client *faroclient.Client, before, after []protocol.PlaylistItem) {
	edit := queueEdit{client: client, before: clonePlaylistItems(before), after: playlistItemIDs(after)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != client {
		return
	}
	s.queueUndo = append(s.queueUndo, edit)
	if len(s.queueUndo) > maxQueueUndo {
		s.queueUndo = slices.Delete(s.queueUndo, 0, len(s.queueUndo)-maxQueueUndo)
	}
}

// lastQueueEdit returns the latest edit that can still be undone: the
// queue holds exactly the items it left, in their order. Edits someone
// else built on cannot be undone, since that would discard their change;
// they are forgotten.
func (s *Service) lastQueueEdit(client *faroclient.Client) (queueEdit, bool) {
	current := playlistItemIDs(client.Snapshot().Playlist.Items)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queueUndo) == 0 {
		return queueEdit{}, false
	}
	last := s.queueUndo[len(s.queueUndo)-1]
	if last.client != client || !slices.Equal(last.after, current) {
		s.queueUndo = nil
		return queueEdit{}, false
	}
	return last, true
}

// CanUndoPlaylist reports whether this participant's last queue edit can be
// undone.
func (s *Service) CanUndoPlaylist() bool {
	client, err := s.connected()
	if err != nil {
		return false
	}
	_, ok := s.lastQueueEdit(client)
	return ok
}

// UndoPlaylist puts the queue back as it was before this participant's
// last edit, provided nobody changed it since. Undoing brings back which
// items the queue held and their order; items still in it keep their
// latest details, such as a duration found after the edit.
func (s *Service) UndoPlaylist() error {
	client, err := s.connected()
	if err != nil {
		return err
	}
	playlist := client.Snapshot().Playlist
	edit, ok := s.lastQueueEdit(client)
	if !ok {
		return errUndoStale
	}
	current := make(map[string]protocol.PlaylistItem, len(playlist.Items))
	for _, item := range playlist.Items {
		current[item.ID] = item
	}
	items := make([]protocol.PlaylistItem, len(edit.before))
	for index, item := range edit.before {
		if latest, ok := current[item.ID]; ok {
			item = latest
		}
		item.Media = cloneStreamMedia(item.Media)
		items[index] = item
	}
	revision := playlist.Revision
	if err := s.publishPlaylist(client, items, &revision, nil); err != nil {
		var commandErr *faroclient.CommandError
		if errors.As(err, &commandErr) && commandErr.Code == protocol.ErrorPlaylistConflict {
			return errUndoStale
		}
		return err
	}
	s.mu.Lock()
	if n := len(s.queueUndo); n > 0 && slices.Equal(s.queueUndo[n-1].after, edit.after) {
		s.queueUndo = s.queueUndo[:n-1]
	}
	s.mu.Unlock()
	return nil
}

func playlistItemIDs(items []protocol.PlaylistItem) []string {
	ids := make([]string, len(items))
	for index, item := range items {
		ids[index] = item.ID
	}
	return ids
}

func clonePlaylistItems(items []protocol.PlaylistItem) []protocol.PlaylistItem {
	cloned := make([]protocol.PlaylistItem, len(items))
	for index, item := range items {
		item.Media = cloneStreamMedia(item.Media)
		cloned[index] = item
	}
	return cloned
}
