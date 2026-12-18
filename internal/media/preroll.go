package media

import (
	"sync"
	"time"
)

// VoicePowerState models two-tier idle power management for hands-free voice capture
// (v0.5.1 Batch 4.1, Codex P1-5 & P1-6).
type VoicePowerState uint8

const (
	VoiceAwake VoicePowerState = iota
	VoiceSleeping
	VoiceSleepDisconnected
)

func (s VoicePowerState) String() string {
	switch s {
	case VoiceAwake:
		return "awake"
	case VoiceSleeping:
		return "sleeping"
	case VoiceSleepDisconnected:
		return "sleep_disconnected"
	default:
		return "unknown"
	}
}

// PreRollFrame is one monotonically sequenced 20ms PCM16LE frame owned by PreRollRing or SleepWakeController.
type PreRollFrame struct {
	Seq        uint64
	CapturedAt time.Time
	PCM16      []byte
}

const (
	preRollFrameDurMS = 20
	maxPreRollFrames  = 100 // 2000ms @ 20ms safety ceiling
)

// PreRollRing is a fixed-capacity ring buffer storing recent ambient/leading 20ms PCM16LE frames
// prior to local wake detection so the first syllable is preserved without continuous cloud streaming.
//
// Capacity rounds non-20ms-multiple durations UP to whole 20ms frames. Setting durationMS == 0
// explicitly disables pre-roll (first syllable is not guaranteed when disabled). Clear zeroes all
// owned mutable byte buffers.
type PreRollRing struct {
	mu     sync.Mutex
	cap    int
	frames []PreRollFrame
	head   int // oldest slot index
	count  int
}

// NewPreRollRing creates a bounded PreRollRing sized for durationMS (clamped to [0, 2000] ms).
func NewPreRollRing(durationMS int) *PreRollRing {
	if durationMS <= 0 {
		return &PreRollRing{cap: 0}
	}
	frames := (durationMS + preRollFrameDurMS - 1) / preRollFrameDurMS
	if frames > maxPreRollFrames {
		frames = maxPreRollFrames
	}
	return &PreRollRing{
		cap:    frames,
		frames: make([]PreRollFrame, frames),
	}
}

// Capacity returns the maximum number of 20ms frames retained in the ring (0 when disabled).
func (r *PreRollRing) Capacity() int {
	return r.cap
}

// Push copies pcm16 into an owned buffer and appends it to the ring, overwriting the oldest slot
// when full and zeroing overwritten owned bytes.
func (r *PreRollRing) Push(seq uint64, capturedAt time.Time, pcm16 []byte) {
	if r == nil || r.cap == 0 {
		return
	}
	buf := make([]byte, len(pcm16))
	copy(buf, pcm16)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count < r.cap {
		idx := (r.head + r.count) % r.cap
		r.frames[idx] = PreRollFrame{Seq: seq, CapturedAt: capturedAt, PCM16: buf}
		r.count++
		return
	}
	// Overwrite oldest slot after clearing its owned mutable buffer.
	clear(r.frames[r.head].PCM16)
	r.frames[r.head] = PreRollFrame{Seq: seq, CapturedAt: capturedAt, PCM16: buf}
	r.head = (r.head + 1) % r.cap
}

// DrainSorted removes and returns all buffered frames in strictly ascending capture order.
func (r *PreRollRing) DrainSorted() []PreRollFrame {
	if r == nil || r.cap == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == 0 {
		return nil
	}
	out := make([]PreRollFrame, r.count)
	for i := 0; i < r.count; i++ {
		idx := (r.head + i) % r.cap
		out[i] = r.frames[idx]
		r.frames[idx] = PreRollFrame{}
	}
	r.head = 0
	r.count = 0
	return out
}

// Clear zeroes all owned mutable byte slices and empties the ring.
func (r *PreRollRing) Clear() {
	if r == nil || r.cap == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.frames {
		clear(r.frames[i].PCM16)
		r.frames[i] = PreRollFrame{}
	}
	r.head = 0
	r.count = 0
}

