package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Pouya-Amiri/Faro/internal/app"
	"github.com/Pouya-Amiri/Faro/internal/buildinfo"
	"github.com/Pouya-Amiri/Faro/internal/diag"
	"github.com/Pouya-Amiri/Faro/internal/identity"
	"github.com/Pouya-Amiri/Faro/internal/legal"
	"github.com/Pouya-Amiri/Faro/internal/protocol"
	"github.com/Pouya-Amiri/Faro/internal/updater"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type Desktop struct {
	app        *application.App
	window     application.Window
	service    *app.Service
	revealOnce sync.Once

	backgroundMu sync.Mutex
	background   application.RGBA

	tray        *trayController
	launchMu    sync.Mutex
	launchPaths []string
	// launchInvite is a room invite Faro was opened with, until the page
	// takes it.
	launchInvite string

	updates           *updater.Manager
	pauseBeforeUpdate atomic.Bool
	diagnostics       *diag.Log
}

func NewDesktop(wailsApp *application.App, background application.RGBA) *Desktop {
	return &Desktop{app: wailsApp, background: background}
}

func (d *Desktop) setWindow(window application.Window) { d.window = window }

func (d *Desktop) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	d.service = app.New(ctx, func(event app.Event) {
		d.app.Event.Emit("faro:event", event)
	})
	// Diagnostics are best effort: Faro works the same without them.
	if log, err := diag.Open(diag.DefaultDir()); err == nil {
		d.diagnostics = log
		log.Printf("Faro %s started", buildinfo.EffectiveVersion())
		d.service.SetDiagnostics(log.Printf)
	}
	// Without an identity Faro still works; rooms just cannot ban it.
	if identity, err := identity.Load(); err == nil {
		d.service.SetIdentity(identity)
	} else {
		d.diagnostics.Printf("identity: %v", err)
	}
	// Rooms this device owns or hosted are remembered beside the identity.
	if root, err := os.UserConfigDir(); err == nil {
		d.service.SetStateDirectory(filepath.Join(root, "faro"))
	}
	d.restoreYouTubeAccount()
	d.startUpdates()
	return nil
}

func (d *Desktop) ServiceShutdown() error {
	if d.updates != nil {
		d.updates.Close()
	}
	if d.service != nil {
		d.service.Shutdown()
	}
	d.diagnostics.Close()
	return nil
}

func (d *Desktop) Version() string { return buildinfo.EffectiveVersion() }

func (d *Desktop) LegalInfo() legal.Information {
	return legal.Info(buildinfo.EffectiveVersion())
}

func (d *Desktop) DetectPlayer(player string) (string, error) { return app.DetectPlayer(player) }

func (d *Desktop) SupportedPlayers() []string { return app.SupportedPlayers() }

func (d *Desktop) DetectPlayers() []app.DetectedPlayer { return app.DetectPlayers() }

// ChangePlayer switches the room's player to another one, once it is found.
func (d *Desktop) ChangePlayer(player, executable string, args []string) error {
	if _, err := app.PlayerExecutable(player, executable); err != nil {
		return err
	}
	return d.service.ChangePlayer(player, executable, args)
}

func (d *Desktop) PlayerExecutable(player, executable string) (string, error) {
	return app.PlayerExecutable(player, executable)
}

// ChooseExecutable asks for the player's launcher. A macOS app bundle is
// accepted and replaced by the launcher inside it.
func (d *Desktop) ChooseExecutable(player string) (string, error) {
	options := &application.OpenFileDialogOptions{
		Title:  "Choose the player executable",
		Window: d.window,
	}
	switch runtime.GOOS {
	case "windows":
		options.Filters = []application.FileFilter{
			{DisplayName: "Programs", Pattern: "*.exe;*.com"},
			{DisplayName: "All files", Pattern: "*"},
		}
	case "darwin":
		options.Directory = "/Applications"
	default:
		options.Directory = "/usr/bin"
	}
	path, err := d.app.Dialog.OpenFileWithOptions(options).PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	return app.PlayerExecutable(player, path)
}

// Connect refuses to join without a usable player, so a room is never
// entered with nothing to play its media.
func (d *Desktop) Connect(request app.ConnectionRequest) error {
	executable, err := app.PlayerExecutable(request.Player, request.Executable)
	if err != nil {
		return err
	}
	request.Executable = executable
	request.ClientVersion = buildinfo.EffectiveVersion()
	return d.service.Connect(request)
}

func (d *Desktop) CancelConnect() { d.service.CancelConnect() }

func (d *Desktop) LeaveRoom() { d.service.LeaveRoom() }

func (d *Desktop) Snapshot() (protocol.Snapshot, error) { return d.service.Snapshot() }

func (d *Desktop) SendChat(message string) error { return d.service.SendChat(message) }

func (d *Desktop) SetRoomMode(mode protocol.RoomMode) error { return d.service.SetRoomMode(mode) }

