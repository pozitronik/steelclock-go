package audiovisualizer

import "time"

// The Windows capture reads every channel layout of the output's mix format and follows the output that actually
// plays. These helpers hold no Windows code, so they are tested on every platform.

const (
	// silentSample: a captured packet whose samples all stay below this (-60 dBFS) counts as silence.
	silentSample = 0.001
	// playingPeak: an output whose peak meter reaches this (-40 dBFS) plays something.
	playingPeak = 0.01
	// followAfter: how long the captured output must stay silent before the others are looked at.
	followAfter = 1500 * time.Millisecond
	// lookEvery: the outputs' meters are read at most this often while the capture stays silent.
	lookEvery = time.Second
)

// appendFrames appends the front left and right samples of `frames` interleaved float32 frames of `channels`
// channels (mono is copied to both sides). A packet Windows flags as silent is appended as zeros without reading
// `data`: its content must be ignored. Frames `data` does not hold completely are dropped.
func appendFrames(left, right, data []float32, frames, channels int, silent bool) ([]float32, []float32) {
	if channels < 1 || frames < 1 {
		return left, right
	}
	if silent {
		for range frames {
			left = append(left, 0)
			right = append(right, 0)
		}
		return left, right
	}
	for i := 0; i < frames && (i+1)*channels <= len(data); i++ {
		l := data[i*channels]
		r := l
		if channels > 1 {
			r = data[i*channels+1]
		}
		left = append(left, l)
		right = append(right, r)
	}
	return left, right
}

// isSilent reports whether no sample of the packet reaches silentSample.
func isSilent(samples ...[]float32) bool {
	for _, s := range samples {
		for _, v := range s {
			if v >= silentSample || v <= -silentSample {
				return false
			}
		}
	}
	return true
}

// loudest returns the index of the output with the highest peak, or -1 when none reaches playingPeak.
func loudest(peaks []float32) int {
	best := -1
	for i, p := range peaks {
		if p >= playingPeak && (best < 0 || p > peaks[best]) {
			best = i
		}
	}
	return best
}

// follower decides when to look for another output: after followAfter of silence on the captured one, then at
// most every lookEvery while it stays silent. Sound on the captured output resets it.
type follower struct {
	silentSince time.Time
	lastLook    time.Time
}

// observe records one read of the capture and reports whether the other outputs should be looked at now.
func (f *follower) observe(silent bool, now time.Time) bool {
	if !silent {
		f.silentSince = time.Time{}
		return false
	}
	if f.silentSince.IsZero() {
		f.silentSince = now
	}
	if now.Sub(f.silentSince) < followAfter || now.Sub(f.lastLook) < lookEvery {
		return false
	}
	f.lastLook = now
	return true
}
