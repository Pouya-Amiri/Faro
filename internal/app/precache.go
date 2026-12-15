package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	faroclient "github.com/Pouya-Amiri/Faro/internal/client"
	"github.com/Pouya-Amiri/Faro/internal/mediaid"
	"github.com/Pouya-Amiri/Faro/internal/mediastream"
	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

// Precaching saves a queue item to this device ahead of time, while
// something else may be playing: a YouTube link is downloaded with yt-dlp,
// and a file a friend shares is received in full. A precached file is then
// played like any local copy, which starts at once and cannot stall.
//
// Precached files are kept in the user cache directory, each finished copy
// described by a file of its own in precacheEntriesDir, so they survive
// restarts; each is removed after precacheLifetime or when the user removes
// it. Every Faro process on the device (Faro's window and each of Faro
// Player's) shares the cache, and as no file describes more than one copy,
// none can overwrite another's.

// precacheLifetime is how long a precached file is kept.
var precacheLifetime = 14 * 24 * time.Hour

// precacheEntriesDir is the precache directory's folder of entry files.
const precacheEntriesDir = "entries"

// Variables so tests can shorten them.
var (
	precacheGrantTimeout = time.Minute
	precacheRetryDelay   = 3 * time.Second
	precacheMaxFailures  = 6
	precacheWaitInterval = time.Second
)

// PrecacheStatus describes a queue item's precached copy for the page.
type PrecacheStatus struct {
	// State is "running", "waiting" (for the stream already playing it to
	// end, or for a friend to share it), "done" or "failed".
	State string `json:"state"`
	// Progress is the fraction saved so far, while running.
	Progress float64 `json:"progress,omitempty"`
	Error    string  `json:"error,omitempty"`
}

// precacheEntry is a finished precached copy, as its entry file stores it.
// Paths are relative to the precache directory.
type precacheEntry struct {
	Key         string        `json:"key"`
	Kind        string        `json:"kind"` // "youtube" or "file"
	URL         string        `json:"url,omitempty"`
	Height      int           `json:"height,omitempty"`
	Fingerprint string        `json:"fingerprint,omitempty"`
	Video       string        `json:"video,omitempty"`
	Audio       string        `json:"audio,omitempty"`
	Combined    string        `json:"combined,omitempty"`
	File        string        `json:"file,omitempty"`
	Info        *youtube.Info `json:"info,omitempty"`
	Created     time.Time     `json:"created"`
}

func (e precacheEntry) files() []string {
	var files []string
	for _, name := range []string{e.Video, e.Audio, e.Combined, e.File} {
		if name != "" {
			files = append(files, name)
		}
	}
	return files
}

// precacheJob is a precache in progress.
type precacheJob struct {
	key    string
	cancel context.CancelFunc
	status PrecacheStatus

	// A file job's request for a grant, while one is in flight or held.
	// Grants and revocations are routed to it by offer and request.
	offerID       string
	requestID     string
	grants        chan protocol.MediaStreamGranted
	attemptCancel context.CancelFunc
}

type youtubeDownloader interface {
	Download(ctx context.Context, source string, height int, dir, base string, progress func(done, total int64)) (youtube.Download, error)
}

func youtubePrecacheKey(source string, height int) string {
	return fmt.Sprintf("youtube|%d|%s", height, source)
}

func filePrecacheKey(fingerprint string) string { return "file|" + fingerprint }

// precacheBase names a precache's files after its key.
func precacheBase(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:12])
}

// precacheEntryName is where, relative to the precache directory, the
// entry of the copy key is kept.
func precacheEntryName(key string) string {
	return filepath.Join(precacheEntriesDir, precacheBase(key)+".json")
}

