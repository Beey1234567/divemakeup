// Package media provides pure-Go, zero-CGO, zero-MyGo streaming audio buffers and
// signal-level utilities for real-time voice playback and interruption control.
package media

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync"
	"time"
)

const (
	// DefaultPlaybackSampleRate matches Qwen3.8-Omni-Flash-Realtime and Gemini 4 Live
	// downstream PCM16 mono audio output (24 kHz).
	DefaultPlaybackSampleRate = 24000

	// DefaultPlaybackChannels is mono (1 channel) for real-time voice output.
	DefaultPlaybackChannels = 1

	// DefaultRingDuration bounds buffered downstream audio to 10 seconds to prevent
	// unbounded memory growth under runaway streams.
	DefaultRingDuration = 10 * time.Second
)

var (
	// ErrInvalidAudioConfig reports invalid sample rate, channel count, or buffer capacity.
	ErrInvalidAudioConfig = errors.New("media: invalid audio decoder configuration")

	// ErrStaleEpoch reports a push attempt targeting epoch 0 or a superseded epoch.
	ErrStaleEpoch = errors.New("media: stale or zero audio epoch")

	// ErrEpochNotAdvancing reports a reset attempting to keep or rewind the active epoch.
	ErrEpochNotAdvancing = errors.New("media: reset epoch must be strictly greater than current epoch")

	// ErrBufferFull reports that bounded ring capacity would be exceeded by incoming PCM.
	ErrBufferFull = errors.New("media: streaming PCM ring buffer full")

	// ErrDecoderClosed reports an operation attempted on a closed streaming decoder.
	ErrDecoderClosed = errors.New("media: streaming PCM decoder closed")

	// ErrTurnEnded reports a push attempted after FinishTurn terminated the current epoch.
	ErrTurnEnded = errors.New("media: audio turn already ended for epoch; advance epoch for next turn")

	// ErrSeekUnsupported reports a non-zero seek on a live streaming PCM ring.
	ErrSeekUnsupported = errors.New("media: streaming PCM decoder only supports SetPosition(0)")
)

// DecoderStats summarizes lock-protected streaming decoder health without exposing raw PCM.
type DecoderStats struct {
	Epoch          uint64
	SampleRate     int
	Channels       int
	BufferedFrames int
	CapacityFrames int
	ReadFrames     int64
	ResetCount     uint64
	TurnEnded      bool
	AwaitingSeek   bool
	Closed         bool
}

// StreamingPCMDecoder is a bounded, epoch-fenced, cancelable streaming PCM16LE -> float32
// decoder structurally compatible with github.com/egoist/mygo/audio.Decoder and io.Closer
// while keeping internal/media 100% Zero-MyGo and pure-core.
//
// Safe Stop/Barge-In Handshake with MyGo audio.Player:
//  1. Call dec.PrepareStop(newEpoch) to drop old-epoch PCM, advance epoch, wake any blocked
//     Read() immediately, and gate subsequent Read() calls until SetPosition(0) runs.
//  2. Call player.Stop() to mute the mixer, clear MyGo's ~1s read-ahead ring, increment
//     MyGo's internal seek generation, and schedule dec.SetPosition(0).
//  3. Push newEpoch audio via dec.PushPCM16(newEpoch, pcm) and call player.Play().
//     MyGo executes SetPosition(0) (clearing the gate while preserving buffered newEpoch
//     samples) and plays from frame 0 with zero stale bleed and zero lost leading frames.
//
// Safe Shutdown Handshake:
//  1. Call dec.Close() FIRST to unblock any goroutine waiting inside Read().
//  2. Call player.Close() so MyGo's background decode goroutine exits immediately.
type StreamingPCMDecoder struct {
	sampleRate int
	channels   int
	capSamples int

	mu           sync.Mutex
	cond         *sync.Cond
	ring         []float32 // interleaved float32 samples in [-1, 1]
	r            int       // next read index in ring
	n            int       // number of buffered samples in ring
	carryByte    byte      // trailing odd byte from split PCM16 chunk
	hasCarry     bool
	epoch        uint64
	readFrames   int64
	resetCount   uint64
	turnEOF      bool
	awaitingSeek bool
	closed       bool
	playbackRef  *PlaybackReference
}

// NewStreamingPCMDecoder creates a bounded streaming PCM16LE decoder pinned to initialEpoch (>0).
func NewStreamingPCMDecoder(sampleRate, channels int, maxDuration time.Duration, initialEpoch uint64) (*StreamingPCMDecoder, error) {
	if sampleRate < 8000 || sampleRate > 192000 {
		return nil, ErrInvalidAudioConfig
	}
	if channels != 1 && channels != 2 {
		return nil, ErrInvalidAudioConfig
	}
	if maxDuration <= 0 {
		maxDuration = DefaultRingDuration
	}
	if initialEpoch == 0 {
		return nil, ErrStaleEpoch
	}
	capFrames := int(int64(sampleRate) * int64(maxDuration) / int64(time.Second))
	if capFrames < 256 {
		capFrames = 256
	}
	capSamples := capFrames * channels
	d := &StreamingPCMDecoder{
		sampleRate: sampleRate,
		channels:   channels,
		capSamples: capSamples,
		ring:       make([]float32, capSamples),
		epoch:      initialEpoch,
	}
	d.cond = sync.NewCond(&d.mu)
	return d, nil
}

