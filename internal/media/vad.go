package media

import (
	"math"
	"sync"
	"time"
)

// AudioOutputRoute identifies the user-configured speaker/headphone output path for optional
// hands-free EchoGate suppression. Because pinned MyGo v1.0.0-beta.13 exposes no OS output-route
// detection API, RouteUnknown and RouteSpeaker BOTH enforce conservative speaker echo gating
// with a high-energy near-field barge-in override threshold; RouteHeadphones is strictly explicit
// user opt-in (Pi P1-1, ZCode P1-3).
type AudioOutputRoute string

const (
	AudioRouteUnknown    AudioOutputRoute = "unknown"
	AudioRouteSpeaker    AudioOutputRoute = "speaker"
	AudioRouteHeadphones AudioOutputRoute = "headphones"
)

// EnergyVADConfig configures the pure-Go 16kHz 20ms adaptive energy voice activity detector.
type EnergyVADConfig struct {
	FrameDuration      time.Duration // Default 20ms
	InitialNoiseFloor  float64       // Default 0.010
	MinNoiseFloor      float64       // Default 0.004
	MaxNoiseFloor      float64       // Default 0.080
	NoiseAdaptAlpha    float64       // Default 0.06 (EMA when silent)
	MinSpeechRMS       float64       // Default 0.025
	StartMultiplier    float64       // Default 2.6x noise floor
	StopMultiplier     float64       // Default 1.6x noise floor (hysteresis)
	StartMinFrames     int           // Default 3 consecutive frames (60ms) to trigger speech start
	MinUtteranceFrames int           // Default 8 frames (160ms) minimum valid utterance
	EndSilenceFrames   int           // Default 25 frames (500ms) trailing silence to commit
	MaxUtteranceDur    time.Duration // Default 45s safety ceiling
}

// DefaultEnergyVADConfig returns conservative 20ms frame defaults for hands-free voice turns.
func DefaultEnergyVADConfig() EnergyVADConfig {
	return EnergyVADConfig{
		FrameDuration:      DefaultFrameDuration,
		InitialNoiseFloor:  0.010,
		MinNoiseFloor:      0.004,
		MaxNoiseFloor:      0.080,
		NoiseAdaptAlpha:    0.06,
		MinSpeechRMS:       0.025,
		StartMultiplier:    2.6,
		StopMultiplier:     1.6,
		StartMinFrames:     3,
		MinUtteranceFrames: 8,
		EndSilenceFrames:   25,
		MaxUtteranceDur:    45 * time.Second,
	}
}

// VADTransition describes the state change produced by one 20ms PCM16 frame.
type VADTransition uint8

const (
	VADNoChange VADTransition = iota
	VADSpeechStarted
	VADSpeechContinuing
	VADSpeechEnded       // Valid utterance >= MinUtteranceFrames ended naturally on silence.
	VADUtteranceTooShort // Brief noise burst < MinUtteranceFrames discarded cleanly.
	VADMaxDurationHit    // Safety duration cap hit -> caller MUST abort (never auto-commit paid turn).
)

// VADDecision summarizes EnergyVAD's per-frame classification.
type VADDecision struct {
	Transition    VADTransition
	Active        bool
	RMS           float64
	NoiseFloor    float64
	SpeechFrames  int
	SilenceFrames int
}

// EnergyVAD is a pure-Go, zero-CGO adaptive noise-floor energy voice activity detector with
// start/stop hysteresis, minimum utterance duration filtering, maximum utterance cap, and
// monotonic epoch resets.
type EnergyVAD struct {
	mu  sync.Mutex
	cfg EnergyVADConfig

	epoch             uint64
	noiseFloor        float64
	speaking          bool
	consecutiveLoud   int
	speechFrames      int
	trailingSilence   int
	maxUtteranceFrame int
}

