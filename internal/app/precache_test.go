package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/mediaid"
	"github.com/Pouya-Amiri/Faro/internal/mediastream"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/streamtransport"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

// usePrecacheDir points s's precached files at dir. It must be called before
// anything else uses precaching.
func usePrecacheDir(s *Service, dir string) {
	s.precacheOnce = sync.Once{}
	s.precacheDir = dir
}

// sharedFile is a provider sharing a file of random bytes, with its real
// fingerprint, so a received copy can be checked against it.
func sharedFile(t *testing.T, size int64) (*fakeProvider, []byte) {
	t.Helper()
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	identity, err := mediaid.Inspect(path, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	media := identity.Media
	media.DurationSeconds = 120
	source, err := mediastream.NewSource(mediastream.SourceConfig{Path: path, Media: media})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { source.Close() })
	capability := strings.Repeat("c", 32)
	if err := source.Authorize(capability, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	network := streamtransport.NewFakeNetwork()
	publisher, err := network.StartPublisher(context.Background(), streamtransport.PublisherConfig{HandleConn: source.HandleConn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { publisher.Close() })
	return &fakeProvider{network: network, publisher: publisher, source: source, media: media, capability: capability}, data
}

// precacheRoom is a scripted room in which provider shares its file as
// "offer" and the queue holds it as "item". Every request is granted.
func precacheRoom(t *testing.T, provider *fakeProvider, requests *atomic.Int32, revokes *atomic.Int32) *Service {
	t.Helper()
	var seq atomic.Int32
	s, room := scriptedService(t, []protocol.MediaStreamOffer{provider.offer("offer")}, nil, func(room *scriptedRoom, envelope protocol.Envelope) {
		switch envelope.Type {
		case protocol.TypeStreamRequest:
			requests.Add(1)
			requestID := "request-" + string(rune('a'+seq.Add(1)))
			room.send(protocol.TypeStreamRequestAccepted, envelope.ID, protocol.MediaStreamRequestAccepted{RequestID: requestID, OfferID: "offer"})
			room.send(protocol.TypeStreamGranted, "", provider.grant(t, envelope, requestID, "offer"))
		case protocol.TypeStreamRevoke:
			revokes.Add(1)
			acknowledge(room, envelope)
		default:
			acknowledge(room, envelope)
		}
	})
	usePrecacheDir(s, t.TempDir())
	s.streamFactory = provider.network
	media := provider.media
	room.send(protocol.TypePlaylistUpdated, "", protocol.Playlist{Revision: 1, Selected: -1, Items: []protocol.PlaylistItem{{ID: "item", Label: "movie", Media: &media}}})
	waitFor(t, "the queue never arrived", func() bool { return len(s.client.Snapshot().Playlist.Items) == 1 })
	go s.consumeClient(s.sessionCtx, s.client)
	return s
}

func waitForPrecache(t *testing.T, s *Service, state string) PrecacheStatus {
	t.Helper()
	var status PrecacheStatus
	waitFor(t, "the item was never "+state, func() bool {
		status = s.PrecacheStatuses()["item"]
		return status.State == state
	})
	return status
}

// A friend's shared file is received in full while nothing plays it, and
// becomes a local copy that plays without streaming.
func TestPrecacheReceivesAFriendsFile(t *testing.T) {
	provider, data := sharedFile(t, 3<<20+12345)
	var requests, revokes atomic.Int32
	s := precacheRoom(t, provider, &requests, &revokes)
	if err := s.PrecacheItem("item"); err != nil {
		t.Fatal(err)
	}
	waitForPrecache(t, s, "done")
	path := s.localSource(provider.media.Fingerprint)
	if path == "" {
		t.Fatal("the precached file is not a local copy")
	}
	if received, err := os.ReadFile(path); err != nil || !bytes.Equal(received, data) {
		t.Fatalf("the precached file differs from the shared one (%v)", err)
	}
	if filepath.Base(path) != "movie.mkv" {
		t.Fatalf("the precached file lost its name: %s", path)
	}
	if currentStream(s) != nil {
		t.Fatal("precaching started a stream for playing")
	}
	waitFor(t, "the precache's grant was not given back", func() bool { return revokes.Load() == requests.Load() })

	// The copy is remembered across restarts, and removing it forgets it.
	s.mu.Lock()
	delete(s.sources, provider.media.Fingerprint)
	s.mu.Unlock()
	usePrecacheDir(s, s.precacheDir)
	s.loadPrecache()
	if s.localSource(provider.media.Fingerprint) != path {
		t.Fatal("the precached copy was forgotten after a restart")
	}
	if err := s.RemovePrecache("item"); err != nil {
		t.Fatal(err)
	}
	if s.localSource(provider.media.Fingerprint) != "" {
		t.Fatal("a removed precached copy is still a local copy")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removing the precached copy left its file")
	}
}

// A file that is streaming to play it is precached through that stream,
// since the room grants one stream of a file per viewer.
func TestPrecacheReadsThroughThePlayingStream(t *testing.T) {
	provider, data := sharedFile(t, 2<<20+777)
	var requests, revokes atomic.Int32
	s := precacheRoom(t, provider, &requests, &revokes)
	if err := s.StreamFromOffer("offer"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stream never played", func() bool { phase, ok := streamPhaseOf(s); return ok && phase == streamActive })
	if err := s.PrecacheItem("item"); err != nil {
		t.Fatal(err)
	}
	waitForPrecache(t, s, "done")
	if received, err := os.ReadFile(s.localSource(provider.media.Fingerprint)); err != nil || !bytes.Equal(received, data) {
		t.Fatalf("the precached file differs from the shared one (%v)", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("precaching asked for a stream of its own (%d requests)", requests.Load())
	}
}

// A stream for playing the file takes over from a precache's own grant, and
// the precache continues through it.
func TestPrecacheGivesItsGrantToThePlayingStream(t *testing.T) {
	provider, data := sharedFile(t, 24<<20)
	var requests, revokes atomic.Int32
	s := precacheRoom(t, provider, &requests, &revokes)
	if err := s.PrecacheItem("item"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the precache never started receiving", func() bool {
		status := s.PrecacheStatuses()["item"]
		return status.State == "running" && status.Progress > 0 || status.State == "done"
	})
	if err := s.StreamFromOffer("offer"); err != nil {
		t.Fatal(err)
	}
	waitForPrecache(t, s, "done")
	if received, err := os.ReadFile(s.localSource(provider.media.Fingerprint)); err != nil || !bytes.Equal(received, data) {
		t.Fatalf("the precached file differs from the shared one (%v)", err)
	}
}

// downloadingResolver resolves links to a stream and downloads them to a
// file, counting both.
type downloadingResolver struct {
	resolves  atomic.Int32
	downloads atomic.Int32
	release   chan struct{}
}

func (r *downloadingResolver) Inspect(context.Context, string) (youtube.Info, error) {
	return youtube.Info{Title: "video", Duration: 120}, nil
}

func (r *downloadingResolver) Resolve(context.Context, string, int) (youtube.Stream, error) {
	r.resolves.Add(1)
	return youtube.Stream{CombinedURL: "https://cdn.example.test/video", Info: youtube.Info{Title: "video", Duration: 120}}, nil
}

func (r *downloadingResolver) Download(ctx context.Context, _ string, height int, dir, base string, progress func(done, total int64)) (youtube.Download, error) {
	r.downloads.Add(1)
	progress(1, 2)
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return youtube.Download{}, ctx.Err()
		}
	}
	path := filepath.Join(dir, base+".18.mp4")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return youtube.Download{}, err
	}
	if err := os.WriteFile(path, []byte("video"), 0o600); err != nil {
		return youtube.Download{}, err
	}
	return youtube.Download{Info: youtube.Info{Title: "video", Duration: 120, Selected: &youtube.Quality{Height: height}}, Combined: path}, nil
}

