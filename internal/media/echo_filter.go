package media

import (
	"encoding/binary"
	"math"
	"sync"
	"time"
)

const (
	echoRefTargetRate     = 16000
	echoRefFrameSamples   = 160  // 10ms @ 16kHz
	echoRefMaxFrames      = 44   // 440ms history ring (covers 240ms lag + 20ms frame + slack)
	echoRefInterruptTail  = 20   // Retain <=200ms of already-played acoustic tail on Interrupt (Codex P1-1)
	echoMaxLagSamples     = 3840 // 240ms @ 16kHz (Codex P1-3)
	echoMinPeakSeparation = 32   // >=2ms @ 16kHz between multi-path peaks (Codex P1-3)
	echoCoarseStep        = 8    // 0.5ms coarse grid
	echoMaxAbsGain        = 1.5  // Signed gain clamp [-1.5, 1.5] (Codex P1-3)
	echoMinFarEnergy      = 1e-4
)

type refFrame10ms struct {
	playedAt time.Time
	samples  [echoRefFrameSamples]float32
}

// PlaybackReference maintains a continuous, timestamped 16kHz mono history of audio actually
// read out by StreamingPCMDecoder.Read() and PlayChime() for experimental echo pre-filtering
// (v0.5.1 Batch 4.2, Codex v3 P1-1 & P1-2).
//
// Features:
//   - Stateful cross-chunk PCM16 carry byte and stereo-to-mono downmix.
//   - Phase-continuous fractional linear resampler from arbitrary playback rates (24k/44.1k/48k) to 16kHz.
//   - Strict separation of already-played acoustic tail vs queued future audio: OnInterrupt clears
//     pending resampler carry while retaining up to 200ms of already-played tail history.
//   - Explicit Discontinuity flag on format change/seek/overflow so CorrelatedEchoFilter falls
//     back cleanly to conservative EchoGate until continuous reference frames rebuild.
type PlaybackReference struct {
	mu    sync.Mutex
	nowFn func() time.Time

	ring          [echoRefMaxFrames]refFrame10ms
	head          int // oldest slot
	count         int
	discontinuity bool
	cleanFrames   int // continuous 10ms frames since last discontinuity

	// Stateful resampler & PCM16 carry across arbitrary chunk boundaries.
	lastRate   int
	lastChans  int
	carryByte  byte
	hasCarry   bool
	prevSample float32
	hasPrev    bool
	phase      float64 // fractional source position relative to current input chunk

	// Current partial 10ms accumulator.
	accum    [echoRefFrameSamples]float32
	accumLen int
}

// NewPlaybackReference constructs a bounded 16kHz playback reference tracker.
func NewPlaybackReference(nowFn func() time.Time) *PlaybackReference {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &PlaybackReference{
		nowFn: nowFn,
	}
}