// NewEnergyVAD creates an EnergyVAD pinned to initialEpoch.
func NewEnergyVAD(initialEpoch uint64, cfg EnergyVADConfig) *EnergyVAD {
	def := DefaultEnergyVADConfig()
	if cfg.FrameDuration <= 0 {
		cfg.FrameDuration = def.FrameDuration
	}
	if cfg.InitialNoiseFloor <= 0 {
		cfg.InitialNoiseFloor = def.InitialNoiseFloor
	}
	if cfg.MinNoiseFloor <= 0 {
		cfg.MinNoiseFloor = def.MinNoiseFloor
	}
	if cfg.MaxNoiseFloor <= cfg.MinNoiseFloor {
		cfg.MaxNoiseFloor = def.MaxNoiseFloor
	}
	if cfg.NoiseAdaptAlpha <= 0 || cfg.NoiseAdaptAlpha > 1 {
		cfg.NoiseAdaptAlpha = def.NoiseAdaptAlpha
	}
	if cfg.MinSpeechRMS <= 0 {
		cfg.MinSpeechRMS = def.MinSpeechRMS
	}
	if cfg.StartMultiplier <= 1 {
		cfg.StartMultiplier = def.StartMultiplier
	}
	if cfg.StopMultiplier <= 1 || cfg.StopMultiplier >= cfg.StartMultiplier {
		cfg.StopMultiplier = def.StopMultiplier
	}
	if cfg.StartMinFrames <= 0 {
		cfg.StartMinFrames = def.StartMinFrames
	}
	if cfg.MinUtteranceFrames <= 0 {
		cfg.MinUtteranceFrames = def.MinUtteranceFrames
	}
	if cfg.EndSilenceFrames <= 0 {
		cfg.EndSilenceFrames = def.EndSilenceFrames
	}
	if cfg.MaxUtteranceDur <= 0 {
		cfg.MaxUtteranceDur = def.MaxUtteranceDur
	}
	maxFrames := int(cfg.MaxUtteranceDur / cfg.FrameDuration)
	if maxFrames < cfg.MinUtteranceFrames {
		maxFrames = cfg.MinUtteranceFrames
	}
	return &EnergyVAD{
		cfg:               cfg,
		epoch:             initialEpoch,
		noiseFloor:        clampFloat(cfg.InitialNoiseFloor, cfg.MinNoiseFloor, cfg.MaxNoiseFloor),
		maxUtteranceFrame: maxFrames,
	}
}

// Reset clears active speech/silence buffers and advances epoch monotonically.
func (v *EnergyVAD) Reset(newEpoch uint64) {
	v.mu.Lock()
	if newEpoch > v.epoch {
		v.epoch = newEpoch
	}
	v.speaking = false
	v.consecutiveLoud = 0
	v.speechFrames = 0
	v.trailingSilence = 0
	v.mu.Unlock()
}

// NoiseFloor returns the current adaptive background noise RMS estimate.
func (v *EnergyVAD) NoiseFloor() float64 {
	v.mu.Lock()
	nf := v.noiseFloor
	v.mu.Unlock()
	return nf
}

// ProcessPCM16 evaluates one 20ms PCM16LE mono frame for epoch.
func (v *EnergyVAD) ProcessPCM16(epoch uint64, pcm16 []byte) VADDecision {
	return v.ProcessRMS(epoch, PCM16RMSLevel(pcm16))
}