// SetPlaybackReference attaches an optional PlaybackReference fed directly from Read() output
// so experimental echo pre-filtering tracks audio actually pulled by the mixer (Codex P1-1).
func (d *StreamingPCMDecoder) SetPlaybackReference(ref *PlaybackReference) {
	d.mu.Lock()
	d.playbackRef = ref
	d.mu.Unlock()
}

// SampleRate implements audio.Decoder.
func (d *StreamingPCMDecoder) SampleRate() int { return d.sampleRate }

// Channels implements audio.Decoder.
func (d *StreamingPCMDecoder) Channels() int { return d.channels }

// Len implements audio.Decoder; live streams have unknown total length (-1).
func (d *StreamingPCMDecoder) Len() int64 { return -1 }

// Epoch returns the active monotonic playback epoch.
func (d *StreamingPCMDecoder) Epoch() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.epoch
}

// Stats returns a point-in-time snapshot of non-PII buffer and epoch metrics.
func (d *StreamingPCMDecoder) Stats() DecoderStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return DecoderStats{
		Epoch:          d.epoch,
		SampleRate:     d.sampleRate,
		Channels:       d.channels,
		BufferedFrames: d.n / d.channels,
		CapacityFrames: d.capSamples / d.channels,
		ReadFrames:     d.readFrames,
		ResetCount:     d.resetCount,
		TurnEnded:      d.turnEOF,
		AwaitingSeek:   d.awaitingSeek,
		Closed:         d.closed,
	}
}

// PlayedDuration returns the audio duration delivered to the consumer in the current epoch.
func (d *StreamingPCMDecoder) PlayedDuration() time.Duration {
	d.mu.Lock()
	frames := d.readFrames
	d.mu.Unlock()
	return time.Duration(frames * int64(time.Second) / int64(d.sampleRate))
}

// PushPCM16 appends signed 16-bit little-endian interleaved PCM bytes for the active epoch.
// Odd-length chunks preserve their trailing byte across chunk boundaries within the same epoch.
func (d *StreamingPCMDecoder) PushPCM16(epoch uint64, pcm16 []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.closed {
		return ErrDecoderClosed
	}
	if epoch == 0 || epoch != d.epoch {
		return ErrStaleEpoch
	}
	if d.turnEOF {
		return ErrTurnEnded
	}
	if len(pcm16) == 0 {
		return nil
	}

	totalBytes := len(pcm16)
	if d.hasCarry {
		totalBytes++
	}
	newSamples := totalBytes / 2
	if newSamples > 0 && d.n+newSamples > d.capSamples {
		return ErrBufferFull
	}

	idx := 0
	if d.hasCarry {
		lo := d.carryByte
		hi := pcm16[0]
		d.hasCarry = false
		d.pushSampleLocked(pcm16ToFloat32(lo, hi))
		idx = 1
	}

	for idx+1 < len(pcm16) {
		d.pushSampleLocked(pcm16ToFloat32(pcm16[idx], pcm16[idx+1]))
		idx += 2
	}
	if idx < len(pcm16) {
		d.carryByte = pcm16[idx]
		d.hasCarry = true
	}

	if d.n >= d.channels {
		d.cond.Broadcast()
	}
	return nil
}

func (d *StreamingPCMDecoder) pushSampleLocked(v float32) {
	w := (d.r + d.n) % d.capSamples
	d.ring[w] = v
	d.n++
}

func pcm16ToFloat32(lo, hi byte) float32 {
	u := binary.LittleEndian.Uint16([]byte{lo, hi})
	v := float32(int16(u)) / 32768.0
	if v > 1.0 {
		return 1.0
	}
	if v < -1.0 {
		return -1.0
	}
	return v
}

// BeginTurn prepares the decoder for a fresh consecutive speech reply within the same active
// epoch after an earlier FinishTurn (Codex P1-05). Late pushes after FinishTurn WITHOUT calling
// BeginTurn continue returning ErrTurnEnded, preserving terminal turn safety.
func (d *StreamingPCMDecoder) BeginTurn(epoch uint64, awaitSeek bool) error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return ErrDecoderClosed
	}
	if epoch == 0 || epoch != d.epoch {
		d.mu.Unlock()
		return ErrStaleEpoch
	}
	d.r = 0
	d.n = 0
	d.hasCarry = false
	d.carryByte = 0
	d.readFrames = 0
	d.turnEOF = false
	d.awaitingSeek = awaitSeek
	ref := d.playbackRef
	d.cond.Broadcast()
	d.mu.Unlock()
	if ref != nil {
		ref.OnInterrupt(time.Now())
	}
	return nil
}

// FinishTurn marks natural end-of-utterance for epoch so Read returns io.EOF once buffered
// samples have completely drained (allowing audio.Player.OnEnd to fire cleanly).
func (d *StreamingPCMDecoder) FinishTurn(epoch uint64) {
	d.mu.Lock()
	if !d.closed && epoch != 0 && epoch == d.epoch {
		d.turnEOF = true
		d.cond.Broadcast()
	}
	d.mu.Unlock()
}

