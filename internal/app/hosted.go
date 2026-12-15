package app

import (
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	tailcattransport "github.com/Pouya-Amiri/Faro/internal/streamtransport/tailcat"
)

// A room hosted with Faro closes with it. So that quitting Faro, or Faro
// crashing, does not lose the room, each hosted room's identity is kept: its
// join token and its Tailcat address. Hosting the same room again within a
// day gives it the same invite, so friends' clients, which keep retrying,
// rejoin on their own, and invites already handed out keep working. Its
// queue is kept too and comes back with it. Leaving the room on purpose
// forgets all of this, so its invites stop working.
const (
	hostedRoomsFile    = "hosted-rooms.json"
	hostedRoomLifetime = 24 * time.Hour
	maxHostedRooms     = 20
	// hostedSeenInterval is how often a running room is marked as seen,
	// so a room whose Faro crashed can still be resumed for a day.
	hostedSeenInterval = 5 * time.Minute
)

type hostedRoom struct {
	JoinToken string                        `json:"joinToken,omitempty"`
	Tailcat   tailcattransport.RoomIdentity `json:"tailcat"`
	Queue     *hostedQueue                  `json:"queue,omitempty"`
	Seen      time.Time                     `json:"seen"`
}

// hostedQueue is a hosted room's queue and where it was paused.
type hostedQueue struct {
	Items    []protocol.PlaylistItem `json:"items"`
	Selected int                     `json:"selected"`
	Position float64                 `json:"position"`
}

// hosting describes the room this Faro hosts now.
type hosting struct {
	key         string
	room        string
	fingerprint string
	// restore is the queue to bring back once its host rejoins.
	restore *hostedQueue
}

func hostedRoomKey(request ServerRequest, peer bool) string {
	if peer {
		return "peer\x00" + hostedRoomID
	}
	return "advanced\x00" + hostedRoomID + "\x00" + request.ListenAddress + "\x00" + request.PublicHost
}

// resumableRoom returns what is kept of a room hosted recently.
func (s *Service) resumableRoom(key string) (hostedRoom, bool) {
	var rooms map[string]hostedRoom
	s.loadState(hostedRoomsFile, &rooms)
	room, ok := rooms[key]
	if !ok || time.Since(room.Seen) > hostedRoomLifetime {
		return hostedRoom{}, false
	}
	return room, true
}

// updateHostedRoom changes what is kept of the room key; a nil change
// forgets it.
func (s *Service) updateHostedRoom(key string, change func(*hostedRoom)) {
	err := updateState(s, hostedRoomsFile, func(rooms *map[string]hostedRoom) {
		if change == nil {
			delete(*rooms, key)
			return
		}
		if *rooms == nil {
			*rooms = make(map[string]hostedRoom)
		}
		room := (*rooms)[key]
		change(&room)
		(*rooms)[key] = room
		for key, room := range *rooms {
			if time.Since(room.Seen) > hostedRoomLifetime {
				delete(*rooms, key)
			}
		}
		for len(*rooms) > maxHostedRooms {
			oldest := ""
			for key, room := range *rooms {
				if oldest == "" || room.Seen.Before((*rooms)[oldest].Seen) {
					oldest = key
				}
			}
			delete(*rooms, oldest)
		}
	})
	if err != nil {
		s.log("hosting: could not keep the room: %v", err)
	}
}

// markHostedRoomSeen records, while a room runs, that it is still hosted.
// Its queue is saved along with it, because uninterrupted playback changes
// nothing that would save it, and the position kept for a crash would
// otherwise fall behind.
func (s *Service) markHostedRoomSeen(key string, done <-chan struct{}) {
	ticker := time.NewTicker(hostedSeenInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			s.mu.RLock()
			client := s.client
			s.mu.RUnlock()
			if client == nil || !s.saveHostedQueue(client) {
				s.updateHostedRoom(key, func(room *hostedRoom) { room.Seen = time.Now() })
			}
		}
	}
}

// ownHostedRoom returns the room this Faro hosts if client is in it.
func (s *Service) ownHostedRoom(client *faroclient.Client) (hosting, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	current := s.hosting
	if current.key == "" || s.client != client || s.invite.Room != current.room || s.invite.Fingerprint != current.fingerprint {
		return hosting{}, false
	}
	return current, true
}

// keepHostedQueue records the queue of the room this Faro hosts, a moment
// after it changed, so a burst of changes is written once.
func (s *Service) keepHostedQueue(client *faroclient.Client) {
	if _, ok := s.ownHostedRoom(client); !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hostedQueueTimer != nil {
		return
	}
	s.hostedQueueTimer = time.AfterFunc(2*time.Second, func() {
		s.mu.Lock()
		s.hostedQueueTimer = nil
		s.mu.Unlock()
		s.saveHostedQueue(client)
	})
}

// saveHostedQueue records the queue, and where playback is in it, of the
// room this Faro hosts if client is in it, and reports whether it was.
func (s *Service) saveHostedQueue(client *faroclient.Client) bool {
	current, ok := s.ownHostedRoom(client)
	if !ok {
		return false
	}
	snapshot := localClockSnapshot(client)
	queue := &hostedQueue{Items: snapshot.Playlist.Items, Selected: snapshot.Playlist.Selected, Position: snapshot.Playback.PositionSeconds}
	s.updateHostedRoom(current.key, func(room *hostedRoom) {
		room.Queue, room.Seen = queue, time.Now()
	})
	return true
}

// restoreHostedQueue brings back the queue of a room hosted again, paused
// where it was, unless someone filled the new queue first.
func (s *Service) restoreHostedQueue(client *faroclient.Client) {
	current, ok := s.ownHostedRoom(client)
	if !ok || current.restore == nil {
		return
	}
	s.mu.Lock()
	s.hosting.restore = nil
	s.mu.Unlock()
	queue := current.restore
	if len(queue.Items) == 0 || len(client.Snapshot().Playlist.Items) != 0 {
		return
	}
	if err := s.publishPlaylist(client, queue.Items, nil, nil); err != nil {
		s.log("hosting: could not bring back the queue: %v", err)
		return
	}
	if queue.Selected < 0 || queue.Selected >= len(queue.Items) {
		return
	}
	if err := client.SelectPlaylist(protocol.PlaylistSelect{Index: queue.Selected, ItemID: queue.Items[queue.Selected].ID}); err != nil {
		return
	}
	if queue.Position > 0 {
		_ = client.SetPlayback(protocol.PlaybackSet{PositionSeconds: queue.Position, Paused: true, Rate: 1, Seek: true})
	}
}
