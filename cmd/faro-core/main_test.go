package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/app"
	"github.com/Pouya-Amiri/Faro/internal/invite"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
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

	path := filepath.Join(t.TempDir(), "watch.m3u8")
	run(request{Op: "save", Text: path})
	run(request{Op: "shuffle-all", Revision: snap.Playlist.Revision})
	current, _ := guest.Snapshot()
	if current.Playlist.Items[0].ID != a {
		t.Fatal("shuffle did not change order")
	}
	if (request{Op: "clear", Revision: snap.Playlist.Revision}).run(guest) == nil {
		t.Fatal("stale clear accepted")
	}
	run(request{Op: "clear", Revision: current.Playlist.Revision})
	current, _ = guest.Snapshot()
	if len(current.Playlist.Items) != 0 {
		t.Fatal("clear failed")
	}
	run(request{Op: "load", Text: path})
	current, _ = guest.Snapshot()
	if len(current.Playlist.Items) != 2 || current.Playlist.Items[0].URL != snap.Playlist.Items[0].URL {
		t.Fatal("playlist round trip failed")
	}
	run(request{Op: "settings", Settings: &settings{Preferences: app.Preferences{EndOfFile: app.EndPause, YouTubeMaxHeight: 720, StreamCacheLimit: -1}}})
	if err := (request{Op: "role", ID: current.SelfID, Text: "moderator"}).run(host); err != nil {
		t.Fatal(err)
	}
	if err := (request{Op: "mode", Text: "moderated"}).run(host); err != nil {
		t.Fatal(err)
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

// Videos are added in order, without holding up whoever asks for them.
func TestAddsRunInOrderBesideOtherCommands(t *testing.T) {
	release := make(chan struct{})
	added := make(chan string, 3)
	add := startAdds(t.Context(), func(r request) error {
		inputs := playlistInputs(r.Sources, func(string) (youtube.QuickInfo, error) {
			<-release
			return youtube.QuickInfo{Title: "Named"}, nil
		})
		if len(inputs) != 1 || inputs[0].Label != "Named" {
			t.Errorf("inputs %+v", inputs)
		}
		added <- r.ID
		return nil
	}, func(error) {})
	started := time.Now()
	for _, id := range []string{"a", "b", "c"} {
		if !add(request{Op: "add", ID: id, Sources: []string{"https://www.youtube.com/watch?v=aqz-KE-bpKQ"}}) {
			t.Fatal("add refused")
		}
	}
	if time.Since(started) > time.Second || len(added) != 0 {
		t.Fatal("adding waited for the lookups")
	}
	close(release)
	var order []string
	for range 3 {
		select {
		case id := <-added:
			order = append(order, id)
		case <-time.After(5 * time.Second):
			t.Fatal("videos were not added")
		}
	}
	if !slices.Equal(order, []string{"a", "b", "c"}) {
		t.Fatalf("order %v", order)
	}
}
