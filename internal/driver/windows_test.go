//go:build windows

package driver

import (
	"context"
	"errors"
	"testing"
)

// A stopped run must not reach the keyboard at all. The context is cancelled
// before each call, so this test sends no input to the computer running it.
func TestWindowsKeyboardRefusesCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := &WindowsDriver{heldKeys: map[uint16]bool{}, presence: newWindowsPresence()}

	for name, call := range map[string]func() error{
		"TypeText": func() error { return w.TypeText(ctx, "a") },
		"PressKey": func() error { return w.PressKey(ctx, "shift", 1) },
		"HoldKey":  func() error { return w.HoldKey(ctx, "shift") },
	} {
		if err := call(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: got %v, want context.Canceled", name, err)
		}
	}
	if len(w.heldKeys) != 0 {
		t.Errorf("keys still held after a cancelled HoldKey: %v", w.heldKeys)
	}
}
