package driver

import (
	"strings"
	"testing"
)

func TestAtspiElements(t *testing.T) {
	els := atspiElements([]atspiNode{
		{Role: "push button", Name: " Send ", X: 900, Y: 500, W: 120, H: 40},
		{Role: "password text", Name: "Password", Value: "hunter2", X: 0, Y: 0, W: 200, H: 20},
		{Role: "push button", Name: "off screen", X: 5000, Y: 10, W: 10, H: 10},
		{Role: "push button", Name: "no size"},
	}, 1920, 1080, true)
	if len(els) != 2 {
		t.Fatalf("got %d elements, want 2: %+v", len(els), els)
	}
	if e := els[0]; e.Label != "Send" || e.X != 500 || e.Y != 481 || e.ID != 1 {
		t.Errorf("button = %+v", e)
	}
	if e := els[1]; !e.Redacted || e.Value != "" {
		t.Errorf("password field = %+v", e)
	}
	if got := atspiElements([]atspiNode{{W: 1, H: 1}}, 0, 0, true); got != nil {
		t.Errorf("elements on a screen without a size: %+v", got)
	}
}

func TestAtspiAction(t *testing.T) {
	for names, want := range map[string]int{
		"click": 0, "Press": 0, "focus,press": 1, "showContextMenu,doDefault": 1, "Activate,click": 1,
		"": -1, "delete row": -1, "showContextMenu": -1,
	} {
		if got := atspiAction(strings.Split(names, ",")); got != want {
			t.Errorf("atspiAction(%q) = %d, want %d", names, got, want)
		}
	}
}
