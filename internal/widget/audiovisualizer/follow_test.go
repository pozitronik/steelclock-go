package audiovisualizer

import (
	"reflect"
	"testing"
	"time"
)

func TestAppendFrames_ChannelLayouts(t *testing.T) {
	// 7.1 (SteelSeries Sonar's virtual outputs): FL FR C LFE BL BR SL SR per frame.
	surround := []float32{
		0.1, 0.2, 9, 9, 9, 9, 9, 9,
		0.3, 0.4, 9, 9, 9, 9, 9, 9,
	}
	l, r := appendFrames(nil, nil, surround, 2, 8, false)
	if !reflect.DeepEqual(l, []float32{0.1, 0.3}) || !reflect.DeepEqual(r, []float32{0.2, 0.4}) {
		t.Errorf("7.1: got left %v right %v, want the front left and right of each frame", l, r)
	}

	l, r = appendFrames(nil, nil, []float32{0.1, 0.2, 0.3, 0.4}, 2, 2, false)
	if !reflect.DeepEqual(l, []float32{0.1, 0.3}) || !reflect.DeepEqual(r, []float32{0.2, 0.4}) {
		t.Errorf("stereo: got left %v right %v", l, r)
	}

	l, r = appendFrames(nil, nil, []float32{0.5, -0.5}, 2, 1, false)
	if !reflect.DeepEqual(l, []float32{0.5, -0.5}) || !reflect.DeepEqual(r, l) {
		t.Errorf("mono: got left %v right %v, want the same samples on both sides", l, r)
	}

	// A silent packet: its data is not read (nil here), one zero per frame is appended.
	l, r = appendFrames([]float32{0.7}, []float32{0.8}, nil, 2, 8, true)
	if !reflect.DeepEqual(l, []float32{0.7, 0, 0}) || !reflect.DeepEqual(r, []float32{0.8, 0, 0}) {
		t.Errorf("silent packet: got left %v right %v, want zeros appended", l, r)
	}

	l, r = appendFrames(nil, nil, []float32{0.1, 0.2, 0.3}, 2, 2, false)
	if len(l) != 1 || len(r) != 1 {
		t.Errorf("a partial frame must be dropped: got %d / %d samples", len(l), len(r))
	}
	if l, r = appendFrames(nil, nil, []float32{0.1}, 1, 0, false); l != nil || r != nil {
		t.Errorf("0 channels: got %v %v", l, r)
	}
}

func TestIsSilent(t *testing.T) {
	if !isSilent([]float32{0, 0.0005, -0.0009}, nil) {
		t.Error("samples under -60 dBFS are silence")
	}
	if isSilent([]float32{0}, []float32{0, -0.2}) {
		t.Error("a sample on either side is sound")
	}
}

func TestLoudest(t *testing.T) {
	// Peaks measured on a PC with Sonar while music played: the default output (Sonar - Gaming) silent, the music on
	// Sonar - Media and the headphones.
	peaks := []float32{0, 0, 0, 0, 0, 0, 0, 0.408, 0, 0, 0, 0.424, 0}
	if got := loudest(peaks); got != 11 {
		t.Errorf("loudest = %d, want 11", got)
	}
	if got := loudest([]float32{0.005, 0, 0.009}); got != -1 {
		t.Errorf("nothing over -40 dBFS: loudest = %d, want -1", got)
	}
	if got := loudest(nil); got != -1 {
		t.Errorf("no output: loudest = %d, want -1", got)
	}
}

func TestFollower_LooksOnlyAfterSilence(t *testing.T) {
	var f follower
	t0 := time.Unix(1000, 0)
	at := func(d time.Duration) time.Time { return t0.Add(d) }

	if f.observe(true, at(0)) || f.observe(true, at(time.Second)) {
		t.Fatal("must not look before followAfter of silence")
	}
	if !f.observe(true, at(followAfter)) {
		t.Fatal("must look once the capture was silent for followAfter")
	}
	if f.observe(true, at(followAfter+lookEvery/2)) {
		t.Fatal("must not look again before lookEvery")
	}
	if !f.observe(true, at(followAfter+lookEvery)) {
		t.Fatal("must look again after lookEvery while still silent")
	}
	// Sound resets the silence: the next silence waits followAfter again.
	if f.observe(false, at(10*time.Second)) {
		t.Fatal("sound never asks for a look")
	}
	// The new silence starts at the first silent read (11 s).
	if f.observe(true, at(11*time.Second)) || f.observe(true, at(11*time.Second+followAfter-time.Millisecond)) {
		t.Fatal("silence after sound must wait followAfter again")
	}
	if !f.observe(true, at(11*time.Second+followAfter)) {
		t.Fatal("must look after the new silence lasted followAfter")
	}
}