func (d *Desktop) SetRole(participantID string, role protocol.Role) error {
	return d.service.SetRole(participantID, role)
}

func (d *Desktop) KickParticipant(participantID string) error {
	return d.service.KickParticipant(participantID)
}

func (d *Desktop) BansAvailable() bool { return d.service.BansAvailable() }

func (d *Desktop) BanParticipant(participantID string) error {
	return d.service.BanParticipant(participantID)
}

func (d *Desktop) LiftBan(banID string) error { return d.service.LiftBan(banID) }

func (d *Desktop) SetPaused(paused bool) error { return d.service.SetPaused(paused) }

func (d *Desktop) Seek(seconds float64) error { return d.service.Seek(seconds) }

func (d *Desktop) SetRate(rate float64) error { return d.service.SetRate(rate) }

func (d *Desktop) PlaybackRateRange() app.RateRange { return d.service.PlaybackRateRange() }

func (d *Desktop) StopOfferingStream() error { return d.service.StopOfferingStream() }

func (d *Desktop) StreamingAvailable() bool { return d.service.StreamingAvailable() }

func (d *Desktop) YouTubeInfo(source string) (youtube.Info, error) {
	return d.service.YouTubeInfo(source)
}

func (d *Desktop) YouTubeSupport() youtube.Support { return d.service.YouTubeSupport() }

func (d *Desktop) SetYouTubeQuality(source string, height int) error {
	return d.service.SetYouTubeQuality(source, height)
}

func (d *Desktop) ChangeYouTubeQuality(source string, height int) error {
	return d.service.ChangeYouTubeQuality(source, height)
}

func (d *Desktop) SetYouTubeMaxQuality(height int) error {
	return d.service.SetYouTubeMaxQuality(height)
}

// YouTubePlaying returns the quality of the YouTube link the player shows.
func (d *Desktop) YouTubePlaying() app.YouTubePlaying { return d.service.YouTubePlaying() }

// YtDlpVersion reports the installed yt-dlp and, with checkLatest, whether
// a newer release exists.
func (d *Desktop) YtDlpVersion(checkLatest bool) (youtube.YtDlpVersion, error) {
	return d.service.YtDlpVersion(checkLatest)
}

// YouTubeBrowsers lists the browser profiles on this device that a YouTube
// sign-in can be read from.
func (d *Desktop) YouTubeBrowsers() []youtube.DetectedBrowser { return youtube.DetectBrowsers() }

func (d *Desktop) SetSponsorBlockEnabled(enabled bool) {
	d.service.SetSponsorBlockEnabled(enabled)
}

func (d *Desktop) TimelineSegments() []app.TimelineSegment {
	return d.service.TimelineSegments()
}

func (d *Desktop) SetPlaylist(items []app.PlaylistInput, baseRevision *uint64) error {
	return d.service.SetPlaylist(items, baseRevision)
}

func (d *Desktop) RemovePlaylistItem(itemID string) error {
	return d.service.RemovePlaylistItem(itemID)
}

func (d *Desktop) MovePlaylistItem(itemID, targetID string) error {
	return d.service.MovePlaylistItem(itemID, targetID)
}

func (d *Desktop) AppendPlaylist(items []app.PlaylistInput, play bool) (int, error) {
	return d.service.AppendPlaylist(items, play)
}

// UndoPlaylist undoes this participant's last queue edit, unless someone
// changed the queue since.
func (d *Desktop) UndoPlaylist() error { return d.service.UndoPlaylist() }

// CanUndoPlaylist reports whether UndoPlaylist would undo an edit.
func (d *Desktop) CanUndoPlaylist() bool { return d.service.CanUndoPlaylist() }

func (d *Desktop) SetPlaylistWatched(itemID string, watched bool) error {
	return d.service.SetPlaylistWatched(itemID, watched)
}

func (d *Desktop) SelectPlaylist(index int, itemID string) error {
	return d.service.SelectPlaylist(index, itemID)
}

func (d *Desktop) SpinPlaylistWheel() error { return d.service.SpinPlaylistWheel() }

// ShufflePlaylist shuffles the queue, or with upcoming only the items after
// the selected one, as it was at revision.
func (d *Desktop) ShufflePlaylist(upcoming bool, revision uint64) error {
	return d.service.ShufflePlaylist(upcoming, revision)
}

func (d *Desktop) LocatePlaylistItem(itemID, source string) error {
	return d.service.LocatePlaylistItem(itemID, source)
}

// SetSubstitute plays a file that is not the queue item's own for this
// user, such as another release of the same film.
func (d *Desktop) SetSubstitute(itemID, source string) error {
	return d.service.SetSubstitute(itemID, source)
}

// RemoveSubstitute goes back to the queue item's own file.
func (d *Desktop) RemoveSubstitute(itemID string) error { return d.service.RemoveSubstitute(itemID) }

