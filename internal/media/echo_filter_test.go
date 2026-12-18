package media

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func float32ToPCM16(in []float32) []byte {
	out := make([]byte, len(in)*2)
	for i, s := range in {
		if s > 1 {
			s = 1
		} else if s < -1 {
			s = -1
		}
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(math.Round(float64(s)*32767.0))))
	}
	return out
}

func synthBroadband(n int, seed uint32, amp float32) []float32 {
	return synthVoice(n, seed, amp, 310, 780)
}

func synthVoice(n int, seed uint32, amp float32, f1, f2 float64) []float32 {
	out := make([]float32, n)
	x := seed
	for i := 0; i < n; i++ {
		// Deterministic xorshift32 + speech-like harmonic sum so cross-correlation has sharp peak.
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		noise := (float32(int32(x)) / float32(math.MaxInt32)) * 0.5
		tone := float32(math.Sin(2*math.Pi*f1*float64(i)/16000.0)+0.5*math.Sin(2*math.Pi*f2*float64(i)/16000.0)) * 0.3
		out[i] = amp * (noise + tone)
	}
	return out
}

func TestV051Batch4PlaybackReferenceAndCorrelatedEchoFilter(t *testing.T) {
	now := time.Now()
	ref := NewPlaybackReference(func() time.Time { return now })
	filter := NewCorrelatedEchoFilter()

	// Generate 400ms of far-end 16kHz playback reference (6400 samples).
	far := synthBroadband(6400, 0x12345678, 0.5)
	// Feed in odd-byte-split PCM16 chunks to verify cross-chunk carry handling (Codex P1-2).
	farBytes := float32ToPCM16(far)
	for off := 0; off < len(farBytes); {
		step := 333 // intentionally odd byte count
		if off+step > len(farBytes) {
			step = len(farBytes) - off
		}
		ref.FeedPCM16(farBytes[off:off+step], 16000, 1, now)
		off += step
	}

	frameN := 320 // 20ms @ 16kHz

	// 1. Positive-polarity delayed echo at 60ms (960 samples) + secondary reflection at 72ms (1152 samples).
	lag1 := 960
	lag2 := 1152
	echoMic := make([]float32, frameN)
	for i := 0; i < frameN; i++ {
		echoMic[i] = 0.72*far[len(far)-frameN-lag1+i] + 0.25*far[len(far)-frameN-lag2+i]
	}
	res := filter.Process(float32ToPCM16(echoMic), ref)
	if !res.Active || res.Bypassed {
		t.Fatalf("expected echo filter active on delayed echo, got %+v", res)
	}
	if res.SuppressionDB < 12.0 {
		t.Fatalf("expected >=12 dB echo suppression, got %.2f dB (lag=%.1fms gain=%.2f)", res.SuppressionDB, res.PrimaryLagMS, res.PrimaryGain)
	}

	// 2. Inverted-polarity (negative gain) echo MUST also be cancelled (Codex P1-3).
	invEchoMic := make([]float32, frameN)
	for i := 0; i < frameN; i++ {
		invEchoMic[i] = -0.85 * far[len(far)-frameN-640+i]
	}
	invRes := filter.Process(float32ToPCM16(invEchoMic), ref)
	if !invRes.Active || invRes.PrimaryGain >= 0 || invRes.SuppressionDB < 12.0 {
		t.Fatalf("expected inverted echo cancellation with negative gain, got %+v", invRes)
	}

	// 3. Double-talk (near-end speech + far-end echo): residual preserves near-end speech energy cleanly!
	near := synthVoice(frameN, 0x9abcdef1, 0.35, 195, 520)
	doubleTalk := make([]float32, frameN)
	for i := 0; i < frameN; i++ {
		doubleTalk[i] = near[i] + 0.65*far[len(far)-frameN-800+i]
	}
	dtRes := filter.Process(float32ToPCM16(doubleTalk), ref)
	nearRMS := PCM16RMSLevel(float32ToPCM16(near))
	if dtRes.ResidualRMS < nearRMS*0.65 {
		t.Fatalf("double-talk near-end speech over-suppressed: residualRMS=%.4f nearRMS=%.4f", dtRes.ResidualRMS, nearRMS)
	}

	// 4. Pure near-end uncorrelated speech: MUST bypass cleanly with zero distortion!
	pureRes := filter.Process(float32ToPCM16(near), ref)
	if !pureRes.Bypassed {
		t.Fatalf("expected uncorrelated pure near-end speech to bypass echo filter, got %+v", pureRes)
	}

	// 5. OnInterrupt retains <=200ms played acoustic tail so echo immediately after stop is still cancelled!
	ref.OnInterrupt(now)
	snap, disc := ref.SnapshotInto(nil, 4000)
	if disc || len(snap) == 0 || len(snap) > echoRefInterruptTail*echoRefFrameSamples {
		t.Fatalf("expected OnInterrupt to retain (0, %d] samples of played tail, got len=%d disc=%v", echoRefInterruptTail*echoRefFrameSamples, len(snap), disc)
	}

	// 6. Discontinuity forces graceful bypass back to conservative EchoGate.
	ref.MarkDiscontinuity()
	discRes := filter.Process(float32ToPCM16(echoMic), ref)
	if !discRes.Bypassed {
		t.Fatalf("expected discontinuity to force conservative bypass, got %+v", discRes)
	}
}

