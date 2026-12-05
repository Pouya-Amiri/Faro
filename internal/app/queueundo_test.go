package app

import (
	"context"
	"testing"

	"github.com/Pouya-Amiri/Faro/internal/player"
)

// Undo puts back the queue from before this participant's own edit, but
// never discards a friend's edit made since.
func TestUndoNeverDiscardsAFriendsEdit(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	host, friend := New(context.Background(), nil), New(context.Background(), nil)
	status, err := host.StartServer(ServerRequest{Mode: "advanced", ListenAddress: "127.0.0.1:0", PublicHost: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Shutdown)
	t.Cleanup(friend.Shutdown)
	for _, s := range []*Service{host, friend} {
		s.startPlayer = func(context.Context, ConnectionRequest) (player.Player, error) { return newLifecyclePlayer(), nil }
		if err := s.Connect(ConnectionRequest{Invite: status.LocalInvite, Name: "someone", Player: "mpv"}); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name string) PlaylistInput {
		return PlaylistInput{URL: "https://example.test/" + name + ".mp4", Label: name}
	}
	labels := func(s *Service) []string {
		snapshot, _ := s.Snapshot()
		var result []string
		for _, item := range snapshot.Playlist.Items {
			result = append(result, item.Label)
		}
		return result
	}
	if err := host.SetPlaylist([]PlaylistInput{link("one")}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := host.AppendPlaylist([]PlaylistInput{link("two")}, false); err != nil {
		t.Fatal(err)
	}
	if !host.CanUndoPlaylist() {
		t.Fatal("the host's own edit cannot be undone")
	}
	if err := host.UndoPlaylist(); err != nil {
		t.Fatal(err)
	}
	if got := labels(host); len(got) != 1 || got[0] != "one" {
		t.Fatalf("after undo the queue is %v", got)
	}

	if _, err := host.AppendPlaylist([]PlaylistInput{link("three")}, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the friend did not see the host's edit", func() bool { return len(labels(friend)) == 2 })
	if _, err := friend.AppendPlaylist([]PlaylistInput{link("four")}, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the host did not see the friend's edit", func() bool { return len(labels(host)) == 3 })
	if host.CanUndoPlaylist() {
		t.Fatal("an edit a friend built on can be undone")
	}
	if err := host.UndoPlaylist(); err == nil {
		t.Fatal("undo discarded a friend's edit")
	}
	if got := labels(host); len(got) != 3 {
		t.Fatalf("the queue is %v", got)
	}
	if !friend.CanUndoPlaylist() {
		t.Fatal("the friend cannot undo their own latest edit")
	}
}
