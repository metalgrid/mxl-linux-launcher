package uui

import (
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func TestPointerAtTraversesLayout(t *testing.T) {
	button := &Button{
		Rect:    sdl.Rect{X: 10, Y: 20, W: 100, H: 30},
		OnClick: func() {},
	}
	row := NewRow().Add(button, 0)

	if !PointerAt(row, 20, 25) {
		t.Fatal("clickable button should request the pointer cursor")
	}
	if PointerAt(row, 200, 25) {
		t.Fatal("position outside the button should not request the pointer cursor")
	}

	button.OnClick = nil
	if PointerAt(row, 20, 25) {
		t.Fatal("disabled button should not request the pointer cursor")
	}
}

func TestPopupPointerAtDoesNotLeakOutsidePanel(t *testing.T) {
	button := &Button{
		Rect:    sdl.Rect{X: 10, Y: 10, W: 30, H: 30},
		OnClick: func() {},
	}
	popup := &Popup{
		Panel:    sdl.Rect{X: 20, Y: 20, W: 100, H: 100},
		Children: []Widget{button},
	}

	if PointerAt(popup, 15, 15) {
		t.Fatal("popup child outside the panel must not activate the pointer cursor")
	}
}

func TestHalfCursorGeometry(t *testing.T) {
	tests := []struct {
		name               string
		width, height      int32
		hotX, hotY         int32
		wantW, wantH       int32
		wantHotX, wantHotY int32
	}{
		{"d2r cursor", 72, 72, 4, 11, 36, 36, 2, 5},
		{"minimum dimensions", 1, 1, 0, 0, 1, 1, 0, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			width, height, hotX, hotY := halfCursorGeometry(tt.width, tt.height, tt.hotX, tt.hotY)
			if width != tt.wantW || height != tt.wantH || hotX != tt.wantHotX || hotY != tt.wantHotY {
				t.Errorf("halfCursorGeometry(%d, %d, %d, %d) = (%d, %d, %d, %d), want (%d, %d, %d, %d)",
					tt.width, tt.height, tt.hotX, tt.hotY, width, height, hotX, hotY,
					tt.wantW, tt.wantH, tt.wantHotX, tt.wantHotY)
			}
		})
	}
}