// SleepWakeConfig tunes local-only wake confirmation during soft voice sleep.
type SleepWakeConfig struct {
	PreRollMillis  int     // Default 400ms; 0 disables pre-roll.
	WakeMinFrames  int     // Consecutive speech frames required to wake (default 6 = 120ms).
	MinWakeRMS     float64 // Minimum absolute RMS floor to count toward wake streak (default 0.030).
	WakeMultiplier float64 // Multiplier over adaptive ambient noise floor (default 2.8x).
	NoiseAdaptRate float64 // EMA rate for ambient noise floor while sleeping (default 0.05).
}

// DefaultSleepWakeConfig returns conservative zero-cloud-call wake defaults.
func DefaultSleepWakeConfig() SleepWakeConfig {
	return SleepWakeConfig{
		PreRollMillis:  400,
		WakeMinFrames:  6,
		MinWakeRMS:     0.030,
		WakeMultiplier: 2.8,
		NoiseAdaptRate: 0.05,
	}
}

// SleepWakeAction describes the result of feeding one 20ms frame to SleepWakeController.
type SleepWakeAction struct {
	State          VoicePowerState
	WokeUp         bool           // True on the exact transition Sleeping/SleepDisconnected -> Awake.
	NeedsReconnect bool           // True when waking from VoiceSleepDisconnected (caller performs single bounded reconnect).
	MergedFrames   []PreRollFrame // Strictly ascending, zero-duplicate pre-roll + pending wake frames emitted on WokeUp.
	Seq            uint64
}

// SleepWakeController manages local-only VoiceSleeping / VoiceSleepDisconnected wake confirmation
// with monotonic FrameSeq and an independent wakeStreak counter (never coupled to EnergyVAD's
// one-shot VADSpeechStarted at frame 3 — Codex v3 P1-5 & P1-6).
//
// Invariant: preRoll stores ONLY below-threshold ambient frames; pendingWake stores ONLY current
// consecutive loud candidate frames. When wakeStreak reaches WakeMinFrames, preRoll and pendingWake
// are merged atomically in strictly ascending Seq order with zero duplicates and zero dropped frames.
// If a short transient noise burst drops before WakeMinFrames, pendingWake rolls cleanly back into
// preRoll and triggers ZERO network calls.
type SleepWakeController struct {
	mu          sync.Mutex
	cfg         SleepWakeConfig
	state       VoicePowerState
	preRoll     *PreRollRing
	pendingWake []PreRollFrame
	wakeStreak  int
	noiseFloor  float64
	nextSeq     uint64
	sleepAt     time.Time
	connGen     uint64
}

// NewSleepWakeController initializes a controller starting in VoiceAwake.
func NewSleepWakeController(cfg SleepWakeConfig) *SleepWakeController {
	def := DefaultSleepWakeConfig()
	if cfg.WakeMinFrames <= 0 {
		cfg.WakeMinFrames = def.WakeMinFrames
	}
	if cfg.MinWakeRMS <= 0 {
		cfg.MinWakeRMS = def.MinWakeRMS
	}
	if cfg.WakeMultiplier <= 1.0 {
		cfg.WakeMultiplier = def.WakeMultiplier
	}
	if cfg.NoiseAdaptRate <= 0 || cfg.NoiseAdaptRate > 1.0 {
		cfg.NoiseAdaptRate = def.NoiseAdaptRate
	}
	return &SleepWakeController{
		cfg:        cfg,
		state:      VoiceAwake,
		preRoll:    NewPreRollRing(cfg.PreRollMillis),
		noiseFloor: 0.010,
	}
}

// State returns the current VoicePowerState.
func (c *SleepWakeController) State() VoicePowerState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// EnterSleep transitions VoiceAwake -> VoiceSleeping and resets pending wake accumulators.
func (c *SleepWakeController) EnterSleep(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != VoiceAwake {
		return false
	}
	c.state = VoiceSleeping
	c.sleepAt = now
	c.clearPendingLocked()
	return true
}

// MarkSleepDisconnected transitions VoiceSleeping -> VoiceSleepDisconnected when the remote
// provider WebSocket drops during idle sleep (Codex P1-6).
func (c *SleepWakeController) MarkSleepDisconnected(connGen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != VoiceSleeping {
		return false
	}
	c.state = VoiceSleepDisconnected
	c.connGen = connGen
	return true
}

