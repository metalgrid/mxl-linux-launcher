package uui

import "testing"

// TestAppendText covers the multi-byte append path: "abc" + "dé" must yield
// "abcdé" intact (no truncation, no mojibake).
func TestAppendText(t *testing.T) {
	ti := &TextInput{Text: "abc"}
	appendText(ti, "dé")
	if want := "abcdé"; ti.Text != want {
		t.Fatalf("appendText: got %q want %q", ti.Text, want)
	}
	// Appending empty is a no-op (guards the early return).
	before := ti.Text
	appendText(ti, "")
	if ti.Text != before {
		t.Fatalf("appendText empty: got %q want %q", ti.Text, before)
	}
}

// TestBackspaceRune ensures one keystroke drops exactly one Unicode code point,
// not one byte: "café" -> "caf" (é is two UTF-8 bytes) -> "ca" -> "c" -> "".
func TestBackspaceRune(t *testing.T) {
	ti := &TextInput{Text: "café"}
	backspaceRune(ti)
	if want := "caf"; ti.Text != want {
		t.Fatalf("backspaceRune dropped more than one rune: got %q want %q", ti.Text, want)
	}
	backspaceRune(ti)
	if want := "ca"; ti.Text != want {
		t.Fatalf("backspaceRune ASCII: got %q want %q", ti.Text, want)
	}
	backspaceRune(ti)
	backspaceRune(ti)
	if ti.Text != "" {
		t.Fatalf("backspaceRune to empty: got %q want %q", ti.Text, "")
	}
	// Empty must stay empty (no underflow panic).
	backspaceRune(ti)
	if ti.Text != "" {
		t.Fatalf("backspaceRune on empty should be no-op: got %q", ti.Text)
	}
}
