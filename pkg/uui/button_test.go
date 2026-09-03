package uui

import (
	"testing"
	"unsafe"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func mouseButtonEvent(eventType sdl.EventType, button uint8, x, y float32) sdl.Event {
	var event sdl.Event
	*(*sdl.MouseButtonEvent)(unsafe.Pointer(&event)) = sdl.MouseButtonEvent{
		CommonEvent: sdl.CommonEvent{Type: eventType},
		Button:      button,
		Down:        eventType == sdl.EventMouseButtonDown,
		X:           x,
		Y:           y,
	}
	return event
}

func mouseMotionEvent(x, y float32) sdl.Event {
	var event sdl.Event
	*(*sdl.MouseMotionEvent)(unsafe.Pointer(&event)) = sdl.MouseMotionEvent{
		CommonEvent: sdl.CommonEvent{Type: sdl.EventMouseMotion},
		X:           x,
		Y:           y,
	}
	return event
}

func TestNewIconButtonUsesLogicalIconSize(t *testing.T) {
	button := NewIconButton(nil, 10, 20, 44, 46)
	if button.IconW != 44 || button.IconH != 46 {
		t.Fatalf("icon size = %dx%d, want 44x46", button.IconW, button.IconH)
	}
	if got := button.Rect; got != (sdl.Rect{X: 10, Y: 20, W: 44, H: 46}) {
		t.Fatalf("button rect = %+v", got)
	}
}

func TestButtonPressedLifecycle(t *testing.T) {
	clicks := 0
	button := &Button{
		Rect:    sdl.Rect{X: 10, Y: 20, W: 100, H: 30},
		OnClick: func() { clicks++ },
	}

	button.Handle(mouseButtonEvent(sdl.EventMouseButtonDown, uint8(sdl.ButtonLeft), 20, 25))
	if !button.pressed || !button.hover {
		t.Fatalf("mouse down state = pressed %v, hover %v; want both true", button.pressed, button.hover)
	}

	button.Handle(mouseMotionEvent(200, 200))
	if !button.pressed || button.hover {
		t.Fatalf("outside drag state = pressed %v, hover %v; want true, false", button.pressed, button.hover)
	}
	button.Handle(mouseMotionEvent(20, 25))
	if !button.pressed || !button.hover {
		t.Fatalf("inside drag state = pressed %v, hover %v; want both true", button.pressed, button.hover)
	}

	button.Handle(mouseButtonEvent(sdl.EventMouseButtonUp, uint8(sdl.ButtonLeft), 20, 25))
	if button.pressed || !button.hover {
		t.Fatalf("mouse up state = pressed %v, hover %v; want false, true", button.pressed, button.hover)
	}
	if clicks != 1 {
		t.Fatalf("click count = %d, want 1", clicks)
	}
}

func TestButtonCancelsClickReleasedOutside(t *testing.T) {
	clicks := 0
	button := &Button{
		Rect:    sdl.Rect{X: 10, Y: 20, W: 100, H: 30},
		OnClick: func() { clicks++ },
	}

	button.Handle(mouseButtonEvent(sdl.EventMouseButtonDown, uint8(sdl.ButtonLeft), 20, 25))
	button.Handle(mouseButtonEvent(sdl.EventMouseButtonUp, uint8(sdl.ButtonLeft), 200, 200))
	if button.pressed || button.hover {
		t.Fatalf("cancelled state = pressed %v, hover %v; want both false", button.pressed, button.hover)
	}
	if clicks != 0 {
		t.Fatalf("click count = %d, want 0", clicks)
	}

	button.Handle(mouseButtonEvent(sdl.EventMouseButtonUp, uint8(sdl.ButtonLeft), 20, 25))
	if clicks != 0 {
		t.Fatalf("unarmed mouse up fired click; count = %d", clicks)
	}
}
