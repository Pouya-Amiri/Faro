package app

import (
	"context"
	"math"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/player"
)

// trackedPlayer is the player as Faro's own commands drive it. It speaks
// the room's timeline, mapped onto the player's media (see timeline), and
// records each command's expected echo, so the player reporting it back is
// recognized by value rather than ignoring all user input for a fixed
// interval after every drift check.
type trackedPlayer struct {
	player.Player
	service *Service
}

// tracked returns mediaPlayer as Faro's commands drive it.
func (s *Service) tracked(mediaPlayer player.Player) *trackedPlayer {
	if tracked, ok := mediaPlayer.(*trackedPlayer); ok {
		return tracked
	}
	return &trackedPlayer{Player: mediaPlayer, service: s}
}

func (p *trackedPlayer) State(ctx context.Context) (player.State, error) {
	state, err := p.Player.State(ctx)
	if err != nil {
		return state, err
	}
	return p.service.currentTimeline().roomState(state), nil
}

func (p *trackedPlayer) SetPaused(ctx context.Context, value bool) error {
	if state, err := p.Player.State(ctx); err == nil && state.Paused == value {
		return nil
	}
	p.service.mu.Lock()
	p.service.expectedPause = &value
	p.service.expectedUntil = time.Now().Add(2 * time.Second)
	p.service.mu.Unlock()
	return p.Player.SetPaused(ctx, value)
}

func (p *trackedPlayer) Seek(ctx context.Context, value float64) error {
	p.service.mu.Lock()
	p.service.expectedSeek = &value
	p.service.expectedUntil = time.Now().Add(2 * time.Second)
	mapping := p.service.timeline
	p.service.mu.Unlock()
	return p.Player.Seek(ctx, mapping.toLocal(value))
}

func (p *trackedPlayer) SetRate(ctx context.Context, value float64) error {
	if state, err := p.State(ctx); err == nil && math.Abs(state.Rate-value) < .001 {
		return nil
	}
	p.service.mu.Lock()
	p.service.expectedRate = &value
	p.service.expectedUntil = time.Now().Add(2 * time.Second)
	mapping := p.service.timeline
	p.service.mu.Unlock()
	return p.Player.SetRate(ctx, mapping.localRate(value))
}
