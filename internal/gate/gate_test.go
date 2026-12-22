package gate

import (
	"context"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/decide"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/safety"
)

var screen = []driver.Element{
	{ID: 1, Role: "Window", Label: "Send feedback", X: 500, Y: 500, Width: 1000, Height: 1000},
	{ID: 2, Role: "Button", Label: "Send", X: 200, Y: 200, Width: 100, Height: 40},
	{ID: 3, Role: "Text", Label: "arrow", X: 200, Y: 200, Width: 10, Height: 10},
	{ID: 4, Role: "Button", Label: "Bar chart", X: 400, Y: 200, Width: 100, Height: 40},
	{ID: 5, Role: "Button", Label: "Supprimer", X: 600, Y: 200, Width: 100, Height: 40},
	{ID: 6, Role: "Button", Label: "Payment - Pay now", X: 800, Y: 200, Width: 100, Height: 40},
}

func TestClicksAreJudgedByWhatTheyLandOn(t *testing.T) {
	for line, wantConfirm := range map[string]bool{
		"click 200,200":       true, // the text inside the Send button
		"click 240,215":       true,
		"doubleclick 200,200": true,
		"click 400,200":       false,
		"click 600,200":       true, // French, from the decision lane
		"click 800,200":       true,
		"click_element 2":     true,
		"click_element 4":     false,
		"click_element 5":     true,
	} {
		cmd, err := dsl.ParseLine(line)
		if err != nil {
			t.Fatalf("ParseLine(%q): %v", line, err)
		}
		res := Check(context.Background(), safety.DefaultPolicy(false), nil, cmd, screen)
		if res.NeedsConfirm != wantConfirm {
			t.Errorf("%q: confirm = %v (%s), want %v", line, res.NeedsConfirm, res.Reason, wantConfirm)
		}
	}
}

func TestLaneNeverLoosensThePolicy(t *testing.T) {
	cmd := dsl.Command{Kind: dsl.CmdURL, Text: "file:///etc/passwd"}
	if res := Check(context.Background(), safety.DefaultPolicy(false), decide.NewLocal(), cmd, nil); !res.Blocked {
		t.Fatalf("got %+v, want blocked", res)
	}
	cmd = dsl.Command{Kind: dsl.CmdClick, X: 900, Y: 900}
	if res := Check(context.Background(), safety.DefaultPolicy(true), nil, cmd, nil); !res.NeedsConfirm {
		t.Fatal("confirm-all must still ask for a click on an unnamed spot")
	}
}
