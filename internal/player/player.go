package player

import (
	"context"
	"time"
)

type Capabilities struct {
	PositionResolution time.Duration
	PlaybackRate       bool
	URLs               bool
	// ResolvesYouTube is set for players that play YouTube page URLs
	// themselves, with their own quality, caption and dub choices. Faro then
	// opens the page URL instead of the streams it resolved, and resolves
	// only for metadata such as SponsorBlock segments.
	ResolvesYouTube bool
}

type Chapter struct {
	StartSeconds float64 `json:"time"`
	Title        string  `json:"title"`
}

type State struct {
	PositionSeconds float64
	Paused          bool
	Buffering       bool
	Rate            float64
	DurationSeconds float64
	Title           string
	Source          string
	Chapters        []Chapter
	ObservedAt      time.Time
}

type EventKind string

const (
	EventState EventKind = "state"
	// EventMedia reports a change of the loaded media: another source, its
	// duration or chapters becoming known, or nothing being loaded any more
	// (State.Source is empty once a file ended or failed).
	EventMedia EventKind = "media"
	// EventFailed reports that media which had loaded failed during
	// playback; Err explains why.
	EventFailed EventKind = "failed"
	EventClosed EventKind = "closed"
)

type Event struct {
	Kind  EventKind
	State State
	Err   error
}

// ResolvedStream is a set of already-extracted media URLs. Players that support
// separate tracks can load VideoURL and AudioURL without sacrificing quality.
type ResolvedStream struct {
	VideoURL    string
	AudioURL    string
	CombinedURL string
	// Title replaces the extracted URL (".../videoplayback?...") that
	// players would otherwise show as the media title.
	Title string
}

type ResolvedStreamPlayer interface {
	OpenResolved(context.Context, ResolvedStream) error
}

type Player interface {
	Capabilities() Capabilities
	State(context.Context) (State, error)
	SetPaused(context.Context, bool) error
	Seek(context.Context, float64) error
	SetRate(context.Context, float64) error
	Open(context.Context, string) error
	Events() <-chan Event
	Close() error
}

// CacheRangesPlayer can show which parts of the media are available locally,
// such as a file streaming from a friend, on its seek bar. Ranges are
// [start, end) fractions of the file; nil clears them.
type CacheRangesPlayer interface {
	ShowCachedRanges(context.Context, [][2]float64) error
}

// QueueEntry is one item of the room's queue as a player shows it.
type QueueEntry struct {
	Title string `json:"title"`
	// Channel names who published an online video, when known.
	Channel string `json:"channel,omitempty"`
	Current bool   `json:"current"`
}

// QueuePlayer can show the room's queue, such as in Faro Player's sidebar.
// nil hands the sidebar back to the player's own queue.
type QueuePlayer interface {
	ShowQueue(context.Context, []QueueEntry) error
}

// ChatLine is one chat message drawn over the video.
type ChatLine struct {
	Author string
	Text   string
}

// ChatOverlayPlayer can draw recent chat messages over the video. An empty
// list removes the overlay.
type ChatOverlayPlayer interface {
	ShowChat(context.Context, []ChatLine) error
}
