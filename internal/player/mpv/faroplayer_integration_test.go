package mpv

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Pouya-Amiri/Faro/internal/player"
)

// Run with FARO_PLAYER_INTEGRATION=1 go test ./internal/player/mpv -run FaroPlayerIntegration
// (FARO_PLAYER=/path/to/faro-player picks the executable). It is opt-in
// because it launches the locally installed Faro Player.
func TestFaroPlayerIntegrationDrivesPlayback(t *testing.T) {
	if os.Getenv("FARO_PLAYER_INTEGRATION") != "1" {
		t.Skip("set FARO_PLAYER_INTEGRATION=1 to launch Faro Player")
	}
	media := filepath.Join(t.TempDir(), "Faro smoke test.wav")
	if err := writeTone(media, 6*time.Second); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	instance, err := Start(ctx, Config{Profile: ProfileFaroPlayer, Executable: os.Getenv("FARO_PLAYER")}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()

	if !instance.Capabilities().ResolvesYouTube {
		t.Fatal("Faro Player should resolve YouTube itself")
	}
	if err := instance.Open(ctx, media); err != nil {
		t.Fatal(err)
	}
	state := waitForState(t, instance, func(s player.State) bool { return s.DurationSeconds > 5 })
	if state.Source != media || state.Title == "" {
		t.Fatalf("unexpected state after open: %+v", state)
	}

	if err := instance.SetPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	waitForState(t, instance, func(s player.State) bool { return s.Paused })
	if err := instance.Seek(ctx, 2.5); err != nil {
		t.Fatal(err)
	}
	state = waitForState(t, instance, func(s player.State) bool { return math.Abs(s.PositionSeconds-2.5) < 0.2 })
	if !state.Paused {
		t.Fatal("seeking resumed playback")
	}
	// Faro nudges the rate to correct drift.
	if err := instance.SetRate(ctx, 1.03); err != nil {
		t.Fatal(err)
	}
	waitForState(t, instance, func(s player.State) bool { return math.Abs(s.Rate-1.03) < 1e-6 })
	if err := instance.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	waitForState(t, instance, func(s player.State) bool { return !s.Paused && s.PositionSeconds > 2.8 })

	if err := instance.ShowChat(ctx, []player.ChatLine{{Author: "Alice", Text: "hello"}}); err != nil {
		t.Fatal(err)
	}
	if err := instance.ShowCachedRanges(ctx, [][2]float64{{0, 0.5}}); err != nil {
		t.Fatal(err)
	}

	// Playing to the end leaves the player idle, which advances Faro's playlist.
	waitForState(t, instance, func(s player.State) bool { return s.Source == "" })

	if err := instance.Close(); err != nil {
		t.Log(err)
	}
	select {
	case <-instance.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("player did not close")
	}
}

func waitForState(t *testing.T, instance *MPV, done func(player.State) bool) player.State {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		state, err := instance.State(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if done(state) {
			return state
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out; last state %+v", state)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// writeTone writes a mono 16-bit WAV with a quiet 440 Hz tone.
func writeTone(path string, length time.Duration) error {
	const rate = 44100
	samples := int(length.Seconds() * rate)
	data := make([]byte, 44+2*samples)
	copy(data[0:], "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(36+2*samples))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*2)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(2*samples))
	for i := range samples {
		value := int16(500 * math.Sin(2*math.Pi*440*float64(i)/rate))
		binary.LittleEndian.PutUint16(data[44+2*i:], uint16(value))
	}
	return os.WriteFile(path, data, 0o600)
}
