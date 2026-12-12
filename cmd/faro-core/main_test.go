package main

import (
	"testing"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/app"
	"github.com/Pouya-Amiri/Faro/internal/invite"
)

// A normal Faro host and an attached client exercise the real room protocol
// over loopback without needing a display, a media player or rendezvous.
func TestJoinStandaloneRoom(t *testing.T) {
	chat := make(chan string, 1)
	spins := make(chan string, 2)
	host := app.New(t.Context(), func(e app.Event) {
		if e.Wheel != nil {
			spins <- e.Wheel.ID
		}
		if e.Chat != nil {
			chat <- e.Chat.Message
		}
	})
	defer host.Shutdown()
	status, err := host.StartServer(app.ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", Protected: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Connect(app.ConnectionRequest{Invite: status.LocalInvite, Name: "Host", Player: "mpv"}); err != nil {
		t.Fatal(err)
	}
	guest := app.NewAttached(t.Context(), func(app.Event) {}, "unused")
	defer guest.Shutdown()
	link, err := connect(guest, request{Op: "join", Text: status.LocalInvite, Name: "Guest"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := invite.Parse(link)
	if err != nil || parsed.OwnerToken != "" {
		t.Fatal("expected a participant invite")
	}
	if err := (request{Op: "chat", Text: "hello"}).run(guest); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-chat:
		if msg != "hello" {
			t.Fatalf("chat %q", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("chat did not reach host")
	}
	run := func(r request) {
		t.Helper()
		if err := r.run(guest); err != nil {
			t.Fatalf("%s: %v", r.Op, err)
		}
	}
	run(request{Op: "add", Sources: []string{"https://example.test/one.mp4", "https://example.test/two.mp4"}})
	snap, err := guest.Snapshot()
	if err != nil || len(snap.Playlist.Items) != 2 {
		t.Fatal("missing queue items", err)
	}
	a, b := snap.Playlist.Items[0].ID, snap.Playlist.Items[1].ID
	run(request{Op: "move", ID: a, Target: b})
	run(request{Op: "remove", ID: b})
	run(request{Op: "undo"})
	snap, err = guest.Snapshot()
	if err != nil || len(snap.Playlist.Items) != 2 || snap.Playlist.Items[0].ID != b {
		t.Fatal("undo did not restore reordered queue", err)
	}

	run(request{Op: "spin"})
	select {
	case id := <-spins:
		snapshot, err := guest.Snapshot()
		if err != nil || snapshot.PlaylistWheel == nil || snapshot.PlaylistWheel.ID != id || len(snapshot.PlaylistWheel.Items) != 2 {
			t.Fatal("host and guest did not receive the same wheel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("spin did not reach host")
	}
}
