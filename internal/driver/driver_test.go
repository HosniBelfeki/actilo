package driver

import (
	"context"
	"testing"
)

func TestMockDriverInteractiveStateAndRedaction(t *testing.T) {
	m := NewMockDriver()
	ctx := context.Background()

	elems, err := m.Elements(ctx, true)
	if err != nil {
		t.Fatalf("Elements() error = %v", err)
	}
	foundRedacted := false
	for _, el := range elems {
		if el.Role == "PasswordField" {
			if !el.Redacted || el.Value != "[REDACTED]" {
				t.Fatalf("password field was not redacted: %+v", el)
			}
			foundRedacted = true
		}
	}
	if !foundRedacted {
		t.Fatal("expected PasswordField in mock elements")
	}

	// Click Bar Chart button (90..230, 560..610)
	if err := m.Click(ctx, 150, 585, "left", 1); err != nil {
		t.Fatalf("Click() error = %v", err)
	}
	if m.StateSnapshot()["chart_type"] != "bar" {
		t.Fatalf("expected chart_type=bar, got %v", m.StateSnapshot()["chart_type"])
	}

	img, err := m.Capture(ctx)
	if err != nil || img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 720 {
		t.Fatalf("Capture() unexpected: err=%v bounds=%v", err, img.Bounds())
	}
}
