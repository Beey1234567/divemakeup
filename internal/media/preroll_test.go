package media

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func makeTonePCM16(samples int, amp float64) []byte {
	out := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		v := int16(amp * 32767.0 * math.Sin(2*math.Pi*440*float64(i)/16000.0))
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(v))
	}
	return out
}

func TestV051Batch4SleepWakePreRollZeroDuplicatesAndZeroDrop(t *testing.T) {
	// 1. PreRollRing rounds non-20ms multiple UP (410ms -> 21 frames); 0ms disables pre-roll.
	if got := NewPreRollRing(410).Capacity(); got != 21 {
		t.Fatalf("expected ceil(410/20)=21 frames, got %d", got)
	}
	if got := NewPreRollRing(0).Capacity(); got != 0 {
		t.Fatalf("expected 0 capacity for PreRollMillis=0, got %d", got)
	}

	ctrl := NewSleepWakeController(SleepWakeConfig{
		PreRollMillis: 100, // 5 frames
		WakeMinFrames: 6,   // 120ms wake confirmation
	})
	now := time.Now()
	if !ctrl.EnterSleep(now) {
		t.Fatal("expected EnterSleep to succeed from VoiceAwake")
	}

	quiet := makeTonePCM16(320, 0.005)
	loud := makeTonePCM16(320, 0.25)

	// Feed 10 ambient quiet frames (only latest 5 retained in preRoll).
	for i := 0; i < 10; i++ {
		act := ctrl.Feed(quiet, now.Add(time.Duration(i)*20*time.Millisecond))
		if act.WokeUp {
			t.Fatalf("unexpected wake on quiet frame %d", i)
		}
	}

	// Feed a short 3-frame clap (< WakeMinFrames=6) followed by quiet -> MUST NOT wake!
	for i := 0; i < 3; i++ {
		act := ctrl.Feed(loud, now)
		if act.WokeUp {
			t.Fatalf("unexpected wake on transient clap frame %d", i)
		}
	}
	if act := ctrl.Feed(quiet, now); act.WokeUp || ctrl.State() != VoiceSleeping {
		t.Fatalf("expected controller to remain sleeping after transient burst, state=%v", ctrl.State())
	}

	// Now simulate remote WS idle disconnect while sleeping -> VoiceSleepDisconnected.
	if !ctrl.MarkSleepDisconnected(2) {
		t.Fatal("expected MarkSleepDisconnected to succeed from VoiceSleeping")
	}
	if ctrl.State() != VoiceSleepDisconnected {
		t.Fatalf("expected VoiceSleepDisconnected, got %v", ctrl.State())
	}

	// Feed 6 consecutive loud speech frames -> MUST wake on frame 6 with NeedsReconnect=true,
	// strictly ascending Seq, zero duplicates, and full 5 preRoll + 6 wake = 11 frames!
	var wakeAct SleepWakeAction
	for i := 0; i < 6; i++ {
		wakeAct = ctrl.Feed(loud, now)
		if i < 5 && wakeAct.WokeUp {
			t.Fatalf("woke prematurely at frame %d", i+1)
		}
	}
	if !wakeAct.WokeUp || !wakeAct.NeedsReconnect || ctrl.State() != VoiceAwake {
		t.Fatalf("expected wake with NeedsReconnect=true, got %+v state=%v", wakeAct, ctrl.State())
	}
	if len(wakeAct.MergedFrames) != 11 {
		t.Fatalf("expected 5 preRoll + 6 wake = 11 merged frames, got %d", len(wakeAct.MergedFrames))
	}
	for i := 1; i < len(wakeAct.MergedFrames); i++ {
		prev := wakeAct.MergedFrames[i-1].Seq
		cur := wakeAct.MergedFrames[i].Seq
		if cur != prev+1 {
			t.Fatalf("non-contiguous or duplicate Seq at idx %d: prev=%d cur=%d", i, prev, cur)
		}
	}

	// Clear zeroes owned mutable buffers safely.
	ctrl.EnterSleep(now)
	ctrl.Feed(quiet, now)
	ctrl.Clear()
	if ctrl.State() != VoiceAwake {
		t.Fatalf("expected Clear to return to VoiceAwake, got %v", ctrl.State())
	}
}