// A precached YouTube link plays from its saved copy, without yt-dlp.
func TestPrecachedYouTubeLinkPlaysFromItsCopy(t *testing.T) {
	s := startRoomService(t)
	usePrecacheDir(s, t.TempDir())
	resolver := &downloadingResolver{}
	s.mu.Lock()
	s.youtube = resolver
	client := s.client
	s.mu.Unlock()
	link := "https://www.youtube.com/watch?v=abcdefghijk"
	if err := s.SetPlaylist([]PlaylistInput{{URL: link, Label: "video"}}, nil); err != nil {
		t.Fatal(err)
	}
	itemID := client.Snapshot().Playlist.Items[0].ID
	if err := s.PrecacheItem(itemID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link was never precached", func() bool { return s.PrecacheStatuses()[itemID].State == "done" })
	if err := s.SelectPlaylist(0, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the room did not start", func() bool { return !client.Snapshot().Playback.Paused })
	if source := playerSource(s); !strings.HasPrefix(source, s.precacheDir) {
		t.Fatalf("the link did not play from its precached copy: %q", source)
	}
	if resolver.resolves.Load() != 0 {
		t.Fatal("a precached link was resolved with yt-dlp")
	}
	if playing := s.YouTubePlaying(); playing.Source != link {
		t.Fatalf("the playing link was not recorded: %#v", playing)
	}

	// Another quality is not precached.
	if err := s.SetYouTubeQuality(link, 480); err != nil {
		t.Fatal(err)
	}
	if status, ok := s.PrecacheStatuses()[itemID]; ok {
		t.Fatalf("a different quality counts as precached: %#v", status)
	}
}

// Cancelling a precache discards what it saved.
func TestCancelledPrecacheLeavesNothing(t *testing.T) {
	s := startRoomService(t)
	dir := t.TempDir()
	usePrecacheDir(s, dir)
	resolver := &downloadingResolver{release: make(chan struct{})}
	s.mu.Lock()
	s.youtube = resolver
	client := s.client
	s.mu.Unlock()
	if err := s.SetPlaylist([]PlaylistInput{{URL: "https://www.youtube.com/watch?v=abcdefghijk", Label: "video"}}, nil); err != nil {
		t.Fatal(err)
	}
	itemID := client.Snapshot().Playlist.Items[0].ID
	if err := s.PrecacheItem(itemID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the precache never reported progress", func() bool { return s.PrecacheStatuses()[itemID].Progress > 0 })
	if err := s.CancelPrecache(itemID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the cancelled precache is still listed", func() bool { _, ok := s.PrecacheStatuses()[itemID]; return !ok })
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a cancelled precache left files: %v", entries)
	}
}

// Faro's window and Faro Player's processes share the precache. Copies each
// of them finishes are all remembered, however their work interleaves.
func TestPrecacheProcessesSharingTheCacheKeepEachOthersCopies(t *testing.T) {
	dir := t.TempDir()
	first, second := New(context.Background(), nil), New(context.Background(), nil)
	usePrecacheDir(first, dir)
	usePrecacheDir(second, dir)
	first.loadPrecache()
	second.loadPrecache()
	finish := func(s *Service, name string) string {
		t.Helper()
		key := youtubePrecacheKey("https://youtu.be/"+name, 720)
		if err := os.WriteFile(filepath.Join(dir, name+".mp4"), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		job := &precacheJob{key: key, cancel: func() {}, status: PrecacheStatus{State: "running"}}
		s.precacheMu.Lock()
		s.precacheJobs[key] = job
		s.precacheMu.Unlock()
		s.finishPrecache(job, &precacheEntry{Kind: "youtube", Combined: name + ".mp4", Created: time.Now()}, nil)
		return key
	}
	keys := []string{finish(first, "one"), finish(second, "two")}

	again := New(context.Background(), nil)
	usePrecacheDir(again, dir)
	again.loadPrecache()
	for _, key := range keys {
		if again.precacheEntries[key] == nil {
			t.Fatalf("the copy %s was forgotten; kept %v", key, again.precacheEntries)
		}
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, precacheEntriesDir, "*.tmp"))
	if len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}
