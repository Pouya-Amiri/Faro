package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/invite"
)

// Rooms this device owns are remembered, so rejoining one later, with any
// invite, makes this participant its owner again. This replaces the
// "owner recovery invite" people had to copy and keep themselves.
const (
	ownedRoomsFile    = "owned-rooms.json"
	ownedRoomLifetime = 90 * 24 * time.Hour
	maxOwnedRooms     = 200
)

type ownedRoom struct {
	Token string    `json:"token"`
	Used  time.Time `json:"used"`
}

// ownedRoomKey names a room by its server's TLS identity and its name, so
// the same room is recognized whichever invite reaches it. The key is a
// digest and says nothing about the room by itself.
func ownedRoomKey(value invite.Invite) string {
	server := value.Fingerprint
	if server == "" {
		server = value.Address
	}
	digest := sha256.Sum256([]byte(server + "\x00" + value.Room))
	return hex.EncodeToString(digest[:])
}

// savedOwnerToken returns the owner capability remembered for the room the
// invite leads to, if any.
func (s *Service) savedOwnerToken(value invite.Invite) string {
	var rooms map[string]ownedRoom
	s.loadState(ownedRoomsFile, &rooms)
	room, ok := rooms[ownedRoomKey(value)]
	if !ok || time.Since(room.Used) > ownedRoomLifetime {
		return ""
	}
	return room.Token
}

// rememberOwnerToken records that this device owns the room. An empty token
// forgets it.
func (s *Service) rememberOwnerToken(value invite.Invite, token string) {
	err := updateState(s, ownedRoomsFile, func(rooms *map[string]ownedRoom) {
		if *rooms == nil {
			*rooms = make(map[string]ownedRoom)
		}
		key := ownedRoomKey(value)
		if token == "" {
			delete(*rooms, key)
			return
		}
		(*rooms)[key] = ownedRoom{Token: token, Used: time.Now()}
		pruneOwnedRooms(*rooms)
	})
	if err != nil {
		s.log("owner: could not remember the room: %v", err)
	}
}

// pruneOwnedRooms drops rooms unused for long and, past the limit, the ones
// used longest ago.
func pruneOwnedRooms(rooms map[string]ownedRoom) {
	for key, room := range rooms {
		if time.Since(room.Used) > ownedRoomLifetime {
			delete(rooms, key)
		}
	}
	for len(rooms) > maxOwnedRooms {
		oldest := ""
		for key, room := range rooms {
			if oldest == "" || room.Used.Before(rooms[oldest].Used) {
				oldest = key
			}
		}
		delete(rooms, oldest)
	}
}

// rejectedOwnerToken reports whether the server refused the owner
// capability, as happens when the room was closed and someone else opened
// it again.
func rejectedOwnerToken(err error) bool {
	var rejected *faroclient.RejectedError
	return errors.As(err, &rejected) && rejected.Code == "invalid_owner_token"
}

func (s *Service) currentOwnerToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ownerToken
}
