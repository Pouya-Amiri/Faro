package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Pouya-Amiri/Faro/internal/player"
	"github.com/Pouya-Amiri/Faro/internal/youtube"
)

// pagePlayer plays YouTube pages itself, like Faro Player.
type pagePlayer struct{ *lifecyclePlayer }

func (p pagePlayer) Capabilities() player.Capabilities {
	capabilities := p.lifecyclePlayer.Capabilities()
	capabilities.ResolvesYouTube = true
	return capabilities
}

type metadataResolver struct{ err error }

func (r metadataResolver) Inspect(context.Context, string) (youtube.Info, error) {
	return youtube.Info{}, errors.New("not used")
}

func (r metadataResolver) Resolve(context.Context, string, int) (youtube.Stream, error) {
	if r.err != nil {
		return youtube.Stream{}, r.err
	}
	return youtube.Stream{
		VideoURL: "https://cdn.example.test/video", AudioURL: "https://cdn.example.test/audio",
		Info: youtube.Info{Title: "Talk", Duration: 300, Segments: []youtube.Segment{{Start: 10, End: 20, Category: "sponsor"}}},
	}, nil
}

func TestPagePlayerOpensYouTubePagesAndKeepsFarosMetadata(t *testing.T) {
	s := New(context.Background(), nil)
	s.youtube = metadataResolver{}
	mediaPlayer := pagePlayer{newLifecyclePlayer()}
	const page = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

	info, _, err := s.openPlayerSource(context.Background(), mediaPlayer, page)
	if err != nil {
		t.Fatal(err)
	}
	if state, _ := mediaPlayer.State(context.Background()); state.Source != page {
		t.Fatalf("player opened %q, want the page %q", state.Source, page)
	}
	if info.Duration != 300 || len(info.Segments) != 1 {
		t.Fatalf("metadata = %+v, want duration and SponsorBlock segments", info)
	}
}

func TestPagePlayerStillPlaysWhenMetadataFails(t *testing.T) {
	s := New(context.Background(), nil)
	s.youtube = metadataResolver{err: errors.New("rate limited")}
	mediaPlayer := pagePlayer{newLifecyclePlayer()}
	const page = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

	info, _, err := s.openPlayerSource(context.Background(), mediaPlayer, page)
	if err != nil {
		t.Fatalf("playback failed because metadata did: %v", err)
	}
	if state, _ := mediaPlayer.State(context.Background()); state.Source != page {
		t.Fatalf("player opened %q, want %q", state.Source, page)
	}
	if info.Duration != 0 || info.Segments != nil {
		t.Fatalf("unexpected metadata %+v", info)
	}
}