// ProcessRMS evaluates one frame's precomputed RMS level for epoch.
// Stale epochs (epoch == 0 || epoch != current) are rejected as VADNoChange.
func (v *EnergyVAD) ProcessRMS(epoch uint64, rms float64) VADDecision {
	v.mu.Lock()
	defer v.mu.Unlock()

	if epoch == 0 || epoch != v.epoch {
		return VADDecision{Transition: VADNoChange, Active: v.speaking, RMS: rms, NoiseFloor: v.noiseFloor}
	}
	if math.IsNaN(rms) || math.IsInf(rms, 0) || rms < 0 {
		rms = 0
	}

	startThresh := math.Max(v.cfg.MinSpeechRMS, v.noiseFloor*v.cfg.StartMultiplier)
	stopThresh := math.Max(v.cfg.MinSpeechRMS*0.65, v.noiseFloor*v.cfg.StopMultiplier)

	if !v.speaking {
		if rms >= startThresh {
			v.consecutiveLoud++
			if v.consecutiveLoud >= v.cfg.StartMinFrames {
				v.speaking = true
				v.speechFrames = v.consecutiveLoud
				v.trailingSilence = 0
				v.consecutiveLoud = 0
				return VADDecision{
					Transition:   VADSpeechStarted,
					Active:       true,
					RMS:          rms,
					NoiseFloor:   v.noiseFloor,
					SpeechFrames: v.speechFrames,
				}
			}
			return VADDecision{Transition: VADNoChange, Active: false, RMS: rms, NoiseFloor: v.noiseFloor}
		}
		v.consecutiveLoud = 0
		// Adapt background noise floor smoothly during silence.
		v.noiseFloor = clampFloat(
			v.noiseFloor*(1-v.cfg.NoiseAdaptAlpha)+rms*v.cfg.NoiseAdaptAlpha,
			v.cfg.MinNoiseFloor,
			v.cfg.MaxNoiseFloor,
		)
		return VADDecision{Transition: VADNoChange, Active: false, RMS: rms, NoiseFloor: v.noiseFloor}
	}

	// Currently inside active speech utterance.
	v.speechFrames++
	if v.speechFrames >= v.maxUtteranceFrame {
		frames := v.speechFrames
		v.speaking = false
		v.consecutiveLoud = 0
		v.speechFrames = 0
		v.trailingSilence = 0
		return VADDecision{
			Transition:   VADMaxDurationHit,
			Active:       false,
			RMS:          rms,
			NoiseFloor:   v.noiseFloor,
			SpeechFrames: frames,
		}
	}

	if rms >= stopThresh {
		v.trailingSilence = 0
		return VADDecision{
			Transition:   VADSpeechContinuing,
			Active:       true,
			RMS:          rms,
			NoiseFloor:   v.noiseFloor,
			SpeechFrames: v.speechFrames,
		}
	}

	v.trailingSilence++
	if v.trailingSilence >= v.cfg.EndSilenceFrames {
		total := v.speechFrames
		sil := v.trailingSilence
		v.speaking = false
		v.consecutiveLoud = 0
		v.speechFrames = 0
		v.trailingSilence = 0
		if total-sil < v.cfg.MinUtteranceFrames {
			return VADDecision{
				Transition:    VADUtteranceTooShort,
				Active:        false,
				RMS:           rms,
				NoiseFloor:    v.noiseFloor,
				SpeechFrames:  total,
				SilenceFrames: sil,
			}
		}
		return VADDecision{
			Transition:    VADSpeechEnded,
			Active:        false,
			RMS:           rms,
			NoiseFloor:    v.noiseFloor,
			SpeechFrames:  total,
			SilenceFrames: sil,
		}
	}

	return VADDecision{
		Transition:    VADSpeechContinuing,
		Active:        true,
		RMS:           rms,
		NoiseFloor:    v.noiseFloor,
		SpeechFrames:  v.speechFrames,
		SilenceFrames: v.trailingSilence,
	}
}

// EchoGateConfig configures playback-aware hands-free microphone gating.
// Reuses PlaybackClock's DefaultEchoTailSuppression (180ms) as the single timing source of truth.
type EchoGateConfig struct {
	Route                        AudioOutputRoute // Default AudioRouteUnknown (conservative speaker gating).
	BargeInRMSThreshold          float64          // High-energy near-field speech floor to break through speaker gating (default 0.22).
	BargeInNoiseMult             float64          // Multiple above adaptive noise floor required for barge-in (default 6.0).
	BargeInMinFrames             int              // Consecutive loud frames required for speaker barge-in (default 3 = 60ms).
	PlaybackRef                  *PlaybackReference
	EnableExperimentalEchoFilter bool // Experimental opt-in (default false; conservative EchoGate remains default).
	VAD                          EnergyVADConfig
}

