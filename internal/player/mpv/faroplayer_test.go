package mpv

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"slices"
	"testing"

	"github.com/Pouya-Amiri/Faro/internal/player"
)

func TestFaroPlayerStartsADedicatedControlledWindow(t *testing.T) {
	args := Config{Profile: ProfileFaroPlayer, ExtraArgs: []string{"--input-ipc-server=wrong", "--fs"}}.
		arguments("/run/faro/socket", "/media/movie.mkv")
	want := []string{"--fs", "--input-ipc-server=/run/faro/socket", "/media/movie.mkv"}
	if !slices.Equal(args, want) {
		t.Fatalf("arguments = %v, want %v", args, want)
	}
	for _, mpvOnly := range []string{"--idle=yes", "--force-window=yes", "--no-terminal"} {
		if slices.Contains(args, mpvOnly) {
			t.Fatalf("Faro Player got mpv-only option %s: %v", mpvOnly, args)
		}
	}
}

func TestOnlyFaroPlayerResolvesYouTubeItself(t *testing.T) {
	if !(&MPV{profile: ProfileFaroPlayer}).Capabilities().ResolvesYouTube {
		t.Fatal("Faro Player should resolve YouTube itself")
	}
	if (&MPV{profile: ProfileMPV}).Capabilities().ResolvesYouTube {
		t.Fatal("mpv should be given resolved streams")
	}
	if loadTimeout(ProfileFaroPlayer) <= loadTimeout(ProfileMPV) {
		t.Fatal("Faro Player needs longer to load pages it resolves itself")
	}
}

// commandsSent answers every request on server and returns the commands.
func commandsSent(t *testing.T, instance *MPV, server net.Conn, count int) <-chan []any {
	t.Helper()
	seen := make(chan []any, count)
	go func() {
		reader := bufio.NewReader(server)
		for range count {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return
			}
			var request struct {
				Command   []any `json:"command"`
				RequestID int64 `json:"request_id"`
			}
			_ = json.Unmarshal(line, &request)
			seen <- request.Command
			instance.pendingMu.Lock()
			pending := instance.pending[request.RequestID]
			instance.pendingMu.Unlock()
			pending <- response{RequestID: request.RequestID, Error: "success"}
		}
	}()
	return seen
}

func newFaroPlayerForTest(t *testing.T) (*MPV, net.Conn) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	instance := newMPV(client, wedgedWriteTimeout)
	instance.profile = ProfileFaroPlayer
	t.Cleanup(func() { instance.Close() })
	return instance, server
}

func TestFaroPlayerShowsChatNatively(t *testing.T) {
	instance, server := newFaroPlayerForTest(t)
	seen := commandsSent(t, instance, server, 2)
	lines := []player.ChatLine{{Author: "Alice", Text: "look {\\b1}here"}}
	if err := instance.ShowChat(context.Background(), lines); err != nil {
		t.Fatal(err)
	}
	command := <-seen
	encoded, _ := json.Marshal(command)
	if want := `["set_property","faro-chat",[{"author":"Alice","text":"look {\\b1}here"}]]`; string(encoded) != want {
		t.Fatalf("chat command = %s, want %s", encoded, want)
	}
	if err := instance.ShowChat(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(<-seen)
	if want := `["set_property","faro-chat",[]]`; string(encoded) != want {
		t.Fatalf("clearing chat sent %s, want %s", encoded, want)
	}
}

func TestFaroPlayerShowsCachedRanges(t *testing.T) {
	instance, server := newFaroPlayerForTest(t)
	seen := commandsSent(t, instance, server, 2)
	if err := instance.ShowCachedRanges(context.Background(), [][2]float64{{0, 0.25}, {0.5, 1}}); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(<-seen)
	if want := `["set_property","faro-cache-ranges",[[0,0.25],[0.5,1]]]`; string(encoded) != want {
		t.Fatalf("cache command = %s, want %s", encoded, want)
	}
	if err := instance.ShowCachedRanges(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(<-seen)
	if want := `["set_property","faro-cache-ranges",[]]`; string(encoded) != want {
		t.Fatalf("clearing cache sent %s, want %s", encoded, want)
	}
}

func TestFaroPlayerShowsQueue(t *testing.T) {
	instance, server := newFaroPlayerForTest(t)
	seen := commandsSent(t, instance, server, 2)
	entries := []player.QueueEntry{{Title: "First", Channel: "A channel", Current: true}, {Title: "Second"}}
	if err := instance.ShowQueue(context.Background(), entries); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(<-seen)
	want := `["set_property","faro-queue",[{"channel":"A channel","current":true,"title":"First"},{"current":false,"title":"Second"}]]`
	if string(encoded) != want {
		t.Fatalf("queue command = %s, want %s", encoded, want)
	}
	if err := instance.ShowQueue(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(<-seen)
	if want := `["set_property","faro-queue",null]`; string(encoded) != want {
		t.Fatalf("releasing the queue sent %s, want %s", encoded, want)
	}
}

func TestOtherPlayersIgnoreCachedRanges(t *testing.T) {
	// No control channel is needed: nothing may be sent.
	if err := (&MPV{profile: ProfileMPV}).ShowCachedRanges(context.Background(), [][2]float64{{0, 1}}); err != nil {
		t.Fatal(err)
	}
}
