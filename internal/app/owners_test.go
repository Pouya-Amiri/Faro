package app

import (
	"context"
	"testing"

	"github.com/Pouya-Amiri/Faro/internal/invite"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
)

func selfRole(t *testing.T, s *Service) protocol.Role {
	t.Helper()
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, participant := range snapshot.Participants {
		if participant.ID == snapshot.SelfID {
			return participant.Role
		}
	}
	t.Fatal("this participant is not in the room")
	return ""
}

// The owner of a room that is still open rejoins it as its owner with an
// ordinary invite, without an owner recovery invite.
func TestOwnerRejoinsTheirRoomAsOwnerWithAnyInvite(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	server := New(context.Background(), nil)
	status, err := server.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost", Room: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Shutdown)
	owner, friend := New(context.Background(), nil), New(context.Background(), nil)
	owner.SetStateDirectory(t.TempDir())
	t.Cleanup(owner.Shutdown)
	t.Cleanup(friend.Shutdown)
	for _, s := range []*Service{owner, friend} {
		s.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	}
	if err := owner.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Owner", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if role := selfRole(t, owner); role != protocol.RoleOwner {
		t.Fatalf("the first participant is %q", role)
	}
	if err := friend.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Friend", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	// The owner leaves; the friend keeps the room open and hands out an
	// ordinary invite, which carries no owner capability.
	owner.LeaveRoom()
	shared, err := friend.ParticipantInvite()
	if err != nil {
		t.Fatal(err)
	}
	if parsed, _ := invite.Parse(shared); parsed.OwnerToken != "" {
		t.Fatal("a participant's invite carried the owner capability")
	}
	if err := owner.Connect(ConnectionRequest{Invite: shared, Name: "Owner", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if role := selfRole(t, owner); role != protocol.RoleOwner {
		t.Fatalf("the owner rejoined as %q", role)
	}
}

// A remembered owner capability the room no longer accepts does not keep
// anyone out: they join as a member and the capability is forgotten.
func TestStaleOwnerCapabilityJoinsAsMember(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	server := New(context.Background(), nil)
	status, err := server.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost", Room: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Shutdown)
	first, second := New(context.Background(), nil), New(context.Background(), nil)
	second.SetStateDirectory(t.TempDir())
	t.Cleanup(first.Shutdown)
	t.Cleanup(second.Shutdown)
	for _, s := range []*Service{first, second} {
		s.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	}
	if err := first.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "First", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	parsed, err := invite.Parse(status.LocalInvite)
	if err != nil {
		t.Fatal(err)
	}
	second.rememberOwnerToken(parsed, "a-capability-from-an-earlier-room-of-this-name")
	if err := second.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Second", Player: "mpv"}); err != nil {
		t.Fatalf("a stale owner capability kept the participant out: %v", err)
	}
	if role := selfRole(t, second); role == protocol.RoleOwner {
		t.Fatal("a stale owner capability made the participant owner")
	}
	if token := second.savedOwnerToken(parsed); token != "" {
		t.Fatalf("the stale capability was kept: %q", token)
	}
}