// DefaultEchoGateConfig returns conservative speaker-safe defaults with deliberate high-energy barge-in.
func DefaultEchoGateConfig() EchoGateConfig {
	return EchoGateConfig{
		Route:               AudioRouteUnknown,
		BargeInRMSThreshold: 0.22,
		BargeInNoiseMult:    6.0,
		BargeInMinFrames:    3,
		VAD:                 DefaultEnergyVADConfig(),
	}
}

// EchoGateDecision reports whether a captured 20ms microphone frame should be suppressed, forwarded
// as normal hands-free speech, or treated as an explicit high-energy barge-in during playback.
type EchoGateDecision struct {
	Suppressed        bool
	BargeInOverride   bool
	EchoWindowOpen    bool
	EchoFilterActive  bool
	EchoSuppressionDB float64
	FilteredPCM16     []byte
	Route             AudioOutputRoute
	VAD               VADDecision
}

// EchoGate pairs PlaybackClock (with its unified 180ms DefaultEchoTailSuppression tail) and
// EnergyVAD to prevent acoustic speaker feedback in optional hands-free mode.
type EchoGate struct {
	mu          sync.Mutex
	clock       *PlaybackClock
	vad         *EnergyVAD
	ref         *PlaybackReference
	expFilter   *CorrelatedEchoFilter
	epoch       uint64
	route       AudioOutputRoute
	bargeThresh float64
	bargeMult   float64
	bargeMin    int
	bargeStreak int
}

// NewEchoGate constructs an EchoGate sharing clk (creating a default PlaybackClock if nil).
func NewEchoGate(initialEpoch uint64, clk *PlaybackClock, cfg EchoGateConfig) *EchoGate {
	def := DefaultEchoGateConfig()
	if clk == nil {
		clk = NewPlaybackClock(initialEpoch, DefaultMixerLatency, DefaultEchoTailSuppression, time.Now)
	}
	route := normalizeRoute(cfg.Route)
	if cfg.BargeInRMSThreshold <= 0 {
		cfg.BargeInRMSThreshold = def.BargeInRMSThreshold
	}
	if cfg.BargeInNoiseMult <= 1 {
		cfg.BargeInNoiseMult = def.BargeInNoiseMult
	}
	if cfg.BargeInMinFrames <= 0 {
		cfg.BargeInMinFrames = def.BargeInMinFrames
	}
	var expFilter *CorrelatedEchoFilter
	if cfg.EnableExperimentalEchoFilter && cfg.PlaybackRef != nil {
		expFilter = NewCorrelatedEchoFilter()
	}
	return &EchoGate{
		clock:       clk,
		vad:         NewEnergyVAD(initialEpoch, cfg.VAD),
		ref:         cfg.PlaybackRef,
		expFilter:   expFilter,
		epoch:       initialEpoch,
		route:       route,
		bargeThresh: cfg.BargeInRMSThreshold,
		bargeMult:   cfg.BargeInNoiseMult,
		bargeMin:    cfg.BargeInMinFrames,
	}
}

func normalizeRoute(r AudioOutputRoute) AudioOutputRoute {
	switch r {
	case AudioRouteHeadphones:
		return AudioRouteHeadphones
	case AudioRouteSpeaker:
		return AudioRouteSpeaker
	default:
		return AudioRouteUnknown
	}
}

// Route returns the active user-configured output route.
func (g *EchoGate) Route() AudioOutputRoute {
	g.mu.Lock()
	r := g.route
	g.mu.Unlock()
	return r
}

// SetRoute updates the output route and resets VAD + barge-in accumulators at newEpoch (ZCode P1-3).
func (g *EchoGate) SetRoute(route AudioOutputRoute, newEpoch uint64) {
	g.mu.Lock()
	g.route = normalizeRoute(route)
	if newEpoch > g.epoch {
		g.epoch = newEpoch
	}
	g.bargeStreak = 0
	ep := g.epoch
	g.mu.Unlock()
	g.vad.Reset(ep)
}

