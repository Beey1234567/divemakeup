package mygoadapter

import (
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/audiocapture"
)

type failThenRecoverStream struct {
	format  audiocapture.Format
	failErr error
	reads   int
	closed  atomic.Bool
}

func (s *failThenRecoverStream) Format() audiocapture.Format { return s.format }
func (s *failThenRecoverStream) Close() error {
	s.closed.Store(true)
	return nil
}
func (s *failThenRecoverStream) Read(dst []float32) (int, error) {
	if s.closed.Load() {
		return 0, io.EOF
	}
	if s.failErr != nil {
		return 0, s.failErr
	}
	if s.reads >= 4 {
		time.Sleep(5 * time.Millisecond)
		return 0, io.EOF
	}
	n := min(len(dst), 320)
	for i := 0; i < n; i++ {
		dst[i] = 0.2
	}
	s.reads++
	return n, nil
}

func TestV051Batch1MicTransientErrorClassification(t *testing.T) {
	for _, err := range []error{
		errors.New("wasapi: AUDCLNT_E_DEVICE_INVALIDATED"),
		errors.New("audio device_invalidated after bluetooth switch"),
		errors.New("ALSA buffer underrun"),
		errors.New("buffer overrun detected"),
	} {
		if !isRecoverableAudioTransientErr(err) {
			t.Fatalf("expected %q to be classified recoverable", err)
		}
	}
	for _, err := range []error{
		errors.New("permission denied for microphone"),
		errors.New("E_ACCESSDENIED"),
		errors.New("generic stream failure"),
		ErrDisallowedAudioDevice,
		ErrMicClosed,
	} {
		if isRecoverableAudioTransientErr(err) {
			t.Fatalf("expected %q NOT to be classified recoverable", err)
		}
	}
}

func TestV051Batch1MicTransientReconnectRecoversCleanly(t *testing.T) {
	var opens atomic.Int32
	var terminalErrs atomic.Int32
	backend := audiocapture.NewFakeBackend(
		[]audiocapture.Device{{ID: "bt-mic", Name: "BT Mic", Kind: audiocapture.KindMicrophone, Channels: 1, SampleRate: 16000, IsDefault: true}},
		func(req audiocapture.StreamRequest) (audiocapture.Stream, error) {
			n := opens.Add(1)
			if n == 1 {
				return &failThenRecoverStream{
					format:  audiocapture.PresetSpeech,
					failErr: errors.New("wasapi: AUDCLNT_E_DEVICE_INVALIDATED"),
				}, nil
			}
			return &failThenRecoverStream{format: audiocapture.PresetSpeech}, nil
		},
	)

	mc, err := NewMicCapturer(MicOptions{
		DeviceID:         "bt-mic",
		SampleRate:       16000,
		FrameDuration:    20 * time.Millisecond,
		Backend:          backend,
		RecoveryBackoffs: []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 15 * time.Millisecond},
		OnError: func(error) {
			terminalErrs.Add(1)
		},
	})
	if err != nil {
		t.Fatalf("NewMicCapturer: %v", err)
	}
	defer mc.Close()

	if err := mc.Start(7); err != nil {
		t.Fatalf("Start: %v", err)
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		st := mc.Stats()
		if st.RecoveredCount >= 1 && st.EmittedFrames >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := mc.Stats()
	if st.RecoveredCount < 1 {
		t.Fatalf("expected RecoveredCount>=1 after WASAPI transient error, got %+v", st)
	}
	if terminalErrs.Load() != 0 {
		t.Fatalf("expected 0 terminal errors on successful recovery, got %d", terminalErrs.Load())
	}
}

func TestV051Batch1MicAbortAndLeaseGateCancelRecovery(t *testing.T) {
	t.Run("stop_and_commit_cancels_inflight_backoff", func(t *testing.T) {
		var opens atomic.Int32
		backend := audiocapture.NewFakeBackend(
			[]audiocapture.Device{{ID: "bt-mic", Name: "BT Mic", Kind: audiocapture.KindMicrophone, Channels: 1, SampleRate: 16000, IsDefault: true}},
			func(req audiocapture.StreamRequest) (audiocapture.Stream, error) {
				opens.Add(1)
				return &failThenRecoverStream{
					format:  audiocapture.PresetSpeech,
					failErr: errors.New("wasapi: AUDCLNT_E_DEVICE_INVALIDATED"),
				}, nil
			},
		)
		mc, err := NewMicCapturer(MicOptions{
			DeviceID:         "bt-mic",
			SampleRate:       16000,
			FrameDuration:    20 * time.Millisecond,
			Backend:          backend,
			RecoveryBackoffs: []time.Duration{120 * time.Millisecond, 200 * time.Millisecond},
		})
		if err != nil {
			t.Fatalf("NewMicCapturer: %v", err)
		}
		defer mc.Close()
		if err := mc.Start(11); err != nil {
			t.Fatalf("Start: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
		// StopAndCommit MUST invalidate startGen and cancel pending reconnect so it never reopens!
		_, _ = mc.StopAndCommit()
		time.Sleep(160 * time.Millisecond)
		if opens.Load() != 1 {
			t.Fatalf("expected StopAndCommit to cancel backoff reconnect (opens=1), got opens=%d", opens.Load())
		}
	})

	t.Run("should_continue_recovery_gate_blocks_revival", func(t *testing.T) {
		var opens atomic.Int32
		var allow atomic.Bool
		allow.Store(false)
		backend := audiocapture.NewFakeBackend(
			[]audiocapture.Device{{ID: "bt-mic", Name: "BT Mic", Kind: audiocapture.KindMicrophone, Channels: 1, SampleRate: 16000, IsDefault: true}},
			func(req audiocapture.StreamRequest) (audiocapture.Stream, error) {
				opens.Add(1)
				return &failThenRecoverStream{
					format:  audiocapture.PresetSpeech,
					failErr: errors.New("wasapi: AUDCLNT_E_DEVICE_INVALIDATED"),
				}, nil
			},
		)
		mc, err := NewMicCapturer(MicOptions{
			DeviceID:               "bt-mic",
			SampleRate:             16000,
			FrameDuration:          20 * time.Millisecond,
			Backend:                backend,
			RecoveryBackoffs:       []time.Duration{5 * time.Millisecond},
			ShouldContinueRecovery: func(uint64) bool { return allow.Load() },
		})
		if err != nil {
			t.Fatalf("NewMicCapturer: %v", err)
		}
		defer mc.Close()
		if err := mc.Start(12); err != nil {
			t.Fatalf("Start: %v", err)
		}
		time.Sleep(40 * time.Millisecond)
		mc.WaitCallbacks()
		if opens.Load() != 1 {
			t.Fatalf("expected ShouldContinueRecovery=false to block reconnect, got opens=%d", opens.Load())
		}
	})
}
