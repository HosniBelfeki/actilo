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

func TestSameControl(t *testing.T) {
	a := Element{Role: "button", Label: "Delete", ref: ":1.2/a"}
	b := Element{Role: "button", Label: "Delete", ref: ":1.2/b"}
	if same, known := a.SameControl(b); same || !known {
		t.Error("two buttons with one name were taken for the same")
	}
	if same, _ := a.SameControl(a); !same {
		t.Error("a control is not the same as itself")
	}
	if _, known := a.SameControl(Element{Role: "button", Label: "Delete"}); known {
		t.Error("claims to know a control without a name")
	}
}

func TestClickElementNeedsAPlace(t *testing.T) {
	if err := ClickElement(context.Background(), NewMockDriver(), Element{ID: 1, NoPosition: true}, 0, 0); err == nil {
		t.Error("clicked at an unknown position")
	}
}