// Feed evaluates one captured 20ms PCM16LE frame.
//   - While VoiceAwake: assigns monotonic Seq and returns immediately (normal live path).
//   - While VoiceSleeping / VoiceSleepDisconnected: runs pure local wake confirmation with zero
//     network calls; returns WokeUp=true with deduplicated, strictly ascending MergedFrames once
//     WakeMinFrames consecutive speech frames are observed.
func (c *SleepWakeController) Feed(pcm16 []byte, capturedAt time.Time) SleepWakeAction {
	rms := PCM16RMSLevel(pcm16)
	return c.feedWithRMS(pcm16, rms, capturedAt)
}

func (c *SleepWakeController) feedWithRMS(pcm16 []byte, rms float64, capturedAt time.Time) SleepWakeAction {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.nextSeq++
	seq := c.nextSeq
	if c.state == VoiceAwake {
		return SleepWakeAction{State: VoiceAwake, Seq: seq}
	}

	thresh := c.cfg.MinWakeRMS
	if dyn := c.noiseFloor * c.cfg.WakeMultiplier; dyn > thresh {
		thresh = dyn
	}

	if rms >= thresh {
		buf := make([]byte, len(pcm16))
		copy(buf, pcm16)
		c.pendingWake = append(c.pendingWake, PreRollFrame{
			Seq:        seq,
			CapturedAt: capturedAt,
			PCM16:      buf,
		})
		c.wakeStreak++
		if c.wakeStreak >= c.cfg.WakeMinFrames {
			needsReconnect := c.state == VoiceSleepDisconnected
			pre := c.preRoll.DrainSorted()
			merged := mergeSortedUniqueFrames(pre, c.pendingWake)
			c.pendingWake = nil
			c.wakeStreak = 0
			c.state = VoiceAwake
			return SleepWakeAction{
				State:          VoiceAwake,
				WokeUp:         true,
				NeedsReconnect: needsReconnect,
				MergedFrames:   merged,
				Seq:            seq,
			}
		}
		return SleepWakeAction{State: c.state, Seq: seq}
	}

	// Below threshold: roll any interrupted sub-threshold candidate burst back into preRoll
	// in ascending Seq order so zero frames are lost and zero cloud calls are fired.
	if len(c.pendingWake) > 0 {
		for _, f := range c.pendingWake {
			c.preRoll.Push(f.Seq, f.CapturedAt, f.PCM16)
			clear(f.PCM16)
		}
		c.pendingWake = nil
		c.wakeStreak = 0
	}
	c.preRoll.Push(seq, capturedAt, pcm16)
	c.noiseFloor = clampFloat(
		c.noiseFloor*(1-c.cfg.NoiseAdaptRate)+rms*c.cfg.NoiseAdaptRate,
		0.004,
		0.080,
	)
	return SleepWakeAction{State: c.state, Seq: seq}
}

// Clear resets the controller to VoiceAwake and zeroes all owned mutable PCM buffers.
func (c *SleepWakeController) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.preRoll.Clear()
	c.clearPendingLocked()
	c.state = VoiceAwake
}

func (c *SleepWakeController) clearPendingLocked() {
	for i := range c.pendingWake {
		clear(c.pendingWake[i].PCM16)
		c.pendingWake[i] = PreRollFrame{}
	}
	c.pendingWake = nil
	c.wakeStreak = 0
}

func mergeSortedUniqueFrames(pre, wake []PreRollFrame) []PreRollFrame {
	out := make([]PreRollFrame, 0, len(pre)+len(wake))
	var lastSeq uint64
	appendUnique := func(f PreRollFrame) {
		if f.Seq == 0 || f.Seq <= lastSeq {
			clear(f.PCM16)
			return
		}
		lastSeq = f.Seq
		out = append(out, f)
	}
	for _, f := range pre {
		appendUnique(f)
	}
	for _, f := range wake {
		appendUnique(f)
	}
	return out
}