func TestV051Batch4EchoGateSingleLockIntegration(t *testing.T) {
	now := time.Now()
	clk := NewPlaybackClock(1, 0, 180*time.Millisecond, func() time.Time { return now })
	ref := NewPlaybackReference(func() time.Time { return now })
	dec, err := NewStreamingPCMDecoder(24000, 1, 2*time.Second, 1)
	if err != nil {
		t.Fatalf("NewStreamingPCMDecoder: %v", err)
	}
	dec.SetPlaybackReference(ref)

	// Push 300ms of 24kHz audio and read it out (verifying decoder-Read drives PlaybackReference + 24k->16k resampler!).
	far24 := synthBroadband(7200, 0x55aa33cc, 0.55)
	if err := dec.PushPCM16(1, float32ToPCM16(far24)); err != nil {
		t.Fatalf("PushPCM16: %v", err)
	}
	clk.OnAudioQueued(1, 7200, 24000)
	outBuf := make([]float32, 1200)
	for total := 0; total < 7200; {
		n, rErr := dec.Read(outBuf)
		if rErr != nil {
			t.Fatalf("Read: %v", rErr)
		}
		total += n
	}

	gate := NewEchoGate(1, clk, EchoGateConfig{
		Route:                        AudioRouteSpeaker,
		PlaybackRef:                  ref,
		EnableExperimentalEchoFilter: true,
	})
	snap, disc := ref.SnapshotInto(nil, 4800)
	if disc || len(snap) < 4000 {
		t.Fatalf("expected >=4000 resampled 16kHz reference samples from 24kHz decoder Read, got %d (disc=%v)", len(snap), disc)
	}

	// Speaker echo frame (strong 0.45 RMS, above default 0.22 barge-in threshold!) MUST be cancelled
	// by experimental filter so it does NOT trigger false barge-in!
	lag := 480 // 30ms
	echoFrame := make([]float32, 320)
	for i := 0; i < 320; i++ {
		echoFrame[i] = 0.85 * snap[len(snap)-320-lag+i]
	}
	pcm := float32ToPCM16(echoFrame)
	for i := 0; i < 5; i++ {
		d := gate.ProcessFrame(1, pcm)
		if d.BargeInOverride {
			t.Fatalf("false barge-in on loud correlated speaker echo at frame %d: %+v", i, d)
		}
		if !d.EchoFilterActive {
			t.Fatalf("expected EchoFilterActive=true on speaker echo frame %d", i)
		}
	}
}
