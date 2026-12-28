package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func TestEngineRunWithSafetyConfirmGate(t *testing.T) {
	cfg := config.Default()
	cfg.TraceDir = t.TempDir()
	cfg.SettleTimeout = 80 * time.Millisecond
	cfg.ConfirmTimeout = 2 * time.Second

	drv := driver.NewMockDriver()
	brain := provider.NewScriptedMockBrain([][]string{
		{"click_element 5", "type Hello team", "click_element 6", "done Sent"},
	})
	eng := NewEngine(cfg, drv, brain)

	evCh, unsub := eng.Subscribe()
	defer unsub()

	// Approve the Send button when safety gate pauses
	go func() {
		for ev := range evCh {
			if ev.Type == "confirm_request" {
				eng.ResolveConfirm(ev.ConfirmID, true)
			}
		}
	}()

	res, err := eng.Run(context.Background(), "send email")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.State != StateCompleted || res.ActionsRun != 3 {
		t.Fatalf("unexpected RunResult: %+v", res)
	}
	if drv.StateSnapshot()["mail_sent"] != true {
		t.Fatal("expected mail_sent=true after user approved confirm gate")
	}
}

func TestEngineMidFlightSteerCancelsPendingStep(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 60 * time.Millisecond

	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	eng := NewEngine(cfg, drv, brain)

	evCh, unsub := eng.Subscribe()
	defer unsub()

	// Wait for click_element 1 (Bar Chart) then steer mid-flight to "right"
	go func() {
		for ev := range evCh {
			if ev.Type == "action" && strings.Contains(ev.Command, "click_element 1") {
				eng.Steer("Actually put the legend on the right")
				return
			}
		}
	}()

	res, err := eng.Run(context.Background(), "Switch to bar chart and put the legend below")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.State != StateCompleted {
		t.Fatalf("expected completed state, got %s", res.State)
	}
	snap := drv.StateSnapshot()
	if snap["chart_type"] != "bar" || snap["legend_pos"] != "right" {
		t.Fatalf("mid-flight steer failed; state = %+v", snap)
	}
}

func TestEngineMouseTakeoverStopsRun(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 50 * time.Millisecond
	cfg.MouseTakeoverPx = 30

	drv := driver.NewMockDriver()
	brain := provider.NewScriptedMockBrain([][]string{
		{"move 200,200 fast", "wait 600", "click_element 1", "done Should not reach"},
	})
	eng := NewEngine(cfg, drv, brain)

	evCh, unsub := eng.Subscribe()
	defer unsub()

	go func() {
		for ev := range evCh {
			if ev.Type == "action" && strings.HasPrefix(ev.Command, "move ") {
				drv.SimulateUserMouseMove(900, 600)
				return
			}
		}
	}()

	res, _ := eng.Run(context.Background(), "long task")
	if res.State != StateStopped {
		t.Fatalf("expected StateStopped on user mouse takeover, got %s", res.State)
	}
}

func TestEngineGuideModeBlocksMutatingAction(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 40 * time.Millisecond

	drv := driver.NewMockDriver()
	brain := provider.NewScriptedMockBrain([][]string{
		{"point 125,812 #38bdf8 : Here", "click_element 1", "done Guided"},
	})
	eng := NewEngine(cfg, drv, brain)
	eng.SetPreferences("guide", "balanced")

	res, err := eng.Run(context.Background(), "guide me")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.ActionsRun != 1 {
		t.Fatalf("expected only 1 non-mutating overlay action, got %d", res.ActionsRun)
	}
	if drv.StateSnapshot()["chart_type"] != "line" {
		t.Fatalf("expected chart_type unchanged in guide mode")
	}
}

// Scrolling at a point moves the pointer there. That is Actilo, not the user.
func TestScrollIsNotTakenForTheUser(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	brain := provider.NewScriptedMockBrain([][]string{
		{"click_element 1", "scroll 700,300 down 3", "wait 400", "done Scrolled"},
	})
	res, err := NewEngine(cfg, driver.NewMockDriver(), brain).Run(context.Background(), "scroll the page")
	if err != nil || res.State != StateCompleted {
		t.Fatalf("the run stopped itself: %+v %v", res, err)
	}
}
