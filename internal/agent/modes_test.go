package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func history(drv *driver.MockDriver) []string {
	return drv.StateSnapshot()["history"].([]string)
}

func hasPrefix(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func TestDryRunNeverTouchesTheDesktop(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 40 * time.Millisecond
	drv := driver.NewMockDriver()
	brain := provider.NewScriptedMockBrain([][]string{
		{"click_element 1", "type Hello", "click_element 6", "done Planned"},
	})
	eng := NewEngine(cfg, drv, brain)
	eng.SetPreferences("dry-run", "")

	evCh, unsub := eng.Subscribe()
	defer unsub()
	previews := make(chan string, 8)
	go func() {
		for ev := range evCh {
			if ev.Type == "preview" {
				previews <- ev.Message
			}
			if ev.Type == "confirm_request" {
				t.Errorf("dry run must never wait for a confirmation")
			}
		}
	}()

	res, err := eng.Run(context.Background(), "make it a bar chart and send it")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.State != StateCompleted {
		t.Fatalf("state = %s", res.State)
	}
	snap := drv.StateSnapshot()
	if snap["chart_type"] != "line" || snap["mail_sent"] != false {
		t.Fatalf("dry run changed the desktop: %v", snap)
	}
	if hasPrefix(history(drv), "click(") || hasPrefix(history(drv), "type(") {
		t.Fatalf("dry run sent input: %v", history(drv))
	}
	got := 0
	sawAsk := false
	deadline := time.After(2 * time.Second)
collect:
	for got < 3 {
		select {
		case m := <-previews:
			got++
			if strings.HasPrefix(m, "Would ask first") {
				sawAsk = true
			}
		case <-deadline:
			break collect
		}
	}
	if got < 3 || !sawAsk {
		t.Fatalf("expected 3 previews incl. a would-ask, got %d (ask=%v)", got, sawAsk)
	}
}

func TestBackgroundRestoresPointer(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 40 * time.Millisecond
	drv := driver.NewMockDriver()
	before, _ := drv.CursorPosition(context.Background())
	brain := provider.NewScriptedMockBrain([][]string{
		{"move 100,100", "click_element 1", "done Bars"},
	})
	eng := NewEngine(cfg, drv, brain)
	eng.SetPreferences("background", "")

	if _, err := eng.Run(context.Background(), "bar chart please"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if drv.StateSnapshot()["chart_type"] != "bar" {
		t.Fatal("background mode should still act")
	}
	after, _ := drv.CursorPosition(context.Background())
	if after != before {
		t.Fatalf("pointer not restored: before %v after %v", before, after)
	}
	if hasPrefix(history(drv), "move(128,72)") {
		t.Fatal("pointer-only move must be skipped in background mode")
	}
}

func TestInstantShortcutSkipsTheModel(t *testing.T) {
	cfg := config.Default()
	drv := driver.NewMockDriver()
	// A brain that would fail the test if called.
	brain := provider.NewScriptedMockBrain([][]string{{"type SHOULD NOT RUN", "done no"}})
	eng := NewEngine(cfg, drv, brain)

	res, err := eng.Run(context.Background(), "new tab")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.State != StateCompleted || res.Summary != "Opened a new tab" {
		t.Fatalf("unexpected result %+v", res)
	}
	h := history(drv)
	if !hasPrefix(h, "press(ctrl+t") || hasPrefix(h, "type(") {
		t.Fatalf("unexpected history %v", h)
	}
}

func TestInstantCanBeDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.InstantShortcuts = false
	cfg.SettleTimeout = 40 * time.Millisecond
	drv := driver.NewMockDriver()
	brain := provider.NewScriptedMockBrain([][]string{{"press ctrl+n", "done Model ran"}})
	eng := NewEngine(cfg, drv, brain)
	res, err := eng.Run(context.Background(), "new tab")
	if err != nil || res.Summary != "Model ran" {
		t.Fatalf("expected the model path, got %+v %v", res, err)
	}
}

func TestRunScriptAsksAgain(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 40 * time.Millisecond
	cfg.ConfirmTimeout = 2 * time.Second
	drv := driver.NewMockDriver()
	eng := NewEngine(cfg, drv, provider.NewMockBrain())

	evCh, unsub := eng.Subscribe()
	defer unsub()
	asked := make(chan struct{}, 1)
	go func() {
		for ev := range evCh {
			if ev.Type == "confirm_request" {
				asked <- struct{}{}
				eng.ResolveConfirm(ev.ConfirmID, false)
			}
		}
	}()

	cmds, err := dsl.ParseBatch("click_element 1\nclick_element 6")
	if err != nil {
		t.Fatal(err)
	}
	res, err := eng.RunScript(context.Background(), "send-chart", cmds)
	if err == nil || res.State != StateError {
		t.Fatalf("denied step must end the routine, got %+v %v", res, err)
	}
	select {
	case <-asked:
	default:
		t.Fatal("routine replay must ask for confirmation again")
	}
	snap := drv.StateSnapshot()
	if snap["chart_type"] != "bar" || snap["mail_sent"] != false {
		t.Fatalf("unexpected state %v", snap)
	}
}

func TestLensFollowsTheRun(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 40 * time.Millisecond
	drv := driver.NewMockDriver()
	brain := provider.NewScriptedMockBrain([][]string{{"click_element 1", "click_element 6", "done Planned"}})
	eng := NewEngine(cfg, drv, brain)
	eng.SetPreferences("dry-run", "")

	if _, err := eng.Run(context.Background(), "make it bars and send it"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	lens := strings.Join(drv.StateSnapshot()["lens"].([]string), " | ")
	for _, want := range []string{"thinking:Planning", "dry_run:Would click “Bar Chart”", "dry_run:Would click “Send”", "done:Dry run: nothing changed"} {
		if !strings.Contains(lens, want) {
			t.Fatalf("lens states %q missing %q", lens, want)
		}
	}
}
