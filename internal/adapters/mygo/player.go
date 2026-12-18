// Package mygoadapter wraps upstream github.com/egoist/mygo desktop runtime services
// (streaming audio playback, read-only microphone capture, OS secrets, and permissions)
// behind clean, narrow interfaces so Dive Makeup's core remains 100% Zero-MyGo.
package mygoadapter

import (
	"sync"
	"time"

	"github.com/egoist/mygo/audio"

	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media"
)

// Compile-time check ensuring StreamingPlayer directly satisfies pure-Go tutor.AudioSink (Codex P1-16).
var _ tutor.AudioSink = (*StreamingPlayer)(nil)

// StreamingPlayer coordinates a pure-Go epoch-fenced media.StreamingPCMDecoder with
// MyGo's streaming audio.Player using LatencyInteractive (~40ms mixer tail) and a
// race-free PrepareStop -> Stop -> SetPosition(0) interruption handshake.
type StreamingPlayer struct {
	mu                sync.Mutex
	dec               *media.StreamingPCMDecoder
	player            *audio.Player
	clock             *media.PlaybackClock
	ref               *media.PlaybackReference
	offEnd            func()
	finishedEpoch     uint64
	pendingFrameBytes int
	closed            bool
}

// NewStreamingPlayer creates an interactive-latency streaming PCM16LE player bound to initialEpoch (>0)
// with an integrated media.PlaybackClock audible time model.
func NewStreamingPlayer(sampleRate, channels int, maxDuration time.Duration, initialEpoch uint64) (*StreamingPlayer, error) {
	dec, err := media.NewStreamingPCMDecoder(sampleRate, channels, maxDuration, initialEpoch)
	if err != nil {
		return nil, err
	}
	// Interactive latency (~40ms) minimizes audible tail on barge-in/Stop compared to 250ms playback mode.
	audio.SetLatency(audio.LatencyInteractive)
	player := audio.NewPlayer(dec)
	player.SetPrimary(true)
	clk := media.NewPlaybackClock(initialEpoch, media.DefaultMixerLatency, media.DefaultEchoTailSuppression, time.Now)
	ref := media.NewPlaybackReference(time.Now)
	dec.SetPlaybackReference(ref)
	sp := &StreamingPlayer{
		dec:    dec,
		player: player,
		clock:  clk,
		ref:    ref,
	}
	sp.offEnd = player.OnEnd(func() {
		sp.mu.Lock()
		if !sp.closed {
			st := sp.dec.Stats()
			// Verify the player actually stopped and drained all buffered frames for finishedEpoch
			// so a delayed OnEnd from an older turn can never prematurely end a newer playing turn.
			if st.TurnEnded && st.Epoch == sp.finishedEpoch && st.BufferedFrames == 0 && !sp.player.Playing() {
				sp.clock.OnNaturalEnd(sp.finishedEpoch)
			}
		}
		sp.mu.Unlock()
	})
	return sp, nil
}

// BeginTurn prepares StreamingPlayer for a fresh consecutive speech reply within the same active
// epoch after an earlier FinishTurn so turn 2..N play seamlessly without ErrTurnEnded (Codex P1-05).
func (p *StreamingPlayer) BeginTurn(epoch uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return media.ErrDecoderClosed
	}
	st := p.dec.Stats()
	if st.Epoch == epoch && !st.TurnEnded && st.BufferedFrames == 0 && !p.player.Playing() {
		return nil
	}
	if err := p.dec.BeginTurn(epoch, true); err != nil {
		return err
	}
	p.pendingFrameBytes = 0
	p.player.Stop()
	return nil
}

// PushPCM16 appends signed 16-bit little-endian PCM bytes for epoch and starts playback if paused.
func (p *StreamingPlayer) PushPCM16(epoch uint64, pcm16 []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return media.ErrDecoderClosed
	}
	if err := p.dec.PushPCM16(epoch, pcm16); err != nil {
		return err
	}
	if len(pcm16) > 0 {
		frameSize := 2 * p.dec.Channels()
		totalBytes := p.pendingFrameBytes + len(pcm16)
		frames := totalBytes / frameSize
		p.pendingFrameBytes = totalBytes % frameSize
		if frames > 0 {
			p.clock.OnAudioQueued(epoch, frames, p.dec.SampleRate())
		}
		if !p.player.Playing() {
			p.player.Play()
		}
	}
	return nil
}