// Reset discards buffered VAD and barge-in state and advances epoch monotonically.
func (g *EchoGate) Reset(newEpoch uint64) {
	g.mu.Lock()
	if newEpoch > g.epoch {
		g.epoch = newEpoch
	}
	g.bargeStreak = 0
	ep := g.epoch
	g.mu.Unlock()
	g.vad.Reset(ep)
}

// ProcessFrame evaluates one 20ms PCM16LE mic frame against PlaybackClock's echo window,
// optional experimental CorrelatedEchoFilter, and EnergyVAD under a single serialized lock (Codex P1-4).
func (g *EchoGate) ProcessFrame(epoch uint64, pcm16 []byte) EchoGateDecision {
	g.mu.Lock()
	defer g.mu.Unlock()

	if epoch == 0 || epoch != g.epoch {
		return EchoGateDecision{Suppressed: true, Route: g.route}
	}
	echoSuppressed := g.clock.IsEchoSuppressed()
	effectivePCM := pcm16
	rms := PCM16RMSLevel(pcm16)
	filterActive := false
	suppDB := 0.0

	if echoSuppressed && g.route != AudioRouteHeadphones && g.expFilter != nil && g.ref != nil {
		fRes := g.expFilter.Process(pcm16, g.ref)
		if fRes.Active && !fRes.Bypassed {
			effectivePCM = fRes.FilteredPCM16
			rms = fRes.ResidualRMS
			filterActive = true
			suppDB = fRes.SuppressionDB
		}
	}

	dec := g.processRMSLocked(epoch, rms, echoSuppressed)
	dec.FilteredPCM16 = effectivePCM
	dec.EchoFilterActive = filterActive
	dec.EchoSuppressionDB = suppDB
	return dec
}

// ProcessRMS evaluates one frame's RMS level against PlaybackClock and EnergyVAD.
func (g *EchoGate) ProcessRMS(epoch uint64, rms float64) EchoGateDecision {
	g.mu.Lock()
	defer g.mu.Unlock()

	if epoch == 0 || epoch != g.epoch {
		return EchoGateDecision{Suppressed: true, Route: g.route}
	}
	return g.processRMSLocked(epoch, rms, g.clock.IsEchoSuppressed())
}

func (g *EchoGate) processRMSLocked(epoch uint64, rms float64, echoSuppressed bool) EchoGateDecision {
	if math.IsNaN(rms) || math.IsInf(rms, 0) || rms < 0 {
		rms = 0
	}

	// Explicit user opt-in headphones: full-duplex hands-free without speaker suppression.
	if g.route == AudioRouteHeadphones {
		g.bargeStreak = 0
		dec := g.vad.ProcessRMS(epoch, rms)
		return EchoGateDecision{
			Suppressed:     false,
			EchoWindowOpen: echoSuppressed,
			Route:          g.route,
			VAD:            dec,
		}
	}

	// Conservative speaker / unknown route: suppress speaker echo during audible playback + 180ms tail,
	// unless sustained high-energy near-field speech exceeds the explicit barge-in override floor.
	if echoSuppressed {
		bargeFloor := math.Max(g.bargeThresh, g.vad.NoiseFloor()*g.bargeMult)
		if rms >= bargeFloor {
			g.bargeStreak++
			if g.bargeStreak >= g.bargeMin {
				dec := g.vad.ProcessRMS(epoch, rms)
				return EchoGateDecision{
					Suppressed:      false,
					BargeInOverride: true,
					EchoWindowOpen:  true,
					Route:           g.route,
					VAD:             dec,
				}
			}
		} else {
			g.bargeStreak = 0
		}
		return EchoGateDecision{
			Suppressed:     true,
			EchoWindowOpen: true,
			Route:          g.route,
			VAD: VADDecision{
				Transition: VADNoChange,
				RMS:        rms,
				NoiseFloor: g.vad.NoiseFloor(),
			},
		}
	}

	g.bargeStreak = 0
	dec := g.vad.ProcessRMS(epoch, rms)
	return EchoGateDecision{
		Suppressed:     false,
		EchoWindowOpen: false,
		Route:          g.route,
		VAD:            dec,
	}
}

func clampFloat(x, lo, hi float64) float64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}
