package uui

import "testing"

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
	if got := resolveScale(0, ""); got != 1 {
		t.Fatalf("resolveScale fallback = %v, want 1", got)
	}
}
