package audio

import (
	"encoding/binary"
	"math"
	"testing"
)

func putS16(b []byte, v int16) {
	binary.LittleEndian.PutUint16(b, uint16(v))
}

func TestApplyGainAndLimiter(t *testing.T) {
	// Test modest signal boost (2.5x) without clipping
	pcm := make([]byte, 4)
	putS16(pcm[0:2], 2000)
	putS16(pcm[2:4], -2000)
	db := applyGainAndLimiter(pcm, 2.5)
	s0 := int16(binary.LittleEndian.Uint16(pcm[0:2]))
	s1 := int16(binary.LittleEndian.Uint16(pcm[2:4]))
	if math.Abs(float64(s0-5000)) > 2 || math.Abs(float64(s1+5000)) > 2 {
		t.Fatalf("expected ~±5000, got %d, %d", s0, s1)
	}
	if db < -20 || db > -12 {
		t.Fatalf("unexpected dB for ±5000: %d", db)
	}

	// Test hot signal soft-limited cleanly below full scale (no wraparound)
	hot := make([]byte, 4)
	putS16(hot[0:2], 25000)
	putS16(hot[2:4], -25000)
	_ = applyGainAndLimiter(hot, 4.0)
	h0 := int16(binary.LittleEndian.Uint16(hot[0:2]))
	h1 := int16(binary.LittleEndian.Uint16(hot[2:4]))
	if h0 < 28000 || h0 > 32767 || h1 > -28000 || h1 < -32768 {
		t.Fatalf("soft limiter out of bounds: %d, %d", h0, h1)
	}
}