// loadPrecache reads the entries once: finished copies whose files are still
// there and not expired become known, and file copies become local copies.
// Leftovers of copies that were never finished, or that expired, are
// removed.
func (s *Service) loadPrecache() {
	s.precacheOnce.Do(func() {
		s.precacheMu.Lock()
		if s.precacheDir == "" {
			if root, err := os.UserCacheDir(); err == nil {
				s.precacheDir = filepath.Join(root, "faro", "precache")
			} else {
				s.precacheDir = filepath.Join(os.TempDir(), "faro-precache")
			}
		}
		dir := s.precacheDir
		s.precacheEntries = make(map[string]*precacheEntry)
		s.precacheJobs = make(map[string]*precacheJob)
		kept := make(map[string]bool)
		var files []precacheEntry
		names, _ := filepath.Glob(filepath.Join(dir, precacheEntriesDir, "*.json"))
		for _, name := range names {
			var entry precacheEntry
			raw, err := os.ReadFile(name)
			if err != nil || json.Unmarshal(raw, &entry) != nil || entry.Key == "" ||
				time.Since(entry.Created) > precacheLifetime || !precacheFilesExist(dir, entry) {
				continue
			}
			s.precacheEntries[entry.Key] = &entry
			kept[precacheEntryName(entry.Key)] = true
			for _, file := range entry.files() {
				kept[filepath.Clean(file)] = true
			}
			if entry.Kind == "file" {
				files = append(files, entry)
			}
		}
		s.precacheMu.Unlock()
		sweepPrecacheDir(dir, kept)
		for _, entry := range files {
			s.rememberSource(entry.Fingerprint, filepath.Join(dir, entry.File))
		}
	})
}

func precacheFilesExist(dir string, entry precacheEntry) bool {
	files := entry.files()
	for _, name := range files {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return len(files) > 0
}

// sweepPrecacheDir removes files no finished copy uses and that were left
// alone for a day, such as an abandoned partial download or an expired
// copy and its entry. A day also spares what another Faro process is still
// saving, or saved after this one read the entries.
func sweepPrecacheDir(dir string, kept map[string]bool) {
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil || kept[relative] {
			return nil
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.Remove(path)
		}
		return nil
	})
}

// savePrecacheEntry writes the entry of a finished copy. A failed save is
// logged: the copy stays usable until Faro quits, but would be forgotten by
// the next run.
func (s *Service) savePrecacheEntry(dir string, entry precacheEntry) {
	raw, err := json.MarshalIndent(entry, "", "  ")
	if err == nil {
		err = writeFileAtomically(filepath.Join(dir, precacheEntryName(entry.Key)), raw)
	}
	if err != nil {
		s.log("precache: could not save %s: %v", entry.Key, err)
	}
}