// FinishTurn marks natural end-of-utterance for epoch so OnEnd triggers once buffered PCM drains.
func (p *StreamingPlayer) FinishTurn(epoch uint64) {
	p.mu.Lock()
	if !p.closed && epoch != 0 && epoch == p.dec.Epoch() {
		p.finishedEpoch = epoch
		p.dec.FinishTurn(epoch)
	}
	p.mu.Unlock()
}

// Interrupt executes the exact verified MyGo barge-in/Stop handshake:
//  1. Read heard mixer Position() and update PlaybackClock BEFORE resetting player state;
//  2. PrepareStop(newEpoch) clears prior-epoch PCM, advances epoch, unblocks any in-flight Read(),
//     and gates new Read() calls until SetPosition(0) completes;
//  3. player.Stop() mutes the mixer immediately (5ms clickless ramp), wipes MyGo's ~1s read-ahead
//     ring, bumps MyGo's seek generation, and schedules SetPosition(0).
func (p *StreamingPlayer) Interrupt(newEpoch uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return media.ErrDecoderClosed
	}
	pos := p.player.Position()
	if err := p.dec.PrepareStop(newEpoch); err != nil {
		return err
	}
	p.pendingFrameBytes = 0
	p.clock.OnStop(newEpoch, pos)
	p.player.Stop()
	return nil
}

// Clock returns the audible output timeline shared with EchoGate and StopCoordinator.
func (p *StreamingPlayer) Clock() *media.PlaybackClock {
	return p.clock
}

// PlaybackReference returns the decoder-read-driven 16kHz playback reference shared with EchoGate.
func (p *StreamingPlayer) PlaybackReference() *media.PlaybackReference {
	return p.ref
}

// PlayedDuration implements tutor.AudioSink, reporting the live heard playback duration prior to Interrupt().
func (p *StreamingPlayer) PlayedDuration() time.Duration {
	return p.Position()
}

// LastPlayedBeforeStop returns the heard duration captured prior to the latest Interrupt().
func (p *StreamingPlayer) LastPlayedBeforeStop() time.Duration {
	return p.clock.LastPlayedBeforeStop()
}

// PlayChime synthesizes and plays a short original UI audio cue on an independent voice
// while folding its duration into PlaybackClock's echo-suppression window.
func (p *StreamingPlayer) PlayChime(kind media.ChimeKind) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return media.ErrDecoderClosed
	}
	rate := p.dec.SampleRate()
	p.mu.Unlock()

	samples, dur, err := media.SynthesizeChimeFloat32(kind, rate)
	if err != nil {
		return err
	}
	p.clock.OnChimePlayed(dur)
	if p.ref != nil {
		p.ref.FeedChimeFloat32(samples, rate, time.Now())
	}
	audio.NewSound(rate, 1, samples).Play()
	return nil
}

// Playing reports whether the underlying MyGo player is currently active.
func (p *StreamingPlayer) Playing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	return p.player.Playing()
}

// Position reports the heard playback position tracked by MyGo's mixer.
func (p *StreamingPlayer) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0
	}
	return p.player.Position()
}

// Stats returns non-PII buffer and epoch metrics from the underlying decoder.
func (p *StreamingPlayer) Stats() media.DecoderStats {
	return p.dec.Stats()
}

// OnEnd registers a callback fired when a turn finishes naturally after FinishTurn.
func (p *StreamingPlayer) OnEnd(fn func()) func() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return func() {}
	}
	return p.player.OnEnd(fn)
}

// Err reports any non-EOF decoder error observed by the MyGo stream.
func (p *StreamingPlayer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	return p.player.Err()
}

// OutputRate returns the active OS audio output sample rate (or 0 when closed).
func OutputRate() int {
	return audio.OutputRate()
}

// OutputErr returns the last OS audio output initialization error (nil when real hardware opened).
func OutputErr() error {
	return audio.Err()
}

// Close permanently shuts down the decoder FIRST (unblocking any waiting decode goroutine)
// and then closes the MyGo player so zero background goroutines leak.
func (p *StreamingPlayer) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	if p.offEnd != nil {
		p.offEnd()
	}
	_ = p.dec.Close()
	if p.ref != nil {
		p.ref.Clear()
	}
	p.player.Close()
	p.mu.Unlock()
	return nil
}