// SetSubstituteTiming lines a substitute's timeline up with its item's.
func (d *Desktop) SetSubstituteTiming(itemID string, timing app.SubstituteTiming) error {
	return d.service.SetSubstituteTiming(itemID, timing)
}

// Substitutes describes the substitutes in effect, by queue item ID.
func (d *Desktop) Substitutes() map[string]app.SubstituteInfo { return d.service.Substitutes() }

// PlayPlaylistItem selects a queue item and starts the room on it.
func (d *Desktop) PlayPlaylistItem(index int, itemID string) error {
	return d.service.PlayPlaylistItem(index, itemID)
}

// OpenPlayer opens the player on what the room shows, where it is.
func (d *Desktop) OpenPlayer() error { return d.service.OpenPlayer() }

// SetEndOfFile chooses what happens when the media plays to its end:
// "stop", "pause", "next", "replay" or "close".
func (d *Desktop) SetEndOfFile(action string) error {
	return d.service.SetEndOfFile(app.EndOfFile(action))
}

// PlayerOpen reports whether the media player is open.
func (d *Desktop) PlayerOpen() bool { return d.service.PlayerOpen() }

func (d *Desktop) OfferPlaylistStream(itemID string) error {
	return d.service.OfferPlaylistStream(itemID)
}

func (d *Desktop) PlaylistAvailability() map[string]bool { return d.service.PlaylistAvailability() }

func (d *Desktop) PrecacheItem(itemID string) error   { return d.service.PrecacheItem(itemID) }
func (d *Desktop) CancelPrecache(itemID string) error { return d.service.CancelPrecache(itemID) }
func (d *Desktop) RemovePrecache(itemID string) error { return d.service.RemovePrecache(itemID) }
func (d *Desktop) PrecacheStatuses() map[string]app.PrecacheStatus {
	return d.service.PrecacheStatuses()
}

func (d *Desktop) IndexMediaDirectory(directory string) (int, error) {
	return d.service.IndexMediaDirectory(directory)
}

func (d *Desktop) ParticipantInvite() (string, error) { return d.service.ParticipantInvite() }

func (d *Desktop) StartServer(request app.ServerRequest) (app.LocalServerStatus, error) {
	return d.service.StartServer(request)
}

func (d *Desktop) ServerStatus() app.LocalServerStatus { return d.service.ServerStatus() }

func (d *Desktop) StopServer() { d.service.StopServer() }

func (d *Desktop) ChooseMediaFile() (string, error) {
	return d.app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:   "Choose media",
		Window:  d.window,
		Filters: mediaFileFilters(),
	}).PromptForSingleSelection()
}

func (d *Desktop) ChooseMediaFiles() ([]string, error) {
	return d.app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:   "Choose media",
		Window:  d.window,
		Filters: mediaFileFilters(),
	}).PromptForMultipleSelection()
}

func (d *Desktop) ExpandMediaPaths(paths []string) ([]string, error) {
	return app.ExpandMediaPaths(paths, 500)
}

func (d *Desktop) ChooseMediaDirectory() (string, error) {
	return d.app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:                "Choose media directory",
		Window:               d.window,
		CanChooseDirectories: true,
		CanChooseFiles:       false,
	}).PromptForSingleSelection()
}

// LoadPlaylistFile reads a queue file the user chooses. It returns no
// items when the user cancels.
func (d *Desktop) LoadPlaylistFile() ([]app.PlaylistInput, error) {
	path, err := d.app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:  "Load Queue",
		Window: d.window,
		Filters: []application.FileFilter{
			{DisplayName: "Playlists", Pattern: "*.m3u;*.m3u8;*.txt"},
			{DisplayName: "All files", Pattern: "*"},
		},
	}).PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	return app.ReadPlaylistFile(path)
}

// SavePlaylistFile saves the queue to a file the user chooses and returns
// its path, or "" when the user cancels.
func (d *Desktop) SavePlaylistFile() (string, error) {
	data, err := d.service.PlaylistFile()
	if err != nil {
		return "", err
	}
	path, err := d.app.Dialog.SaveFileWithOptions(&application.SaveFileDialogOptions{
		Title:    "Save Queue",
		Window:   d.window,
		Filename: "faro-queue.m3u8",
		Filters: []application.FileFilter{
			{DisplayName: "M3U8 playlist", Pattern: "*.m3u8"},
		},
	}).PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func mediaFileFilters() []application.FileFilter {
	return []application.FileFilter{
		{DisplayName: "Media files", Pattern: "*" + strings.Join(app.MediaExtensions, ";*")},
		{DisplayName: "All files", Pattern: "*"},
	}
}

func (d *Desktop) SetAutoOfferEnabled(enabled bool) { d.service.SetAutoOfferEnabled(enabled) }

func (d *Desktop) SetChatOverlayEnabled(enabled bool) { d.service.SetChatOverlayEnabled(enabled) }

func (d *Desktop) SetStreamCacheLimit(limitBytes int64) { d.service.SetStreamCacheLimit(limitBytes) }
