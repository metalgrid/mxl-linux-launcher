package uui

import "testing"

// The footer is pinned to a fixed design-space margin above the card's bottom
// edge regardless of display scale. The old math subtracted the PHYSICAL
// footer height inside logical coordinates, so at scale 2 the footer floated
// roughly one text-height too high.
func TestCardFooterYAccountsScale(t *testing.T) {
	const (
		cardH       = int32(120)
		margin      = int32(14)
		footerHPhys = int32(40) // physical px of the rendered text
	)

	atScale := func(scale float32) int32 {
		return footerY(cardH, footerHPhys, scale)
	}

	wantY := cardH - int32(float32(footerHPhys)/2.0) - margin // scale 2: logical h = phys/2
	if got := atScale(2); got != wantY {
		t.Fatalf("footerY(2x) = %d, want %d", got, wantY)
	}
	if got := atScale(1); got != cardH-footerHPhys-margin {
		t.Fatalf("footerY(1x) = %d, want %d", got, cardH-footerHPhys-margin)
	}
}