// PrepareStop atomically drops all prior-epoch samples, advances epoch to newEpoch, wakes any
// blocked Read() immediately, and gates subsequent Read() calls until SetPosition(0) is executed
// by MyGo's player.Stop() handshake. New-epoch PCM pushed via PushPCM16(newEpoch, ...) is retained.
func (d *StreamingPCMDecoder) PrepareStop(newEpoch uint64) error {
	return d.resetLocked(newEpoch, true)
}

// ResetEpoch atomically drops all prior-epoch samples, advances epoch to newEpoch, and wakes any
// blocked Read() without requiring a subsequent SetPosition(0) call.
func (d *StreamingPCMDecoder) ResetEpoch(newEpoch uint64) error {
	return d.resetLocked(newEpoch, false)
}

func (d *StreamingPCMDecoder) resetLocked(newEpoch uint64, awaitSeek bool) error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return ErrDecoderClosed
	}
	if newEpoch <= d.epoch {
		d.mu.Unlock()
		return ErrEpochNotAdvancing
	}
	d.r = 0
	d.n = 0
	d.hasCarry = false
	d.carryByte = 0
	d.epoch = newEpoch
	d.readFrames = 0
	d.resetCount++
	d.turnEOF = false
	d.awaitingSeek = awaitSeek
	ref := d.playbackRef
	d.cond.Broadcast()
	d.mu.Unlock()
	if ref != nil {
		ref.OnInterrupt(time.Now())
	}
	return nil
}

// SetPosition implements audio.Decoder. MyGo invokes SetPosition(0) on Player.Stop() / replay;
// this clears the awaitingSeek barrier while keeping any new-epoch samples AND turnEOF already
// recorded for the active epoch (so PrepareStop -> PushPCM16 -> FinishTurn -> SetPosition(0)
// still drains cleanly to io.EOF and fires OnEnd).
func (d *StreamingPCMDecoder) SetPosition(frame int64) error {
	if frame != 0 {
		return ErrSeekUnsupported
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return io.EOF
	}
	d.awaitingSeek = false
	d.readFrames = 0
	d.cond.Broadcast()
	return nil
}

// Read implements audio.Decoder. It blocks during temporary network underruns (never returning
// (0, nil), which MyGo would misinterpret as permanent EOF), returns immediately as soon as at
// least one full frame is available for low latency, and unblocks immediately on PrepareStop,
// ResetEpoch, FinishTurn, or Close.
func (d *StreamingPCMDecoder) Read(buf []float32) (int, error) {
	maxSamples := (len(buf) / d.channels) * d.channels
	if maxSamples == 0 {
		return 0, nil
	}

	d.mu.Lock()

	if d.closed || d.awaitingSeek {
		d.mu.Unlock()
		return 0, io.EOF
	}
	startEpoch := d.epoch

	for d.n < d.channels && !d.closed && !d.awaitingSeek && d.epoch == startEpoch && !d.turnEOF {
		d.cond.Wait()
	}

	if d.closed || d.awaitingSeek || d.epoch != startEpoch {
		d.mu.Unlock()
		return 0, io.EOF
	}
	if d.n < d.channels {
		// Natural turnEOF with all complete frames drained.
		d.mu.Unlock()
		return 0, io.EOF
	}

	availSamples := (d.n / d.channels) * d.channels
	want := min(maxSamples, availSamples)
	copied := 0
	for copied < want {
		chunk := min(want-copied, d.capSamples-d.r)
		copy(buf[copied:copied+chunk], d.ring[d.r:d.r+chunk])
		copied += chunk
		d.r = (d.r + chunk) % d.capSamples
		d.n -= chunk
	}
	d.readFrames += int64(copied / d.channels)
	ref := d.playbackRef
	rate := d.sampleRate
	chans := d.channels
	d.mu.Unlock()
	if ref != nil && copied > 0 {
		ref.FeedPlayedFloat32(buf[:copied], rate, chans, time.Now())
	}
	return copied, nil
}

// Close permanently closes the decoder, clears buffered audio, and unblocks any waiting Read().
func (d *StreamingPCMDecoder) Close() error {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		d.r = 0
		d.n = 0
		d.hasCarry = false
		d.carryByte = 0
		d.cond.Broadcast()
	}
	d.mu.Unlock()
	return nil
}

// PCM16RMSLevel computes the normalized root-mean-square amplitude in [0, 1] for a signed
// 16-bit little-endian PCM buffer without allocating or retaining raw audio samples.
func PCM16RMSLevel(pcm16 []byte) float64 {
	n := len(pcm16) / 2
	if n == 0 {
		return 0
	}
	var sumSq float64
	for i := 0; i < n*2; i += 2 {
		s := float64(int16(binary.LittleEndian.Uint16(pcm16[i:i+2]))) / 32768.0
		sumSq += s * s
	}
	rms := math.Sqrt(sumSq / float64(n))
	if rms > 1.0 {
		return 1.0
	}
	return rms
}
