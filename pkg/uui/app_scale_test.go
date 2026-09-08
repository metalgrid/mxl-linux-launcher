package uui

import (
	"math"
	"testing"
)

func TestResolveScaleUsesMonitorPixelDensity(t *testing.T) {
	if got := resolveScale(1.67, ""); got != 1.67 {
		t.Fatalf("resolveScale(1.67) = %v, want 1.67", got)
	}
	if got := resolveScale(1, ""); got != 1 {
		t.Fatalf("resolveScale(1) = %v, want 1", got)
	}
}

func TestResolveScaleOverride(t *testing.T) {
	if got := resolveScale(1.67, "1.25"); got != 1.25 {
		t.Fatalf("resolveScale override = %v, want 1.25", got)
	}
}

func TestResolveScaleFallsBackForInvalidDensity(t *testing.T) {
	for _, density := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1))} {
		if got := resolveScale(density, ""); got != 1 {
			t.Fatalf("resolveScale(%v) = %v, want 1", density, got)
		}
	}
}

func TestResolveScaleRejectsInvalidOverride(t *testing.T) {
	for _, override := range []string{"0", "-1", "NaN", "+Inf", "1e100", "invalid"} {
		if got := resolveScale(1.5, override); got != 1.5 {
			t.Fatalf("resolveScale override %q = %v, want 1.5", override, got)
		}
	}
}
