package app

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
)

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return address
}

func waitLong(t *testing.T, message string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func newHostService(t *testing.T, state string) *Service {
	s := New(context.Background(), nil)
	s.SetStateDirectory(state)
	s.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
	return s
}

// A host who quits Faro and hosts the same room again gets the same invite:
// friends' clients, still retrying, rejoin on their own, the host is its
// owner again, and the queue comes back where it was paused.
func TestHostingARoomAgainKeepsItsInviteOwnerAndQueue(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	state := t.TempDir()
	request := ServerRequest{Mode: "advanced", ListenAddress: freeAddress(t), PublicHost: "127.0.0.1", Protected: true}
	host := newHostService(t, state)
	status, err := host.StartServer(request)
	if err != nil {
		t.Fatal(err)
	}
	if status.Resumed {
		t.Fatal("a room hosted for the first time was reported as resumed")
	}
	if err := host.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	guest := newHostService(t, t.TempDir())
	t.Cleanup(guest.Shutdown)
	if err := guest.Connect(ConnectionRequest{Invite: status.ShareInvite, Name: "Guest", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if err := host.SetPlaylist([]PlaylistInput{{URL: "https://example.test/one.mp4", Label: "one"}, {URL: "https://example.test/two.mp4", Label: "two"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.SelectPlaylist(1, ""); err != nil {
		t.Fatal(err)
	}
	if err := host.Seek(42); err != nil {
		t.Fatal(err)
	}
	// Quitting straight away, before the delayed save of the queue, still
	// keeps it.
	host.Shutdown()
	if room, ok := host.resumableRoom(hostedRoomKey(request, false)); !ok || room.Queue == nil || room.Queue.Selected != 1 || room.Queue.Position < 42 {
		t.Fatalf("quitting did not keep the queue: %+v", room.Queue)
	}

	again := newHostService(t, state)
	t.Cleanup(again.Shutdown)
	resumed, err := again.StartServer(request)
	if err != nil {
		t.Fatal(err)
	}
	if !resumed.Resumed || resumed.ShareInvite != status.ShareInvite || resumed.LocalInvite != status.LocalInvite {
		t.Fatalf("the room came back with another invite:\n%+v\n%+v", status, resumed)
	}
	if err := again.Connect(ConnectionRequest{Invite: resumed.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	if role := selfRole(t, again); role != protocol.RoleOwner {
		t.Fatalf("the host rejoined as %q", role)
	}
	waitLong(t, "the queue did not come back", func() bool {
		snapshot, err := again.Snapshot()
		return err == nil && len(snapshot.Playlist.Items) == 2 && snapshot.Playlist.Selected == 1 && snapshot.Playback.PositionSeconds >= 42 && snapshot.Playback.Paused
	})
	waitLong(t, "the guest did not rejoin on their own", func() bool {
		snapshot, err := again.Snapshot()
		_, guestErr := guest.Snapshot()
		return err == nil && guestErr == nil && len(snapshot.Participants) == 2
	})
	if role := selfRole(t, guest); role == protocol.RoleOwner {
		t.Fatal("the guest became owner")
	}
}

// Ending a hosted room on purpose forgets it: hosting it again makes a new
// invite, and the old one stops working.
func TestEndingAHostedRoomForgetsItsInvite(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	state := t.TempDir()
	request := ServerRequest{Mode: "advanced", ListenAddress: freeAddress(t), PublicHost: "127.0.0.1", Protected: true}
	host := newHostService(t, state)
	status, err := host.StartServer(request)
	if err != nil {
		t.Fatal(err)
	}
	host.LeaveRoom()
	again := newHostService(t, state)
	t.Cleanup(again.Shutdown)
	fresh, err := again.StartServer(request)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Resumed || fresh.ShareInvite == status.ShareInvite {
		t.Fatal("an ended room came back with its old invite")
	}
}