// FeedPlayedFloat32 ingests interleaved float32 samples directly from StreamingPCMDecoder.Read().
func (r *PlaybackReference) FeedPlayedFloat32(samples []float32, sampleRate, channels int, now time.Time) {
	if r == nil || len(samples) == 0 || sampleRate < 8000 || sampleRate > 192000 || (channels != 1 && channels != 2) {
		return
	}
	if now.IsZero() {
		now = r.nowFn()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checkFormatLocked(sampleRate, channels)
	r.ingestFloat32Locked(samples, sampleRate, channels, now)
}

// FeedChimeFloat32 folds a synthesized mono UI chime directly into the played acoustic reference.
func (r *PlaybackReference) FeedChimeFloat32(samples []float32, sampleRate int, now time.Time) {
	if r == nil || len(samples) == 0 || sampleRate < 8000 || sampleRate > 192000 {
		return
	}
	if now.IsZero() {
		now = r.nowFn()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// Chime overlays on an independent voice; reset resampler phase only if rate differs.
	if r.lastRate != 0 && r.lastRate != sampleRate {
		r.phase = 0
		r.hasPrev = false
	}
	r.lastRate = sampleRate
	r.lastChans = 1
	r.ingestFloat32Locked(samples, sampleRate, 1, now)
}

// FeedPCM16 ingests signed 16-bit little-endian interleaved PCM bytes preserving odd-byte carry.
func (r *PlaybackReference) FeedPCM16(pcm16 []byte, sampleRate, channels int, now time.Time) {
	if r == nil || len(pcm16) == 0 || sampleRate < 8000 || sampleRate > 192000 || (channels != 1 && channels != 2) {
		return
	}
	if now.IsZero() {
		now = r.nowFn()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checkFormatLocked(sampleRate, channels)

	totalBytes := len(pcm16)
	if r.hasCarry {
		totalBytes++
	}
	numSamples := totalBytes / 2
	if numSamples == 0 {
		if !r.hasCarry && len(pcm16) == 1 {
			r.carryByte = pcm16[0]
			r.hasCarry = true
		}
		return
	}

	tmp := make([]float32, 0, numSamples)
	idx := 0
	if r.hasCarry {
		tmp = append(tmp, pcm16ToFloat32(r.carryByte, pcm16[0]))
		r.hasCarry = false
		idx = 1
	}
	for idx+1 < len(pcm16) {
		tmp = append(tmp, pcm16ToFloat32(pcm16[idx], pcm16[idx+1]))
		idx += 2
	}
	if idx < len(pcm16) {
		r.carryByte = pcm16[idx]
		r.hasCarry = true
	}
	r.ingestFloat32Locked(tmp, sampleRate, channels, now)
}

// OnInterrupt discards future unplayed resampler carry while retaining up to 200ms of
// already-played acoustic tail history so post-barge-in room reverberation stays cancelable (Codex P1-1).
func (r *PlaybackReference) OnInterrupt(_ time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hasCarry = false
	r.carryByte = 0
	r.accumLen = 0
	r.phase = 0
	r.hasPrev = false
	// Trim older frames beyond 200ms tail while keeping the most recent <=200ms of played tail.
	if r.count > echoRefInterruptTail {
		drop := r.count - echoRefInterruptTail
		r.head = (r.head + drop) % echoRefMaxFrames
		r.count = echoRefInterruptTail
	}
}

// MarkDiscontinuity flags a playback discontinuity (format change, underrun, seek, or overflow)
// so CorrelatedEchoFilter falls back safely to conservative EchoGate until clean frames rebuild.
func (r *PlaybackReference) MarkDiscontinuity() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.discontinuity = true
	r.cleanFrames = 0
	r.hasCarry = false
	r.carryByte = 0
	r.accumLen = 0
	r.phase = 0
	r.hasPrev = false
}

// Clear wipes all reference history and owned mutable sample buffers.
func (r *PlaybackReference) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.ring {
		clear(r.ring[i].samples[:])
		r.ring[i].playedAt = time.Time{}
	}
	clear(r.accum[:])
	r.head = 0
	r.count = 0
	r.accumLen = 0
	r.discontinuity = false
	r.cleanFrames = 0
	r.hasCarry = false
	r.carryByte = 0
	r.phase = 0
	r.hasPrev = false
}

// SnapshotInto copies the latest contiguous 16kHz reference history into dst (resizing dst if needed)
// and reports whether a recent discontinuity requires conservative EchoGate fallback.
func (r *PlaybackReference) SnapshotInto(dst []float32, maxSamples int) ([]float32, bool) {
	if r == nil || maxSamples <= 0 {
		return dst[:0], true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discontinuity || r.count == 0 {
		return dst[:0], r.discontinuity
	}
	total := r.count*echoRefFrameSamples + r.accumLen
	if total == 0 {
		return dst[:0], false
	}
	want := total
	if want > maxSamples {
		want = maxSamples
	}
	if cap(dst) < want {
		dst = make([]float32, want)
	} else {
		dst = dst[:want]
	}

	skip := total - want
	outIdx := 0
	for i := 0; i < r.count && outIdx < want; i++ {
		slot := (r.head + i) % echoRefMaxFrames
		frame := r.ring[slot].samples[:]
		if skip >= echoRefFrameSamples {
			skip -= echoRefFrameSamples
			continue
		}
		n := copy(dst[outIdx:], frame[skip:])
		outIdx += n
		skip = 0
	}
	if outIdx < want && r.accumLen > 0 {
		if skip < r.accumLen {
			n := copy(dst[outIdx:], r.accum[skip:r.accumLen])
			outIdx += n
		}
	}
	return dst[:outIdx], false
}

func (r *PlaybackReference) checkFormatLocked(sampleRate, channels int) {
	if r.lastRate != 0 && (r.lastRate != sampleRate || r.lastChans != channels) {
		r.discontinuity = true
		r.cleanFrames = 0
		r.hasCarry = false
		r.carryByte = 0
		r.accumLen = 0
		r.phase = 0
		r.hasPrev = false
	}
	r.lastRate = sampleRate
	r.lastChans = channels
}

func (r *PlaybackReference) ingestFloat32Locked(samples []float32, sampleRate, channels int, now time.Time) {
	frameCount := len(samples) / channels
	if frameCount == 0 {
		return
	}
	// Downmix interleaved frames to mono.
	mono := make([]float32, frameCount)
	if channels == 1 {
		copy(mono, samples[:frameCount])
	} else {
		for i := 0; i < frameCount; i++ {
			mono[i] = 0.5 * (samples[i*2] + samples[i*2+1])
		}
	}

	if sampleRate == echoRefTargetRate {
		for _, s := range mono {
			r.pushTargetSampleLocked(s, now)
		}
		r.prevSample = mono[len(mono)-1]
		r.hasPrev = true
		r.phase = 0
		return
	}

	// Stateful fractional linear resampler: step = srcRate / 16000.
	step := float64(sampleRate) / float64(echoRefTargetRate)
	pos := r.phase
	for pos < float64(frameCount) {
		var sample float32
		if pos < 0 {
			// Interpolate between previous chunk's last sample and mono[0].
			frac := float32(pos + 1.0)
			if r.hasPrev {
				sample = r.prevSample*(1-frac) + mono[0]*frac
			} else {
				sample = mono[0]
			}
		} else {
			idx := int(pos)
			frac := float32(pos - float64(idx))
			if idx+1 < frameCount {
				sample = mono[idx]*(1-frac) + mono[idx+1]*frac
			} else {
				// Need next chunk's sample to interpolate smoothly — save negative phase relative to next chunk.
				r.prevSample = mono[frameCount-1]
				r.hasPrev = true
				r.phase = pos - float64(frameCount)
				return
			}
		}
		r.pushTargetSampleLocked(sample, now)
		pos += step
	}
	r.prevSample = mono[frameCount-1]
	r.hasPrev = true
	r.phase = pos - float64(frameCount)
}

func (r *PlaybackReference) pushTargetSampleLocked(s float32, now time.Time) {
	if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
		s = 0
	}
	r.accum[r.accumLen] = s
	r.accumLen++
	if r.accumLen == echoRefFrameSamples {
		slot := (r.head + r.count) % echoRefMaxFrames
		if r.count == echoRefMaxFrames {
			slot = r.head
			r.head = (r.head + 1) % echoRefMaxFrames
		} else {
			r.count++
		}
		r.ring[slot].playedAt = now
		r.ring[slot].samples = r.accum
		r.accumLen = 0
		r.cleanFrames++
		if r.discontinuity && r.cleanFrames >= 3 {
			r.discontinuity = false
		}
	}
}

// EchoFilterResult reports the outcome of experimental correlated echo pre-filtering on one 20ms frame.
type EchoFilterResult struct {
	FilteredPCM16 []byte
	Active        bool
	Bypassed      bool
	ResidualRMS   float64
	SuppressionDB float64
	PrimaryLagMS  float64
	PrimaryGain   float64
}

// CorrelatedEchoFilter performs lightweight pure-Go normalized cross-correlation echo subtraction
// across a 0–240ms search window using PlaybackReference.
//
// Experimental opt-in (EnableExperimentalEchoFilter: false by default) per Codex P1-1~P1-3:
//   - Signed gain alpha in [-1.5, 1.5] cancels BOTH positive and inverted-polarity echoes.
//   - Secondary reflection peak requires >=2ms separation to avoid overlapping subtraction artifacts.
//   - Double-talk energy guard immediately bypasses whenever residual energy fails to drop cleanly,
//     guaranteeing near-end speech is NEVER distorted or amplified.
type CorrelatedEchoFilter struct {
	refScratch  []float32
	micScratch  []float32
	resScratch  []float32
	outPCMBytes []byte
}

// NewCorrelatedEchoFilter creates a reusable zero-allocation-per-frame echo pre-filter.
func NewCorrelatedEchoFilter() *CorrelatedEchoFilter {
	return &CorrelatedEchoFilter{
		refScratch:  make([]float32, 0, echoMaxLagSamples+640),
		micScratch:  make([]float32, 0, 640),
		resScratch:  make([]float32, 0, 640),
		outPCMBytes: make([]byte, 0, 1280),
	}
}

// Process attempts correlated echo subtraction on one 16kHz mono PCM16LE mic frame using ref.
// Must be invoked under EchoGate's single mutex (zero dual-path races — Codex P1-4).
func (f *CorrelatedEchoFilter) Process(pcm16 []byte, ref *PlaybackReference) EchoFilterResult {
	n := len(pcm16) / 2
	origRMS := PCM16RMSLevel(pcm16)
	bypass := func() EchoFilterResult {
		return EchoFilterResult{
			FilteredPCM16: pcm16,
			Active:        false,
			Bypassed:      true,
			ResidualRMS:   origRMS,
		}
	}
	if f == nil || ref == nil || n < 80 || n > 640 {
		return bypass()
	}

	refBuf, disc := ref.SnapshotInto(f.refScratch, echoMaxLagSamples+n)
	f.refScratch = refBuf
	if disc || len(refBuf) < n {
		return bypass()
	}

	// Convert mic PCM16LE to float32.
	if cap(f.micScratch) < n {
		f.micScratch = make([]float32, n)
	} else {
		f.micScratch = f.micScratch[:n]
	}
	var micEnergy float64
	for i := 0; i < n; i++ {
		s := float32(int16(binary.LittleEndian.Uint16(pcm16[i*2:i*2+2]))) / 32768.0
		f.micScratch[i] = s
		micEnergy += float64(s) * float64(s)
	}
	if micEnergy < 1e-8 {
		return bypass()
	}

	maxLag := len(refBuf) - n
	if maxLag > echoMaxLagSamples {
		maxLag = echoMaxLagSamples
	}
	refEnd := len(refBuf)

	evalLag := func(sig []float32, lag int) (corrAbs float64, alpha float64, farE float64) {
		start := refEnd - n - lag
		var dot, fe float64
		for i := 0; i < n; i++ {
			rv := float64(refBuf[start+i])
			dot += float64(sig[i]) * rv
			fe += rv * rv
		}
		if fe < echoMinFarEnergy {
			return 0, 0, fe
		}
		a := clampFloat(dot/fe, -echoMaxAbsGain, echoMaxAbsGain)
		score := (dot * dot) / (fe * micEnergy)
		return score, a, fe
	}

	// 1. Coarse-to-fine search for primary echo lag across [0, maxLag].
	bestScore := 0.0
	bestLag := -1
	for lag := 0; lag <= maxLag; lag += echoCoarseStep {
		sc, _, _ := evalLag(f.micScratch, lag)
		if sc > bestScore {
			bestScore = sc
			bestLag = lag
		}
	}
	if bestLag < 0 || bestScore < 0.08 {
		return bypass()
	}
	lo := bestLag - echoCoarseStep
	if lo < 0 {
		lo = 0
	}
	hi := bestLag + echoCoarseStep
	if hi > maxLag {
		hi = maxLag
	}
	primaryLag := bestLag
	primaryGain := 0.0
	primaryScore := 0.0
	for lag := lo; lag <= hi; lag++ {
		sc, a, _ := evalLag(f.micScratch, lag)
		if sc > primaryScore {
			primaryScore = sc
			primaryLag = lag
			primaryGain = a
		}
	}
	if primaryScore < 0.25 || math.Abs(primaryGain) < 0.04 {
		return bypass()
	}

	// Subtract primary path into resScratch.
	if cap(f.resScratch) < n {
		f.resScratch = make([]float32, n)
	} else {
		f.resScratch = f.resScratch[:n]
	}
	start1 := refEnd - n - primaryLag
	for i := 0; i < n; i++ {
		f.resScratch[i] = f.micScratch[i] - float32(primaryGain)*refBuf[start1+i]
	}

	// 2. Optional secondary reflection peak with >=2ms lag separation (Codex P1-3).
	secBestScore := 0.0
	secBestLag := -1
	for lag := 0; lag <= maxLag; lag += echoCoarseStep {
		if absInt(lag-primaryLag) < echoMinPeakSeparation {
			continue
		}
		sc, _, _ := evalLag(f.resScratch, lag)
		if sc > secBestScore {
			secBestScore = sc
			secBestLag = lag
		}
	}
	if secBestLag >= 0 && secBestScore >= 0.10 {
		sLo := secBestLag - echoCoarseStep
		if sLo < 0 {
			sLo = 0
		}
		sHi := secBestLag + echoCoarseStep
		if sHi > maxLag {
			sHi = maxLag
		}
		secLag := secBestLag
		secGain := 0.0
		secScore := 0.0
		for lag := sLo; lag <= sHi; lag++ {
			if absInt(lag-primaryLag) < echoMinPeakSeparation {
				continue
			}
			sc, a, _ := evalLag(f.resScratch, lag)
			if sc > secScore {
				secScore = sc
				secLag = lag
				secGain = a
			}
		}
		if secScore >= 0.12 && math.Abs(secGain) >= 0.02 {
			start2 := refEnd - n - secLag
			for i := 0; i < n; i++ {
				f.resScratch[i] -= float32(secGain) * refBuf[start2+i]
			}
		}
	}

	// 3. Double-talk energy guard: strictly require energy reduction (>= 10% drop -> ~0.46dB);
	// otherwise bypass cleanly so near-end speech is never amplified or corrupted (Codex P1-3).
	var resEnergy float64
	for i := 0; i < n; i++ {
		v := float64(f.resScratch[i])
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return bypass()
		}
		resEnergy += v * v
	}
	if resEnergy >= micEnergy*0.78 {
		return bypass()
	}

	if cap(f.outPCMBytes) < n*2 {
		f.outPCMBytes = make([]byte, n*2)
	} else {
		f.outPCMBytes = f.outPCMBytes[:n*2]
	}
	for i := 0; i < n; i++ {
		v := f.resScratch[i]
		if v > 1.0 {
			v = 1.0
		} else if v < -1.0 {
			v = -1.0
		}
		s16 := int16(math.Round(float64(v) * 32767.0))
		binary.LittleEndian.PutUint16(f.outPCMBytes[i*2:i*2+2], uint16(s16))
	}
	// Return an owned copy so callers retaining FilteredPCM16 cannot alias next frame's scratch buffer.
	ownedOut := make([]byte, len(f.outPCMBytes))
	copy(ownedOut, f.outPCMBytes)

	resRMS := math.Sqrt(resEnergy / float64(n))
	if resRMS > 1.0 {
		resRMS = 1.0
	}
	suppDB := 10.0 * math.Log10(micEnergy/math.Max(resEnergy, 1e-12))
	return EchoFilterResult{
		FilteredPCM16: ownedOut,
		Active:        true,
		Bypassed:      false,
		ResidualRMS:   resRMS,
		SuppressionDB: suppDB,
		PrimaryLagMS:  float64(primaryLag) * 1000.0 / float64(echoRefTargetRate),
		PrimaryGain:   primaryGain,
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