// writeFileAtomically replaces path with data through a temporary file of
// its own, so a reader never sees a partly written file.
func writeFileAtomically(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := temporary.Name()
	_, err = temporary.Write(data)
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

// precacheKeyFor names what precaching item saves, or "" if it cannot be
// precached.
func (s *Service) precacheKeyFor(item protocol.PlaylistItem) string {
	switch {
	case youtube.IsURL(item.URL):
		return youtubePrecacheKey(item.URL, s.youtubeHeight(item.URL))
	case item.URL == "" && item.Media != nil && strings.HasPrefix(item.Media.Fingerprint, "file-v1:"):
		return filePrecacheKey(item.Media.Fingerprint)
	}
	return ""
}

// PrecacheStatuses reports, by queue item ID, the items that are precached
// or being precached.
func (s *Service) PrecacheStatuses() map[string]PrecacheStatus {
	s.loadPrecache()
	result := make(map[string]PrecacheStatus)
	client, err := s.connected()
	if err != nil {
		return result
	}
	for _, item := range client.Snapshot().Playlist.Items {
		key := s.precacheKeyFor(item)
		if key == "" {
			continue
		}
		s.precacheMu.Lock()
		if job := s.precacheJobs[key]; job != nil {
			result[item.ID] = job.status
		} else if s.precacheEntries[key] != nil {
			result[item.ID] = PrecacheStatus{State: "done"}
		}
		s.precacheMu.Unlock()
	}
	return result
}

// emitPrecache tells the page that precaching changed. Progress is reported
// about once a second; other changes at once.
func (s *Service) emitPrecache(progressOnly bool) {
	s.precacheMu.Lock()
	if progressOnly && time.Since(s.precacheEmitted) < time.Second {
		s.precacheMu.Unlock()
		return
	}
	s.precacheEmitted = time.Now()
	s.precacheMu.Unlock()
	s.sink(Event{Kind: "precache", Precache: true})
}

func (s *Service) setPrecacheStatus(job *precacheJob, status PrecacheStatus) {
	s.precacheMu.Lock()
	progressOnly := job.status.State == status.State
	job.status = status
	s.precacheMu.Unlock()
	s.emitPrecache(progressOnly)
}

// PrecacheItem starts saving a queue item to this device: a YouTube link in
// the quality chosen for it, or a file a friend shares.
func (s *Service) PrecacheItem(itemID string) error {
	s.loadPrecache()
	client, err := s.connected()
	if err != nil {
		return err
	}
	var item protocol.PlaylistItem
	found := false
	for _, candidate := range client.Snapshot().Playlist.Items {
		if candidate.ID == itemID {
			item, found = candidate, true
			break
		}
	}
	if !found {
		return errors.New("that queue item was removed")
	}
	key := s.precacheKeyFor(item)
	if key == "" {
		return errors.New("only YouTube links and files friends share can be precached")
	}
	if !youtube.IsURL(item.URL) {
		if s.localSource(item.Media.Fingerprint) != "" {
			return errors.New("this file is already on this device")
		}
		if _, ok := s.precacheOffer(client, item.Media.Fingerprint); !ok && !s.streamingFingerprint(item.Media.Fingerprint) {
			return errors.New("no friend is sharing this file right now; ask one to share it")
		}
	}
	s.mu.RLock()
	sessionCtx := s.sessionCtx
	s.mu.RUnlock()
	if sessionCtx == nil {
		return errors.New("not connected")
	}
	s.precacheMu.Lock()
	if previous := s.precacheJobs[key]; previous != nil && previous.status.State != "failed" || s.precacheEntries[key] != nil {
		s.precacheMu.Unlock()
		return nil
	}
	// A YouTube download needs no room, so it continues after leaving one;
	// a friend's file can only come through the room.
	parent := sessionCtx
	if youtube.IsURL(item.URL) {
		parent = s.root
	}
	ctx, cancel := context.WithCancel(parent)
	job := &precacheJob{key: key, cancel: cancel, status: PrecacheStatus{State: "running"}}
	s.precacheJobs[key] = job
	s.precacheMu.Unlock()
	s.emitPrecache(false)
	if youtube.IsURL(item.URL) {
		go s.runYouTubePrecache(ctx, job, item.URL, s.youtubeHeight(item.URL))
	} else {
		go s.runFilePrecache(ctx, job, *item.Media)
	}
	return nil
}

// CancelPrecache stops precaching a queue item and discards what was saved.
func (s *Service) CancelPrecache(itemID string) error {
	key, err := s.precacheKeyOfItem(itemID)
	if err != nil {
		return err
	}
	s.precacheMu.Lock()
	job := s.precacheJobs[key]
	failed := job != nil && job.status.State == "failed"
	if failed {
		delete(s.precacheJobs, key)
	}
	s.precacheMu.Unlock()
	if job == nil {
		return errors.New("this item is not being precached")
	}
	job.cancel()
	if failed {
		s.emitPrecache(false)
	}
	return nil
}

// RemovePrecache deletes a queue item's precached copy.
func (s *Service) RemovePrecache(itemID string) error {
	key, err := s.precacheKeyOfItem(itemID)
	if err != nil {
		return err
	}
	s.precacheMu.Lock()
	entry := s.precacheEntries[key]
	delete(s.precacheEntries, key)
	dir := s.precacheDir
	s.precacheMu.Unlock()
	if entry == nil {
		return errors.New("this item has no precached copy")
	}
	if entry.Kind == "file" {
		s.forgetPrecachedSource(entry.Fingerprint, filepath.Join(dir, entry.File))
	}
	_ = os.Remove(filepath.Join(dir, precacheEntryName(key)))
	removePrecacheFiles(dir, *entry)
	s.emitPrecache(false)
	return nil
}

func removePrecacheFiles(dir string, entry precacheEntry) {
	for _, name := range entry.files() {
		path := filepath.Join(dir, name)
		_ = os.Remove(path)
		if parent := filepath.Dir(path); parent != dir {
			_ = os.Remove(parent) // only if empty
		}
	}
}

func (s *Service) precacheKeyOfItem(itemID string) (string, error) {
	s.loadPrecache()
	client, err := s.connected()
	if err != nil {
		return "", err
	}
	for _, item := range client.Snapshot().Playlist.Items {
		if item.ID == itemID {
			if key := s.precacheKeyFor(item); key != "" {
				return key, nil
			}
			break
		}
	}
	return "", errors.New("that queue item cannot be precached")
}

// forgetPrecachedSource drops the local copy of fingerprint if it is path.
func (s *Service) forgetPrecachedSource(fingerprint, path string) {
	s.mu.Lock()
	if known, ok := s.sources[fingerprint]; ok && known.path == path {
		delete(s.sources, fingerprint)
	}
	s.mu.Unlock()
}

// finishPrecache ends job: with entry it is kept, with err it failed, and
// with neither it was cancelled and leaves nothing behind.
func (s *Service) finishPrecache(job *precacheJob, entry *precacheEntry, err error) {
	s.precacheMu.Lock()
	dir := s.precacheDir
	s.precacheMu.Unlock()
	if entry != nil {
		entry.Key = job.key
	}
	// A finished file is a local copy before anyone can see it is done.
	if entry != nil && entry.Kind == "file" {
		s.rememberSource(entry.Fingerprint, filepath.Join(dir, entry.File))
	}
	s.precacheMu.Lock()
	if s.precacheJobs[job.key] == job {
		if entry != nil {
			delete(s.precacheJobs, job.key)
			s.precacheEntries[job.key] = entry
		} else if err != nil {
			job.status = PrecacheStatus{State: "failed", Error: err.Error()}
		} else {
			delete(s.precacheJobs, job.key)
		}
	}
	s.precacheMu.Unlock()
	job.cancel()
	switch {
	case entry != nil:
		s.savePrecacheEntry(dir, *entry)
		s.log("precache: saved %s", job.key)
	case err != nil:
		s.log("precache: %s failed: %v", job.key, err)
		s.sink(Event{Kind: "error", Error: &protocol.Error{Code: "precache", Message: "Precaching failed: " + err.Error()}})
		// A failed job is shown until it is retried or dismissed; it is
		// forgotten after a while so the item can be precached again.
		time.AfterFunc(time.Minute, func() {
			s.precacheMu.Lock()
			if s.precacheJobs[job.key] == job {
				delete(s.precacheJobs, job.key)
			}
			s.precacheMu.Unlock()
			s.emitPrecache(false)
		})
	}
	s.emitPrecache(false)
}

func (s *Service) runYouTubePrecache(ctx context.Context, job *precacheJob, source string, height int) {
	downloader, ok := s.youtube.(youtubeDownloader)
	if !ok {
		s.finishPrecache(job, nil, errors.New("YouTube links cannot be downloaded here"))
		return
	}
	s.precacheMu.Lock()
	dir := s.precacheDir
	s.precacheMu.Unlock()
	base := precacheBase(job.key)
	download, err := downloader.Download(ctx, source, height, dir, base, func(done, total int64) {
		if total > 0 {
			s.setPrecacheStatus(job, PrecacheStatus{State: "running", Progress: min(float64(done)/float64(total), 1)})
		}
	})
	if ctx.Err() != nil {
		removeMatching(dir, base+".*")
		s.finishPrecache(job, nil, nil)
		return
	}
	if err != nil {
		removeMatching(dir, base+".*")
		s.finishPrecache(job, nil, err)
		return
	}
	info := download.Info
	entry := &precacheEntry{
		Kind: "youtube", URL: source, Height: height, Info: &info, Created: time.Now(),
		Video: relativeTo(dir, download.Video), Audio: relativeTo(dir, download.Audio), Combined: relativeTo(dir, download.Combined),
	}
	s.finishPrecache(job, entry, nil)
}

func relativeTo(dir, path string) string {
	if path == "" {
		return ""
	}
	if relative, err := filepath.Rel(dir, path); err == nil {
		return relative
	}
	return path
}

func removeMatching(dir, pattern string) {
	matches, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

// precachedYouTube returns the precached copy of source in height.
func (s *Service) precachedYouTube(source string, height int) (precacheEntry, string, bool) {
	s.loadPrecache()
	s.precacheMu.Lock()
	defer s.precacheMu.Unlock()
	entry := s.precacheEntries[youtubePrecacheKey(source, height)]
	if entry == nil || !precacheFilesExist(s.precacheDir, *entry) {
		return precacheEntry{}, "", false
	}
	return *entry, s.precacheDir, true
}

// openPrecachedYouTube opens source from its precached copy, if it has one
// that mediaPlayer can play. It reports whether it did.
func (s *Service) openPrecachedYouTube(ctx context.Context, mediaPlayer player.Player, source string, height int) (youtube.Info, bool) {
	entry, dir, ok := s.precachedYouTube(source, height)
	if !ok {
		return youtube.Info{}, false
	}
	path := func(name string) string {
		if name == "" {
			return ""
		}
		return filepath.Join(dir, name)
	}
	info := youtube.Info{}
	if entry.Info != nil {
		info = *entry.Info
	}
	var err error
	if resolvedPlayer, isResolved := mediaPlayer.(player.ResolvedStreamPlayer); isResolved {
		err = resolvedPlayer.OpenResolved(ctx, player.ResolvedStream{
			VideoURL: path(entry.Video), AudioURL: path(entry.Audio), CombinedURL: path(entry.Combined), Title: info.Title,
		})
	} else if entry.Combined != "" {
		err = mediaPlayer.Open(ctx, path(entry.Combined))
	} else {
		return youtube.Info{}, false
	}
	if err != nil {
		s.log("precache: the precached copy of %s did not open: %v", source, err)
		return youtube.Info{}, false
	}
	s.log("precache: playing %s from its precached copy", source)
	return info, true
}

// streamingFingerprint reports whether this participant's stream receives
// fingerprint.
func (s *Service) streamingFingerprint(fingerprint string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stream != nil && s.stream.media.Fingerprint == fingerprint
}

// precacheOffer picks a friend's offer of fingerprint with room for a viewer.
func (s *Service) precacheOffer(client *faroclient.Client, fingerprint string) (protocol.MediaStreamOffer, bool) {
	snapshot := client.Snapshot()
	for _, offer := range snapshot.StreamOffers {
		if offer.ProviderID != snapshot.SelfID && offer.Media.Fingerprint == fingerprint && offer.ViewerCount < offer.MaxViewers && offer.Media.SizeBytes > 0 {
			return offer, true
		}
	}
	return protocol.MediaStreamOffer{}, false
}

// runFilePrecache receives a friend's file in full. Each attempt reads it
// from where the last one stopped: through the stream already playing the
// file, if there is one, or else through a grant of its own, which is given
// up whenever a stream for playing the file needs it.
func (s *Service) runFilePrecache(ctx context.Context, job *precacheJob, media protocol.Media) {
	s.precacheMu.Lock()
	dir := s.precacheDir
	s.precacheMu.Unlock()
	base := precacheBase(job.key)
	partPath := filepath.Join(dir, base+".part")
	fail := func(err error) {
		if ctx.Err() != nil {
			_ = os.Remove(partPath)
			s.finishPrecache(job, nil, nil)
			return
		}
		s.finishPrecache(job, nil, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fail(err)
		return
	}
	file, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fail(err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		fail(err)
		return
	}
	offset := min(info.Size(), media.SizeBytes)
	failures := 0
	var lastErr error
	for offset < media.SizeBytes {
		if ctx.Err() != nil {
			fail(ctx.Err())
			return
		}
		if failures >= precacheMaxFailures {
			fail(lastErr)
			return
		}
		received, err := s.precacheAttempt(ctx, job, media, file, offset)
		offset += received
		if offset >= media.SizeBytes {
			break
		}
		if received > 0 {
			failures = 0
		}
		if err != nil {
			delay := precacheRetryDelay
			switch {
			case errors.Is(err, errPrecacheWaiting):
				delay = precacheWaitInterval
			case errors.Is(err, context.Canceled) && ctx.Err() == nil:
				// The grant was given to a stream for playing the file, or
				// ended: carry on at once, through that stream or a new grant.
				delay = 100 * time.Millisecond
				if received == 0 {
					failures++
					lastErr = errors.New("the friend stopped sharing the file")
				}
			default:
				failures++
				lastErr = err
				s.log("precache: %s: %v", mediaLabel(media), err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(delay):
			}
		}
	}
	if err := file.Sync(); err != nil {
		fail(err)
		return
	}
	file.Close()
	name := filepath.Join(base, precacheFileName(media.Title))
	final := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		fail(err)
		return
	}
	if err := os.Rename(partPath, final); err != nil {
		fail(err)
		return
	}
	identity, err := mediaid.Inspect(final, "", 0)
	if err != nil || identity.Media.Fingerprint != media.Fingerprint {
		removePrecacheFiles(dir, precacheEntry{File: name})
		fail(errors.New("the received file does not match the shared one"))
		return
	}
	s.finishPrecache(job, &precacheEntry{Kind: "file", Fingerprint: media.Fingerprint, File: name, Created: time.Now()}, nil)
}

// precacheFileName keeps the shared file's own name, so players show it.
func precacheFileName(title string) string {
	name := strings.TrimSpace(filepath.Base(strings.ReplaceAll(title, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "media"
	}
	return name
}

// errPrecacheWaiting ends an attempt that could not start yet and is not a
// failure: the file is being streamed for playing and not yet readable, or
// no friend shares it at the moment.
var errPrecacheWaiting = errors.New("waiting")

// precacheAttempt receives media from offset into file and returns how many
// bytes it saved.
func (s *Service) precacheAttempt(ctx context.Context, job *precacheJob, media protocol.Media, file *os.File, offset int64) (int64, error) {
	client, err := s.connected()
	if err != nil {
		return 0, err
	}
	// A stream already playing the file serves it to the precache too.
	s.mu.RLock()
	var playing *mediastream.Gateway
	streaming := s.stream != nil && s.stream.media.Fingerprint == media.Fingerprint
	if streaming && (s.stream.phase == streamActive || s.stream.phase == streamResuming) {
		playing = s.stream.gateway
	}
	s.mu.RUnlock()
	if streaming {
		if playing == nil {
			s.setPrecacheStatus(job, PrecacheStatus{State: "waiting", Progress: float64(offset) / float64(media.SizeBytes)})
			return 0, errPrecacheWaiting
		}
		s.setPrecacheStatus(job, PrecacheStatus{State: "running", Progress: float64(offset) / float64(media.SizeBytes)})
		return s.precacheFrom(ctx, playing.URL(), job, media, file, offset)
	}
	offer, ok := s.precacheOffer(client, media.Fingerprint)
	if !ok {
		s.setPrecacheStatus(job, PrecacheStatus{State: "waiting", Progress: float64(offset) / float64(media.SizeBytes)})
		return 0, errPrecacheWaiting
	}
	s.setPrecacheStatus(job, PrecacheStatus{State: "running", Progress: float64(offset) / float64(media.SizeBytes)})
	s.mu.RLock()
	factory := s.streamFactory
	s.mu.RUnlock()
	viewer, err := mediastream.PrepareViewer(factory)
	if err != nil {
		return 0, err
	}
	attemptCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	grants := make(chan protocol.MediaStreamGranted, 1)
	s.precacheMu.Lock()
	job.offerID, job.requestID, job.grants, job.attemptCancel = offer.ID, "", grants, cancel
	s.precacheMu.Unlock()
	defer func() {
		s.precacheMu.Lock()
		requestID := ""
		if job.grants == grants {
			requestID = job.requestID
			disarmPrecacheAttemptLocked(job)
		}
		s.precacheMu.Unlock()
		if requestID != "" {
			_ = client.RevokeStream(protocol.MediaStreamRevoke{RequestID: requestID, Reason: "viewer finished precaching"})
		}
	}()
	// A stream for playing the file may have started since it was looked
	// for; its yield found nothing to give up, so this attempt gives way.
	if s.streamingFingerprint(media.Fingerprint) {
		viewer.Close()
		return 0, errPrecacheWaiting
	}
	accepted, err := client.RequestStream(protocol.MediaStreamRequest{OfferID: offer.ID, ClientPublicKey: viewer.PublicKey()})
	if err != nil {
		viewer.Close()
		return 0, err
	}
	s.precacheMu.Lock()
	if job.requestID == "" {
		job.requestID = accepted.RequestID
	}
	s.precacheMu.Unlock()
	var grant protocol.MediaStreamGranted
	select {
	case grant = <-grants:
	case <-attemptCtx.Done():
		viewer.Close()
		return 0, attemptCtx.Err()
	case <-time.After(precacheGrantTimeout):
		viewer.Close()
		return 0, errors.New("the friend sharing the file did not answer")
	}
	gateway, err := viewer.StartGateway(attemptCtx, grant, media, mediastream.GatewayOptions{
		Cache:             mediastream.CacheOptions{MemoryOnly: true},
		OnUpstreamRefused: func(error) { cancel() },
		Logf:              func(format string, args ...any) { s.log("precache: "+format, args...) },
	})
	if err != nil {
		return 0, err
	}
	defer gateway.Close()
	return s.precacheFrom(attemptCtx, gateway.URL(), job, media, file, offset)
}

// precacheFrom reads media from offset through a stream gateway into file.
func (s *Service) precacheFrom(ctx context.Context, address string, job *precacheJob, media protocol.Media, file *os.File, offset int64) (int64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusPartialContent && !(response.StatusCode == http.StatusOK && offset == 0) {
		return 0, fmt.Errorf("the stream answered %s", response.Status)
	}
	writer := io.NewOffsetWriter(file, offset)
	buffer := make([]byte, 256*1024)
	var received int64
	for {
		count, readErr := response.Body.Read(buffer)
		if count > 0 {
			if _, err := writer.Write(buffer[:count]); err != nil {
				return received, err
			}
			received += int64(count)
			s.setPrecacheStatus(job, PrecacheStatus{State: "running", Progress: float64(offset+received) / float64(media.SizeBytes)})
		}
		if readErr == io.EOF {
			if offset+received < media.SizeBytes {
				return received, errors.New("the stream ended early")
			}
			return received, nil
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return received, ctx.Err()
			}
			return received, readErr
		}
	}
}

// routePrecacheGrant hands a grant to the precache that requested it and
// reports whether one did.
func (s *Service) routePrecacheGrant(grant protocol.MediaStreamGranted) bool {
	s.precacheMu.Lock()
	defer s.precacheMu.Unlock()
	for _, job := range s.precacheJobs {
		if job.grants == nil || job.offerID != grant.OfferID || job.requestID != "" && job.requestID != grant.RequestID {
			continue
		}
		job.requestID = grant.RequestID
		select {
		case job.grants <- grant:
		default:
		}
		return true
	}
	return false
}

// disarmPrecacheAttemptLocked stops job's attempt from claiming grants.
func disarmPrecacheAttemptLocked(job *precacheJob) {
	job.offerID, job.requestID, job.grants, job.attemptCancel = "", "", nil, nil
}

// routePrecacheRevoked ends the attempt of a precache whose grant ended.
func (s *Service) routePrecacheRevoked(revoked protocol.MediaStreamRevoked) bool {
	s.precacheMu.Lock()
	defer s.precacheMu.Unlock()
	for _, job := range s.precacheJobs {
		if job.requestID != "" && job.requestID == revoked.RequestID {
			job.requestID = ""
			if job.attemptCancel != nil {
				job.attemptCancel()
			}
			return true
		}
	}
	return false
}

// yieldPrecache gives up a precache's own grant for fingerprint, so a
// stream for playing the file can be granted: the room allows one per file.
// The precache continues through that stream once it plays.
func (s *Service) yieldPrecache(client *faroclient.Client, fingerprint string) {
	s.precacheMu.Lock()
	job := s.precacheJobs[filePrecacheKey(fingerprint)]
	requestID := ""
	if job != nil && job.attemptCancel != nil {
		requestID = job.requestID
		job.attemptCancel()
		// Disarmed at once, not when the attempt winds down: the stream's
		// own grant is for the same offer and must not be taken for this
		// precache's in the meantime.
		disarmPrecacheAttemptLocked(job)
	}
	s.precacheMu.Unlock()
	if requestID != "" {
		_ = client.RevokeStream(protocol.MediaStreamRevoke{RequestID: requestID, Reason: "viewer is streaming the file to play it"})
	}
}

// cancelPrecacheJobs stops every precache, when Faro quits.
func (s *Service) cancelPrecacheJobs() {
	s.precacheMu.Lock()
	jobs := make([]*precacheJob, 0, len(s.precacheJobs))
	for _, job := range s.precacheJobs {
		jobs = append(jobs, job)
	}
	s.precacheMu.Unlock()
	for _, job := range jobs {
		job.cancel()
	}
}
